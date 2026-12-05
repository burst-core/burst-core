package aws

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/aws/aws-sdk-go-v2/service/ecs/types"

	"github.com/scttfrdmn/burst-core/pkg/protocol"
)

// ecsAPI is a narrow interface over the ecs.Client methods used here.
type ecsAPI interface {
	DescribeClusters(ctx context.Context, in *ecs.DescribeClustersInput, opts ...func(*ecs.Options)) (*ecs.DescribeClustersOutput, error)
	CreateCluster(ctx context.Context, in *ecs.CreateClusterInput, opts ...func(*ecs.Options)) (*ecs.CreateClusterOutput, error)
	DeleteCluster(ctx context.Context, in *ecs.DeleteClusterInput, opts ...func(*ecs.Options)) (*ecs.DeleteClusterOutput, error)
	RegisterTaskDefinition(ctx context.Context, in *ecs.RegisterTaskDefinitionInput, opts ...func(*ecs.Options)) (*ecs.RegisterTaskDefinitionOutput, error)
	DeregisterTaskDefinition(ctx context.Context, in *ecs.DeregisterTaskDefinitionInput, opts ...func(*ecs.Options)) (*ecs.DeregisterTaskDefinitionOutput, error)
	ListTaskDefinitionFamilies(ctx context.Context, in *ecs.ListTaskDefinitionFamiliesInput, opts ...func(*ecs.Options)) (*ecs.ListTaskDefinitionFamiliesOutput, error)
	ListTaskDefinitions(ctx context.Context, in *ecs.ListTaskDefinitionsInput, opts ...func(*ecs.Options)) (*ecs.ListTaskDefinitionsOutput, error)
	RunTask(ctx context.Context, in *ecs.RunTaskInput, opts ...func(*ecs.Options)) (*ecs.RunTaskOutput, error)
	StopTask(ctx context.Context, in *ecs.StopTaskInput, opts ...func(*ecs.Options)) (*ecs.StopTaskOutput, error)
	DescribeTasks(ctx context.Context, in *ecs.DescribeTasksInput, opts ...func(*ecs.Options)) (*ecs.DescribeTasksOutput, error)
	ListTasks(ctx context.Context, in *ecs.ListTasksInput, opts ...func(*ecs.Options)) (*ecs.ListTasksOutput, error)
}

// ECSClient wraps ECS operations used by burst-core.
type ECSClient struct {
	client  ecsAPI
	region  string
	cluster string
}

// NewECSClient creates an ECSClient from an AWS config.
func NewECSClient(cfg aws.Config) *ECSClient {
	return &ECSClient{
		client:  ecs.NewFromConfig(cfg),
		region:  cfg.Region,
		cluster: "burst-cluster",
	}
}

// CreateCluster creates the burst ECS cluster idempotently.
func (c *ECSClient) CreateCluster(ctx context.Context) error {
	out, err := c.client.DescribeClusters(ctx, &ecs.DescribeClustersInput{
		Clusters: []string{c.cluster},
		Include:  []types.ClusterField{types.ClusterFieldSettings},
	})
	if err != nil {
		return &protocol.BurstSetupError{Step: "check ECS cluster", Cause: err.Error()}
	}

	for _, cl := range out.Clusters {
		if aws.ToString(cl.ClusterName) == c.cluster &&
			aws.ToString(cl.Status) == "ACTIVE" {
			return nil
		}
	}

	_, err = c.client.CreateCluster(ctx, &ecs.CreateClusterInput{
		ClusterName:       aws.String(c.cluster),
		CapacityProviders: []string{"FARGATE", "FARGATE_SPOT"},
		DefaultCapacityProviderStrategy: []types.CapacityProviderStrategyItem{
			{CapacityProvider: aws.String("FARGATE"), Weight: 1},
		},
		Settings: []types.ClusterSetting{
			{Name: types.ClusterSettingNameContainerInsights, Value: aws.String("enabled")},
		},
		Tags: []types.Tag{
			{Key: aws.String("managed-by"), Value: aws.String("burst-core")},
		},
	})
	if err != nil {
		return &protocol.BurstSetupError{
			Step:        "create ECS cluster",
			Cause:       err.Error(),
			Remediation: "ensure your AWS identity has ecs:CreateCluster permission",
		}
	}
	return nil
}

