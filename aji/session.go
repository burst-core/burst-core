package aji

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"

	internalaws "github.com/scttfrdmn/burst-core/internal/aws"
	internalcost "github.com/scttfrdmn/burst-core/internal/cost"
	internalsession "github.com/scttfrdmn/burst-core/internal/session"
	"github.com/scttfrdmn/burst-core/pkg/protocol"
)

// DetachedSession represents a burst session that can outlive the calling process.
// Use Submit[T,U] to start work, Collect[U] to retrieve results, and Cleanup to remove
// S3 artifacts.
type DetachedSession struct {
	sessionID  string
	bucket     string
	region     string
	fnName     string
	taskCount  int
	chunkCount int
	imageURI   string
	opts       options
}

// Attach reconnects to an existing detached session by session ID.
// The session must still have its manifest in S3.
func Attach(ctx context.Context, sessionID string) (*DetachedSession, error) {
	o := &options{}
	cfg, err := applyConfig(o)
	if err != nil {
		return nil, err
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(cfg.Region))
	if err != nil {
		return nil, fmt.Errorf("loading AWS config: %w", err)
	}
	s3c := internalaws.NewS3Client(awsCfg)
	m, err := internalsession.ReadManifest(ctx, s3c, cfg.S3Bucket, sessionID)
	if err != nil {
		return nil, fmt.Errorf("reading manifest for session %q: %w", sessionID, err)
	}
	return &DetachedSession{
		sessionID:  sessionID,
		bucket:     cfg.S3Bucket,
		region:     cfg.Region,
		taskCount:  m.TaskCount,
		chunkCount: m.ChunkCount,
	}, nil
}

// Status returns the current status of the detached session.
func (s *DetachedSession) Status(ctx context.Context) (*protocol.SessionStatus, error) {
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(s.region))
	if err != nil {
		return nil, fmt.Errorf("loading AWS config: %w", err)
	}
	s3c := internalaws.NewS3Client(awsCfg)
	m, err := internalsession.ReadManifest(ctx, s3c, s.bucket, s.sessionID)
	if err != nil {
		return nil, err
	}
	complete, failed, err := countTaskStatuses(ctx, s3c, s.bucket, s.sessionID, s.taskCount)
	if err != nil {
		return nil, err
	}
	st := m.SessionStatus
	st.TasksComplete = complete
	st.TasksFailed = failed
	st.ElapsedSeconds = time.Since(m.CreatedAt).Seconds()
	return &st, nil
}

// Cleanup deletes all S3 artifacts for this session.
func (s *DetachedSession) Cleanup(ctx context.Context) error {
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(s.region))
	if err != nil {
		return fmt.Errorf("loading AWS config: %w", err)
	}
	s3c := internalaws.NewS3Client(awsCfg)
	return internalsession.DeleteSession(ctx, s3c, s.bucket, s.sessionID)
}

