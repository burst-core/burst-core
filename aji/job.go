package aji

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"

	internalaws "github.com/scttfrdmn/burst-core/internal/aws"
	internalcost "github.com/scttfrdmn/burst-core/internal/cost"
	internalsession "github.com/scttfrdmn/burst-core/internal/session"
	"github.com/scttfrdmn/burst-core/pkg/protocol"
)

// runJob runs the part of Map and MapTolerant that they share: it merges the
// options with the config, checks cost and quota, writes the session
// manifest, uploads the tasks, launches the workers, polls until every task
// is terminal and downloads the results in task order. Before it returns
// them, the manifest records the outcome (see recordOutcome). caller
// completes the Setup remediation, e.g. "calling Map()".
//
// Once the manifest is written the session exists in S3, so an error while
// ctx is done is returned as BurstTimeoutError for it (see sessionTimeout).
func runJob[T any](ctx context.Context, items []T, fnName string, opts []Option, caller string) ([]*resultPayload, error) {
	o := &options{}
	for _, opt := range opts {
		opt(o)
	}
	ctx, cancel := o.withTimeout(ctx)
	defer cancel()
	cfg, err := applyConfig(o)
	if err != nil {
		return nil, err
	}
	if err := validateResources(o); err != nil {
		return nil, err
	}

	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(o.Region))
	if err != nil {
		return nil, fmt.Errorf("loading AWS config: %w", err)
	}
	s3c := internalaws.NewS3Client(awsCfg)
	ecsc := internalaws.NewECSClient(awsCfg)

	// Cost check before provisioning anything
	costPerHour := internalcost.EstimateCostPerHour(o.CPU, o.MemoryGB, o.Workers)
	if o.MaxCost > 0 && costPerHour > o.MaxCost {
		return nil, &BurstCostLimitError{
			Limit:         o.MaxCost,
			EstimatedCost: costPerHour,
		}
	}

	// Quota check: fewer workers if the vCPU quota is short, an error if none fit
	quota := fargateVCPUQuota(ctx, internalaws.NewQuotaClient(awsCfg), o.Spot)
	actualWorkers, err := workersWithinQuota(o.Workers, o.CPU, quota)
	if err != nil {
		return nil, err
	}
	if actualWorkers < o.Workers {
		printQuotaWarning(os.Stdout, o.Workers, actualWorkers, o.CPU)
	}
	if o.CostAlert > 0 && costPerHour > o.CostAlert {
		fmt.Fprintln(os.Stdout, internalcost.CostAlertLine(o.CostAlert))
	}

	// Print start banner
	fmt.Fprintln(os.Stdout, internalcost.StartLine(actualWorkers))
	fmt.Fprintln(os.Stdout, internalcost.CostEstimateLine(costPerHour))
	fmt.Fprintln(os.Stdout, internalcost.ProcessingLine(len(items), actualWorkers))

	// Chunk items
	chunks := chunkItems(items, actualWorkers)
	fmt.Fprintln(os.Stdout, internalcost.ChunksLine(len(chunks), avgChunkSize(len(items), len(chunks))))

	// Generate session ID and write manifest
	sessionID := protocol.GenerateSessionID(protocol.LangGo)
	now := time.Now().UTC()

	// Resolve the worker image and verify it is in ECR
	img, err := resolveWorkerImage(o.BinaryPath, o.Arch)
	if err != nil {
		return nil, err
	}
	ecrc := internalaws.NewECRClient(awsCfg, extractAccountID(cfg.ECRBaseURI))
	if err := verifyWorkerImage(ctx, ecrc, img, caller); err != nil {
		return nil, err
	}
	imageURI := img.uri(cfg.ECRBaseURI)

	m := &protocol.Manifest{
		SessionStatus: protocol.SessionStatus{
			SessionID:    sessionID,
			Language:     "go",
			Status:       protocol.StatusInitializing,
			TasksTotal:   len(chunks),
			CostEstimate: costPerHour,
			CreatedAt:    now,
			UpdatedAt:    now,
		},
		EnvHash:          img.envHash,
		LibraryVersion:   version,
		WorkersRequested: o.Workers,
		WorkersActual:    actualWorkers,
		CPU:              o.CPU,
		MemoryGB:         o.MemoryGB,
		Backend:          o.Backend,
		Spot:             o.Spot,
		Region:           o.Region,
		ChunkCount:       len(chunks),
		TaskCount:        len(chunks),
	}
	if err := internalsession.WriteManifest(ctx, s3c, cfg.S3Bucket, m); err != nil {
		return nil, fmt.Errorf("writing manifest: %w", err)
	}

	run := func() ([]*resultPayload, error) {
		// Upload all task files
		fmt.Fprintln(os.Stdout, "🚀 Submitting tasks...")
		if err := uploadTasks(ctx, uploadArgs{s3c: s3c, bucket: cfg.S3Bucket, sessionID: sessionID, fnName: fnName}, chunks); err != nil {
			return nil, err
		}
		fmt.Fprintln(os.Stdout, internalcost.SubmittedLine(len(chunks)))

		// Get VPC network info
		vpcc := internalaws.NewVPCClient(awsCfg)
		subnets, err := vpcc.GetDefaultVPCSubnets(ctx)
		if err != nil {
			return nil, err
		}
		sg, err := vpcc.GetDefaultSecurityGroup(ctx)
		if err != nil {
			return nil, err
		}

		m.Status = protocol.StatusRunning
		m.UpdatedAt = time.Now().UTC()
		_ = internalsession.WriteManifest(ctx, s3c, cfg.S3Bucket, m)

		// The clock starts before launch: Fargate bills each task from when
		// it starts, while the rest are still being launched.
		launched := time.Now()
		if err := launchWorkers(ctx, launchOpts{
			ecsc:             ecsc,
			imageURI:         imageURI,
			sessionID:        sessionID,
			bucket:           cfg.S3Bucket,
			region:           o.Region,
			fnName:           fnName,
			taskCount:        len(chunks),
			cpu:              o.CPU,
			memoryMB:         o.MemoryGB * 1024,
			executionRoleARN: cfg.ExecutionRoleARN,
			taskRoleARN:      cfg.TaskRoleARN,
			subnets:          subnets,
			securityGroups:   []string{sg},
			spot:             o.Spot,
			arch:             img.arch,
		}); err != nil {
			return nil, err
		}

		// Poll until complete; workers whose ECS task stopped are marked failed
		tasks := sessionTasks{
			store:     s3c,
			ecs:       ecsc,
			bucket:    cfg.S3Bucket,
			sessionID: sessionID,
			taskCount: len(chunks),
		}
		if err := pollResults(ctx, tasks, os.Stdout); err != nil {
			return nil, err
		}

		// Download results
		payloads, err := downloadResults(ctx, tasks, chunkSizes(chunks))
		if err != nil {
			return nil, err
		}

		elapsed := recordOutcome(m, payloads, launched)
		fmt.Fprintln(os.Stdout, internalcost.CompletedLine(elapsed))
		fmt.Fprintln(os.Stdout, internalcost.ActualCostLine(m.CostActual))
		_ = internalsession.WriteManifest(ctx, s3c, cfg.S3Bucket, m)
		return payloads, nil
	}
	payloads, err := run()
	if err != nil {
		return nil, sessionTimeout(ctx, err, m)
	}

	// Cleanup task/status files (keep manifest)
	go cleanupTaskFiles(context.Background(), s3c, cfg.S3Bucket, sessionID, len(chunks))
	go func() {
		_ = ecsc.DeregisterAllRevisions(context.Background(), internalaws.SessionTaskFamily(sessionID))
	}()
	return payloads, nil
}