// ClusterStatus returns the current status of the burst ECS cluster (e.g. "ACTIVE"),
// or an empty string if the cluster does not exist.
func (c *ECSClient) ClusterStatus(ctx context.Context) (string, error) {
	out, err := c.client.DescribeClusters(ctx, &ecs.DescribeClustersInput{
		Clusters: []string{c.cluster},
	})
	if err != nil {
		return "", fmt.Errorf("describing cluster %q: %w", c.cluster, err)
	}
	for _, cl := range out.Clusters {
		if aws.ToString(cl.ClusterName) == c.cluster {
			return aws.ToString(cl.Status), nil
		}
	}
	return "", nil
}

// DeleteCluster deletes the burst ECS cluster.
// Returns nil if the cluster does not exist or is already INACTIVE.
func (c *ECSClient) DeleteCluster(ctx context.Context) error {
	out, err := c.client.DescribeClusters(ctx, &ecs.DescribeClustersInput{
		Clusters: []string{c.cluster},
	})
	if err != nil {
		return fmt.Errorf("describing cluster %q: %w", c.cluster, err)
	}
	found := false
	for _, cl := range out.Clusters {
		if aws.ToString(cl.ClusterName) == c.cluster &&
			aws.ToString(cl.Status) != "INACTIVE" {
			found = true
			break
		}
	}
	if !found {
		return nil
	}

	_, err = c.client.DeleteCluster(ctx, &ecs.DeleteClusterInput{
		Cluster: aws.String(c.cluster),
	})
	if err != nil {
		var notFound *types.ClusterNotFoundException
		if errors.As(err, &notFound) {
			return nil
		}
		return fmt.Errorf("deleting cluster %q: %w", c.cluster, err)
	}
	return nil
}

// ListTaskDefinitionFamilies returns all task definition family names matching prefix.
func (c *ECSClient) ListTaskDefinitionFamilies(ctx context.Context, prefix string) ([]string, error) {
	var families []string
	var nextToken *string
	for {
		out, err := c.client.ListTaskDefinitionFamilies(ctx, &ecs.ListTaskDefinitionFamiliesInput{
			FamilyPrefix: aws.String(prefix),
			NextToken:    nextToken,
		})
		if err != nil {
			return nil, fmt.Errorf("listing task definition families: %w", err)
		}
		families = append(families, out.Families...)
		if out.NextToken == nil {
			break
		}
		nextToken = out.NextToken
	}
	return families, nil
}

// DeregisterAllRevisions deregisters all ACTIVE revisions of a task definition family.
func (c *ECSClient) DeregisterAllRevisions(ctx context.Context, family string) error {
	var nextToken *string
	for {
		out, err := c.client.ListTaskDefinitions(ctx, &ecs.ListTaskDefinitionsInput{
			FamilyPrefix: aws.String(family),
			Status:       types.TaskDefinitionStatusActive,
			NextToken:    nextToken,
		})
		if err != nil {
			return fmt.Errorf("listing task definitions for family %q: %w", family, err)
		}
		for _, arn := range out.TaskDefinitionArns {
			if err := c.DeregisterTaskDefinition(ctx, arn); err != nil {
				return err
			}
		}
		if out.NextToken == nil {
			break
		}
		nextToken = out.NextToken
	}
	return nil
}

// RunTaskOptions holds parameters for launching an ECS task.
type RunTaskOptions struct {
	TaskDefinitionARN     string
	Subnets               []string
	SecurityGroups        []string
	EnvVars               map[string]string
	UseSpot               bool
	ContainerEnvOverrides map[string]string // per-task env var overrides applied at RunTask time

	// SessionID, if set, becomes the task's startedBy value and its
	// burst-session-id tag, metadata that identifies the session in the ECS
	// console and CLI. startedBy allows letters, digits, '-', '_' and '/', up
	// to 128 characters; IDs from protocol.GenerateSessionID fit.
	SessionID string
	// TaskID, if set, becomes the task's burst-task-id tag (e.g. "task-0003").
	TaskID string
}

// Tag keys RunTask applies alongside managed-by.
const (
	TagSessionID = "burst-session-id"
	TagTaskID    = "burst-task-id"
)

// validStartedBy matches the values ECS accepts for RunTask's startedBy.
var validStartedBy = regexp.MustCompile(`^[A-Za-z0-9_/-]{1,128}$`)