// Submit[T, U any] is a package-level generic function that runs steps 1–5 of the
// worker lifecycle synchronously (environment snapshot → S3 upload → ECS launch) and
// returns the session ID. The calling process can exit after Submit returns; workers
// continue running in AWS.
//
// Submit runs the image Setup pushed for the session's WithWorkerBinaryPath (default:
// the running binary) and WithArch (default: amd64). If that image is not in ECR it
// returns BurstSetupError before writing anything to S3.
//
// Like Map, Submit runs fewer workers if the Fargate vCPU quota fits fewer than
// requested, printing a warning, and returns BurstQuotaError before writing
// anything if it fits none. It launches every task at once and does not wait
// for any of them.
//
// Go's type system does not allow generic methods, so this is a package-level function.
func Submit[T, U any](ctx context.Context, s *DetachedSession, items []T, fn func(T) (U, error)) (string, error) {
	if err := validateSerializable(items); err != nil {
		return "", err
	}
	fnName, err := registeredFnName(fn)
	if err != nil {
		return "", err
	}
	if len(items) == 0 {
		return "", errNothingToSubmit
	}
	s.fnName = fnName

	cfg, err := applyConfig(&s.opts)
	if err != nil {
		return "", err
	}
	if err := validateResources(&s.opts); err != nil {
		return "", err
	}

	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(s.region))
	if err != nil {
		return "", fmt.Errorf("loading AWS config: %w", err)
	}
	s3c := internalaws.NewS3Client(awsCfg)
	ecsc := internalaws.NewECSClient(awsCfg)

	// Resolve the worker image and verify it is in ECR before writing anything
	// to S3, so a missing image leaves no session behind.
	img, err := resolveWorkerImage(s.opts.BinaryPath, s.opts.Arch)
	if err != nil {
		return "", err
	}
	ecrc := internalaws.NewECRClient(awsCfg, extractAccountID(cfg.ECRBaseURI))
	if err := verifyWorkerImage(ctx, ecrc, img, "submitting work"); err != nil {
		return "", err
	}
	s.imageURI = img.uri(cfg.ECRBaseURI)

	// Quota check, as in Map: fewer workers if the vCPU quota is short, an
	// error if none fit. Every task is launched at once.
	quota := fargateVCPUQuota(ctx, internalaws.NewQuotaClient(awsCfg), s.opts.Spot)
	actualWorkers, err := workersWithinQuota(s.opts.Workers, s.opts.CPU, quota)
	if err != nil {
		return "", err
	}
	if actualWorkers < s.opts.Workers {
		printQuotaWarning(os.Stdout, s.opts.Workers, actualWorkers, s.opts.CPU)
	}

	// Chunk items
	chunks := chunkItems(items, actualWorkers)
	s.taskCount = len(chunks)
	s.chunkCount = len(chunks)

	// Generate session ID
	sessionID := protocol.GenerateSessionID(protocol.LangGo)
	s.sessionID = sessionID

	// Write initial manifest
	now := time.Now().UTC()
	m := &protocol.Manifest{
		SessionStatus: protocol.SessionStatus{
			SessionID:    sessionID,
			Language:     "go",
			Status:       protocol.StatusInitializing,
			TasksTotal:   len(chunks),
			CostEstimate: internalcost.EstimateCostPerHour(s.opts.CPU, s.opts.MemoryGB, s.opts.Workers),
			CreatedAt:    now,
			UpdatedAt:    now,
		},
		EnvHash:          img.envHash,
		LibraryVersion:   version,
		WorkersRequested: s.opts.Workers,
		WorkersActual:    actualWorkers,
		CPU:              s.opts.CPU,
		MemoryGB:         s.opts.MemoryGB,
		Backend:          s.opts.Backend,
		Spot:             s.opts.Spot,
		Region:           s.region,
		ChunkCount:       len(chunks),
		TaskCount:        len(chunks),
	}
	if err := internalsession.WriteManifest(ctx, s3c, s.bucket, m); err != nil {
		return "", fmt.Errorf("writing manifest: %w", err)
	}

	// Upload all task files
	if err := uploadTasks(ctx, uploadArgs{s3c: s3c, bucket: s.bucket, sessionID: sessionID, fnName: fnName}, chunks); err != nil {
		return "", err
	}

	// Get VPC network info
	vpcc := internalaws.NewVPCClient(awsCfg)
	subnets, err := vpcc.GetDefaultVPCSubnets(ctx)
	if err != nil {
		return "", err
	}
	sg, err := vpcc.GetDefaultSecurityGroup(ctx)
	if err != nil {
		return "", err
	}

	// Launch workers
	if err := launchWorkers(ctx, launchOpts{
		ecsc:             ecsc,
		imageURI:         s.imageURI,
		sessionID:        sessionID,
		bucket:           s.bucket,
		region:           s.region,
		fnName:           fnName,
		taskCount:        len(chunks),
		cpu:              s.opts.CPU,
		memoryMB:         s.opts.MemoryGB * 1024,
		executionRoleARN: cfg.ExecutionRoleARN,
		taskRoleARN:      cfg.TaskRoleARN,
		subnets:          subnets,
		securityGroups:   []string{sg},
		spot:             s.opts.Spot,
		arch:             img.arch,
	}); err != nil {
		return "", err
	}

	// Update manifest to running
	m.Status = protocol.StatusRunning
	m.UpdatedAt = time.Now().UTC()
	_ = internalsession.WriteManifest(ctx, s3c, s.bucket, m)

	return sessionID, nil
}

// Collect[U any] is a package-level generic function that polls until all tasks complete
// and returns the assembled results in original item order.
//
// Like Map, Collect returns BurstPartialError if any item failed, including
// when every item did, and marks tasks whose ECS task stopped without a result
// as failed. ECS keeps stopped tasks visible for only about an hour, and they
// are found by the session's task definition family. When collecting long
// after a worker died, or after the task definition was deregistered, Collect
// cannot detect it and waits until ctx is done or the session's WithTimeout
// expires (BurstTimeoutError).
//
// Go's type system does not allow generic methods, so this is a package-level function.
func Collect[U any](ctx context.Context, s *DetachedSession) ([]U, error) {
	ctx, cancel := s.opts.withTimeout(ctx)
	defer cancel()
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(s.region))
	if err != nil {
		return nil, fmt.Errorf("loading AWS config: %w", err)
	}
	tasks := sessionTasks{
		store:     internalaws.NewS3Client(awsCfg),
		ecs:       internalaws.NewECSClient(awsCfg),
		bucket:    s.bucket,
		sessionID: s.sessionID,
		taskCount: s.taskCount,
	}

	if err := pollResults(ctx, tasks, os.Stdout); err != nil {
		return nil, err
	}
	// No chunk sizes in memory: failed tasks' item counts come from .task files.
	payloads, err := downloadResults(ctx, tasks, nil)
	if err != nil {
		return nil, err
	}
	return assembleResults[U](payloads)
}

// extractAccountID extracts the AWS account ID from an ECR base URI.
// ECR base URI format: {accountID}.dkr.ecr.{region}.amazonaws.com
func extractAccountID(ecrBaseURI string) string {
	parts := strings.SplitN(ecrBaseURI, ".", 2)
	if len(parts) > 0 {
		return parts[0]
	}
	return ""
}