// printQuotaWarning prints the canonical warning that the vCPU quota allows
// only actual of the requested workers, at cpu vCPUs each.
func printQuotaWarning(w io.Writer, requested, actual, cpu int) {
	lines := internalcost.QuotaWarningLines(requested, actual, float64(requested*cpu), float64(actual*cpu))
	fmt.Fprintln(w, lines[0])
	fmt.Fprintln(w, lines[1])
}

// sessionOutcome returns a finished session's status, and how many of its
// tasks completed and failed: StatusComplete if every item succeeded,
// StatusPartial if some failed and StatusFailed if all did. A task with any
// failed item counts as failed, as "failed" and "partial" task statuses do
// in countTaskStatuses.
func sessionOutcome(payloads []*resultPayload) (status string, tasksComplete, tasksFailed int) {
	var itemsOK, itemsFailed int
	for _, p := range payloads {
		failed := false
		for i := range p.Results {
			if i < len(p.Errors) && p.Errors[i] != "" {
				itemsFailed++
				failed = true
			} else {
				itemsOK++
			}
		}
		if failed {
			tasksFailed++
		} else {
			tasksComplete++
		}
	}
	switch {
	case itemsFailed == 0:
		status = protocol.StatusComplete
	case itemsOK == 0:
		status = protocol.StatusFailed
	default:
		status = protocol.StatusPartial
	}
	return status, tasksComplete, tasksFailed
}

// recordOutcome updates manifest m of a finished session from its results:
// the status and task counts from sessionOutcome, the time since launch
// began, and the actual cost of m's tasks over that time. A job with fewer
// items than workers launches only TaskCount tasks, so the cost is for
// those, not for WorkersActual. It returns the elapsed time.
func recordOutcome(m *protocol.Manifest, payloads []*resultPayload, launched time.Time) time.Duration {
	elapsed := time.Since(launched)
	m.Status, m.TasksComplete, m.TasksFailed = sessionOutcome(payloads)
	m.ElapsedSeconds = elapsed.Seconds()
	m.CostActual = internalcost.EstimateCost(m.CPU, m.MemoryGB, m.TaskCount, elapsed.Hours())
	m.UpdatedAt = time.Now().UTC()
	return elapsed
}

// sessionTimeout returns err, unless ctx is done: then the error is the
// deadline or a cancellation interrupting a step such as task upload, launch
// or download, and it returns BurstTimeoutError for session m, as polling
// does. The status is m's as last written. A BurstTimeoutError is returned
// unchanged.
func sessionTimeout(ctx context.Context, err error, m *protocol.Manifest) error {
	if err == nil || ctx.Err() == nil {
		return err
	}
	var te *BurstTimeoutError
	if errors.As(err, &te) {
		return err
	}
	st := m.SessionStatus
	st.ElapsedSeconds = time.Since(m.CreatedAt).Seconds()
	return &BurstTimeoutError{SessionID: m.SessionID, Status: &st}
}