// TaskStatus represents the status of a running ECS task.
type TaskStatus struct {
	TaskARN    string
	Status     string // PROVISIONING|PENDING|RUNNING|STOPPED
	ExitCode   *int32
	StopReason string
	Failed     bool
}

// RegisterTaskDefinition registers an ECS task definition for a burst worker.
// arch is "amd64" (X86_64) or "arm64" (ARM64/Graviton). Empty defaults to "amd64".
func (c *ECSClient) RegisterTaskDefinition(
	ctx context.Context,
	family string,
	image string,
	cpu, memoryMB int,
	executionRoleARN, taskRoleARN string,
	env map[string]string,
	arch string,
) (string, error) {
	envVars := make([]types.KeyValuePair, 0, len(env))
	for k, v := range env {
		k, v := k, v
		envVars = append(envVars, types.KeyValuePair{
			Name:  aws.String(k),
			Value: aws.String(v),
		})
	}

	cpuArch := types.CPUArchitectureX8664
	if arch == "arm64" {
		cpuArch = types.CPUArchitectureArm64
	}

	out, err := c.client.RegisterTaskDefinition(ctx, &ecs.RegisterTaskDefinitionInput{
		Family:                  aws.String(family),
		NetworkMode:             types.NetworkModeAwsvpc,
		RequiresCompatibilities: []types.Compatibility{types.CompatibilityFargate},
		Cpu:                     aws.String(fmt.Sprintf("%d", cpu*1024)),
		Memory:                  aws.String(fmt.Sprintf("%d", memoryMB)),
		ExecutionRoleArn:        aws.String(executionRoleARN),
		TaskRoleArn:             aws.String(taskRoleARN),
		RuntimePlatform: &types.RuntimePlatform{
			CpuArchitecture:       cpuArch,
			OperatingSystemFamily: types.OSFamilyLinux,
		},
		ContainerDefinitions: []types.ContainerDefinition{
			{
				Name:        aws.String("worker"),
				Image:       aws.String(image),
				Essential:   aws.Bool(true),
				Environment: envVars,
				LogConfiguration: &types.LogConfiguration{
					LogDriver: types.LogDriverAwslogs,
					Options: map[string]string{
						"awslogs-group":         "/burst/workers",
						"awslogs-region":        c.region,
						"awslogs-stream-prefix": "burst",
						"awslogs-create-group":  "true",
					},
				},
			},
		},
		Tags: []types.Tag{
			{Key: aws.String("managed-by"), Value: aws.String("burst-core")},
		},
	})
	if err != nil {
		return "", fmt.Errorf("registering task definition %q: %w", family, err)
	}

	return aws.ToString(out.TaskDefinition.TaskDefinitionArn), nil
}

// RunTask launches a single ECS Fargate task and returns its ARN.
func (c *ECSClient) RunTask(ctx context.Context, opts RunTaskOptions) (string, error) {
	launchType := types.LaunchTypeFargate
	capacityStrategy := []types.CapacityProviderStrategyItem{}

	if opts.UseSpot {
		capacityStrategy = []types.CapacityProviderStrategyItem{
			{CapacityProvider: aws.String("FARGATE_SPOT"), Weight: 1},
		}
		launchType = "" // cannot set both launchType and capacityProviderStrategy
	}

	in := &ecs.RunTaskInput{
		Cluster:        aws.String(c.cluster),
		TaskDefinition: aws.String(opts.TaskDefinitionARN),
		NetworkConfiguration: &types.NetworkConfiguration{
			AwsvpcConfiguration: &types.AwsVpcConfiguration{
				Subnets:        opts.Subnets,
				SecurityGroups: opts.SecurityGroups,
				AssignPublicIp: types.AssignPublicIpEnabled,
			},
		},
		Tags: []types.Tag{
			{Key: aws.String("managed-by"), Value: aws.String("burst-core")},
		},
	}

	if opts.SessionID != "" {
		if !validStartedBy.MatchString(opts.SessionID) {
			return "", fmt.Errorf("session ID %q is not a valid ECS startedBy value (letters, digits, '-', '_', '/'; at most 128 characters)", opts.SessionID)
		}
		in.StartedBy = aws.String(opts.SessionID)
		in.Tags = append(in.Tags, types.Tag{Key: aws.String(TagSessionID), Value: aws.String(opts.SessionID)})
	}
	if opts.TaskID != "" {
		in.Tags = append(in.Tags, types.Tag{Key: aws.String(TagTaskID), Value: aws.String(opts.TaskID)})
	}

	if opts.UseSpot {
		in.CapacityProviderStrategy = capacityStrategy
	} else {
		in.LaunchType = launchType
	}

	if len(opts.ContainerEnvOverrides) > 0 {
		overrideEnvVars := make([]types.KeyValuePair, 0, len(opts.ContainerEnvOverrides))
		for k, v := range opts.ContainerEnvOverrides {
			k, v := k, v
			overrideEnvVars = append(overrideEnvVars, types.KeyValuePair{
				Name:  aws.String(k),
				Value: aws.String(v),
			})
		}
		in.Overrides = &types.TaskOverride{
			ContainerOverrides: []types.ContainerOverride{{
				Name:        aws.String("worker"),
				Environment: overrideEnvVars,
			}},
		}
	}

	out, err := c.client.RunTask(ctx, in)
	if err != nil {
		return "", fmt.Errorf("running task: %w", err)
	}
	if len(out.Failures) > 0 {
		f := out.Failures[0]
		return "", fmt.Errorf("ECS task failure: %s — %s",
			aws.ToString(f.Reason), aws.ToString(f.Detail))
	}
	if len(out.Tasks) == 0 {
		return "", fmt.Errorf("RunTask returned no tasks and no failures")
	}

	return aws.ToString(out.Tasks[0].TaskArn), nil
}

// StopTask stops a running ECS task.
func (c *ECSClient) StopTask(ctx context.Context, taskARN, reason string) error {
	_, err := c.client.StopTask(ctx, &ecs.StopTaskInput{
		Cluster: aws.String(c.cluster),
		Task:    aws.String(taskARN),
		Reason:  aws.String(reason),
	})
	return err
}

// DescribeTasks returns the current status of the given task ARNs.
// At most 100 ARNs can be queried per call (AWS limit).
func (c *ECSClient) DescribeTasks(ctx context.Context, taskARNs []string) ([]TaskStatus, error) {
	out, err := c.client.DescribeTasks(ctx, &ecs.DescribeTasksInput{
		Cluster: aws.String(c.cluster),
		Tasks:   taskARNs,
	})
	if err != nil {
		return nil, fmt.Errorf("describing tasks: %w", err)
	}

	statuses := make([]TaskStatus, 0, len(out.Tasks))
	for _, t := range out.Tasks {
		ts := TaskStatus{
			TaskARN:    aws.ToString(t.TaskArn),
			Status:     aws.ToString(t.LastStatus),
			StopReason: aws.ToString(t.StoppedReason),
		}

		if ts.Status == "STOPPED" {
			for _, c := range t.Containers {
				if c.ExitCode != nil {
					ts.ExitCode = c.ExitCode
					ts.Failed = *c.ExitCode != 0
				}
			}
		}

		statuses = append(statuses, ts)
	}
	return statuses, nil
}

// SessionTask is ECS's view of one task launched for a burst session.
type SessionTask struct {
	TaskARN string
	// BurstTaskID is the task's BURST_TASK_ID (e.g. "task-0003"), taken from
	// the container environment overrides, or else from the burst-task-id tag.
	// It is empty if the task carries neither.
	BurstTaskID   string
	LastStatus    string // PROVISIONING|PENDING|ACTIVATING|RUNNING|DEACTIVATING|STOPPING|DEPROVISIONING|STOPPED
	StopCode      string // e.g. EssentialContainerExited, TaskFailedToStart, SpotInterruption
	StoppedReason string
	Containers    []ContainerState
}

// ContainerState is one container's exit state within a SessionTask.
type ContainerState struct {
	Name     string
	ExitCode *int32 // nil if the container never ran or has not exited
	Reason   string // e.g. "OutOfMemoryError: Container killed due to memory usage"
}

// SessionTaskFamily is the ECS task definition family registered for a
// session; each session registers its own.
func SessionTaskFamily(sessionID string) string { return "burst-" + sessionID }

// ListSessionTasks returns the tasks in the burst cluster that belong to
// sessionID, with desired status RUNNING or STOPPED.
//
// Tasks are found with ListTasks filtered by the session's task definition
// family (SessionTaskFamily) and desiredStatus, a combination the ECS API
// documents as valid. (startedBy, which RunTask also sets, is documented as
// usable only as the sole filter, which would hide stopped tasks.)
//
// ECS keeps stopped tasks visible for only about an hour, so a task that
// stopped longer ago than that is not returned. The family must also still be
// registered while polling. Map deregisters it only after collecting
// results. Collect on a session whose task definition was already deregistered
// may find nothing, and waiting then falls back to the timeout, as it does
// for tasks that stopped more than an hour ago.
func (c *ECSClient) ListSessionTasks(ctx context.Context, sessionID string) ([]SessionTask, error) {
	var arns []string
	seen := map[string]bool{}
	for _, desired := range []types.DesiredStatus{types.DesiredStatusRunning, types.DesiredStatusStopped} {
		got, err := c.listTaskARNs(ctx, &ecs.ListTasksInput{
			Family:        aws.String(SessionTaskFamily(sessionID)),
			DesiredStatus: desired,
		})
		if err != nil {
			return nil, fmt.Errorf("listing %s tasks for session %q: %w", desired, sessionID, err)
		}
		// A task can move from RUNNING to STOPPED between the two calls.
		for _, arn := range got {
			if !seen[arn] {
				seen[arn] = true
				arns = append(arns, arn)
			}
		}
	}

	const describeBatch = 100 // DescribeTasks accepts at most 100 tasks
	tasks := make([]SessionTask, 0, len(arns))
	for i := 0; i < len(arns); i += describeBatch {
		end := min(i+describeBatch, len(arns))
		out, err := c.client.DescribeTasks(ctx, &ecs.DescribeTasksInput{
			Cluster: aws.String(c.cluster),
			Tasks:   arns[i:end],
			Include: []types.TaskField{types.TaskFieldTags},
		})
		if err != nil {
			return nil, fmt.Errorf("describing tasks for session %q: %w", sessionID, err)
		}
		// out.Failures holds tasks that disappeared between ListTasks and
		// DescribeTasks; there is nothing to report about those.
		for _, t := range out.Tasks {
			tasks = append(tasks, sessionTaskFrom(t))
		}
	}
	return tasks, nil
}

// listTaskARNs pages through ListTasks in the burst cluster.
func (c *ECSClient) listTaskARNs(ctx context.Context, in *ecs.ListTasksInput) ([]string, error) {
	in.Cluster = aws.String(c.cluster)
	var arns []string
	for {
		out, err := c.client.ListTasks(ctx, in)
		if err != nil {
			return nil, err
		}
		arns = append(arns, out.TaskArns...)
		if aws.ToString(out.NextToken) == "" {
			return arns, nil
		}
		in.NextToken = out.NextToken
	}
}

func sessionTaskFrom(t types.Task) SessionTask {
	st := SessionTask{
		TaskARN:       aws.ToString(t.TaskArn),
		LastStatus:    aws.ToString(t.LastStatus),
		StopCode:      string(t.StopCode),
		StoppedReason: aws.ToString(t.StoppedReason),
	}
	if t.Overrides != nil {
		for _, co := range t.Overrides.ContainerOverrides {
			for _, kv := range co.Environment {
				if aws.ToString(kv.Name) == "BURST_TASK_ID" {
					st.BurstTaskID = aws.ToString(kv.Value)
				}
			}
		}
	}
	if st.BurstTaskID == "" {
		for _, tag := range t.Tags {
			if aws.ToString(tag.Key) == TagTaskID {
				st.BurstTaskID = aws.ToString(tag.Value)
			}
		}
	}
	for _, ctr := range t.Containers {
		st.Containers = append(st.Containers, ContainerState{
			Name:     aws.ToString(ctr.Name),
			ExitCode: ctr.ExitCode,
			Reason:   aws.ToString(ctr.Reason),
		})
	}
	return st
}

// DeregisterTaskDefinition deregisters an ECS task definition.
func (c *ECSClient) DeregisterTaskDefinition(ctx context.Context, arn string) error {
	_, err := c.client.DeregisterTaskDefinition(ctx, &ecs.DeregisterTaskDefinitionInput{
		TaskDefinition: aws.String(arn),
	})
	if err != nil {
		var notFound *types.ResourceNotFoundException
		if errors.As(err, &notFound) {
			return nil
		}
		return fmt.Errorf("deregistering task definition %q: %w", arn, err)
	}
	return nil
}
