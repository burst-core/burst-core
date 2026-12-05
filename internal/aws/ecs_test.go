package aws

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/aws/aws-sdk-go-v2/service/ecs/types"

	"github.com/scttfrdmn/burst-core/pkg/protocol"
)

type mockECS struct {
	describeClusters           func(context.Context, *ecs.DescribeClustersInput, ...func(*ecs.Options)) (*ecs.DescribeClustersOutput, error)
	createCluster              func(context.Context, *ecs.CreateClusterInput, ...func(*ecs.Options)) (*ecs.CreateClusterOutput, error)
	deleteCluster              func(context.Context, *ecs.DeleteClusterInput, ...func(*ecs.Options)) (*ecs.DeleteClusterOutput, error)
	registerTaskDefinition     func(context.Context, *ecs.RegisterTaskDefinitionInput, ...func(*ecs.Options)) (*ecs.RegisterTaskDefinitionOutput, error)
	deregisterTaskDefinition   func(context.Context, *ecs.DeregisterTaskDefinitionInput, ...func(*ecs.Options)) (*ecs.DeregisterTaskDefinitionOutput, error)
	listTaskDefinitionFamilies func(context.Context, *ecs.ListTaskDefinitionFamiliesInput, ...func(*ecs.Options)) (*ecs.ListTaskDefinitionFamiliesOutput, error)
	listTaskDefinitions        func(context.Context, *ecs.ListTaskDefinitionsInput, ...func(*ecs.Options)) (*ecs.ListTaskDefinitionsOutput, error)
	runTask                    func(context.Context, *ecs.RunTaskInput, ...func(*ecs.Options)) (*ecs.RunTaskOutput, error)
	stopTask                   func(context.Context, *ecs.StopTaskInput, ...func(*ecs.Options)) (*ecs.StopTaskOutput, error)
	describeTasks              func(context.Context, *ecs.DescribeTasksInput, ...func(*ecs.Options)) (*ecs.DescribeTasksOutput, error)
	listTasks                  func(context.Context, *ecs.ListTasksInput, ...func(*ecs.Options)) (*ecs.ListTasksOutput, error)
}

func (m *mockECS) DescribeClusters(ctx context.Context, in *ecs.DescribeClustersInput, opts ...func(*ecs.Options)) (*ecs.DescribeClustersOutput, error) {
	return m.describeClusters(ctx, in, opts...)
}
func (m *mockECS) CreateCluster(ctx context.Context, in *ecs.CreateClusterInput, opts ...func(*ecs.Options)) (*ecs.CreateClusterOutput, error) {
	return m.createCluster(ctx, in, opts...)
}
func (m *mockECS) DeleteCluster(ctx context.Context, in *ecs.DeleteClusterInput, opts ...func(*ecs.Options)) (*ecs.DeleteClusterOutput, error) {
	if m.deleteCluster != nil {
		return m.deleteCluster(ctx, in, opts...)
	}
	return &ecs.DeleteClusterOutput{}, nil
}
func (m *mockECS) RegisterTaskDefinition(ctx context.Context, in *ecs.RegisterTaskDefinitionInput, opts ...func(*ecs.Options)) (*ecs.RegisterTaskDefinitionOutput, error) {
	return m.registerTaskDefinition(ctx, in, opts...)
}
func (m *mockECS) DeregisterTaskDefinition(ctx context.Context, in *ecs.DeregisterTaskDefinitionInput, opts ...func(*ecs.Options)) (*ecs.DeregisterTaskDefinitionOutput, error) {
	if m.deregisterTaskDefinition != nil {
		return m.deregisterTaskDefinition(ctx, in, opts...)
	}
	return &ecs.DeregisterTaskDefinitionOutput{TaskDefinition: &types.TaskDefinition{}}, nil
}
func (m *mockECS) ListTaskDefinitionFamilies(ctx context.Context, in *ecs.ListTaskDefinitionFamiliesInput, opts ...func(*ecs.Options)) (*ecs.ListTaskDefinitionFamiliesOutput, error) {
	if m.listTaskDefinitionFamilies != nil {
		return m.listTaskDefinitionFamilies(ctx, in, opts...)
	}
	return &ecs.ListTaskDefinitionFamiliesOutput{}, nil
}
func (m *mockECS) ListTaskDefinitions(ctx context.Context, in *ecs.ListTaskDefinitionsInput, opts ...func(*ecs.Options)) (*ecs.ListTaskDefinitionsOutput, error) {
	if m.listTaskDefinitions != nil {
		return m.listTaskDefinitions(ctx, in, opts...)
	}
	return &ecs.ListTaskDefinitionsOutput{}, nil
}
func (m *mockECS) RunTask(ctx context.Context, in *ecs.RunTaskInput, opts ...func(*ecs.Options)) (*ecs.RunTaskOutput, error) {
	return m.runTask(ctx, in, opts...)
}
func (m *mockECS) StopTask(ctx context.Context, in *ecs.StopTaskInput, opts ...func(*ecs.Options)) (*ecs.StopTaskOutput, error) {
	if m.stopTask != nil {
		return m.stopTask(ctx, in, opts...)
	}
	return &ecs.StopTaskOutput{}, nil
}
func (m *mockECS) DescribeTasks(ctx context.Context, in *ecs.DescribeTasksInput, opts ...func(*ecs.Options)) (*ecs.DescribeTasksOutput, error) {
	return m.describeTasks(ctx, in, opts...)
}
func (m *mockECS) ListTasks(ctx context.Context, in *ecs.ListTasksInput, opts ...func(*ecs.Options)) (*ecs.ListTasksOutput, error) {
	if m.listTasks != nil {
		return m.listTasks(ctx, in, opts...)
	}
	return &ecs.ListTasksOutput{}, nil
}

func TestCreateCluster_alreadyActive(t *testing.T) {
	c := &ECSClient{client: &mockECS{
		describeClusters: func(_ context.Context, _ *ecs.DescribeClustersInput, _ ...func(*ecs.Options)) (*ecs.DescribeClustersOutput, error) {
			return &ecs.DescribeClustersOutput{
				Clusters: []types.Cluster{
					{ClusterName: aws.String("burst-cluster"), Status: aws.String("ACTIVE")},
				},
			}, nil
		},
		createCluster: func(_ context.Context, _ *ecs.CreateClusterInput, _ ...func(*ecs.Options)) (*ecs.CreateClusterOutput, error) {
			t.Fatal("CreateCluster should not be called if already active")
			return nil, nil
		},
	}, cluster: "burst-cluster"}

	if err := c.CreateCluster(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCreateCluster_new(t *testing.T) {
	created := false
	c := &ECSClient{client: &mockECS{
		describeClusters: func(_ context.Context, _ *ecs.DescribeClustersInput, _ ...func(*ecs.Options)) (*ecs.DescribeClustersOutput, error) {
			return &ecs.DescribeClustersOutput{Clusters: []types.Cluster{}}, nil
		},
		createCluster: func(_ context.Context, _ *ecs.CreateClusterInput, _ ...func(*ecs.Options)) (*ecs.CreateClusterOutput, error) {
			created = true
			return &ecs.CreateClusterOutput{
				Cluster: &types.Cluster{ClusterName: aws.String("burst-cluster"), Status: aws.String("ACTIVE")},
			}, nil
		},
	}, cluster: "burst-cluster"}

	if err := c.CreateCluster(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !created {
		t.Error("expected CreateCluster to be called")
	}
}

func TestCreateCluster_error(t *testing.T) {
	c := &ECSClient{client: &mockECS{
		describeClusters: func(_ context.Context, _ *ecs.DescribeClustersInput, _ ...func(*ecs.Options)) (*ecs.DescribeClustersOutput, error) {
			return nil, errors.New("AccessDenied")
		},
	}, cluster: "burst-cluster"}

	err := c.CreateCluster(context.Background())
	var setupErr *protocol.BurstSetupError
	if !errors.As(err, &setupErr) {
		t.Errorf("expected BurstSetupError, got %T: %v", err, err)
	}
}

func TestRunTask_success(t *testing.T) {
	const taskARN = "arn:aws:ecs:us-east-1:123:task/burst-cluster/abc123"
	c := &ECSClient{client: &mockECS{
		runTask: func(_ context.Context, _ *ecs.RunTaskInput, _ ...func(*ecs.Options)) (*ecs.RunTaskOutput, error) {
			return &ecs.RunTaskOutput{
				Tasks: []types.Task{{TaskArn: aws.String(taskARN)}},
			}, nil
		},
	}, cluster: "burst-cluster"}

	arn, err := c.RunTask(context.Background(), RunTaskOptions{
		TaskDefinitionARN: "arn:aws:ecs:us-east-1:123:task-definition/burst-session:1",
		Subnets:           []string{"subnet-aaa"},
		SecurityGroups:    []string{"sg-default"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if arn != taskARN {
		t.Errorf("got %q, want %q", arn, taskARN)
	}
}

func TestDescribeTasks(t *testing.T) {
	const taskARN = "arn:aws:ecs:us-east-1:123:task/burst-cluster/abc123"
	exitCode := int32(0)
	c := &ECSClient{client: &mockECS{
		describeTasks: func(_ context.Context, _ *ecs.DescribeTasksInput, _ ...func(*ecs.Options)) (*ecs.DescribeTasksOutput, error) {
			return &ecs.DescribeTasksOutput{
				Tasks: []types.Task{
					{
						TaskArn:    aws.String(taskARN),
						LastStatus: aws.String("STOPPED"),
						Containers: []types.Container{
							{ExitCode: &exitCode},
						},
					},
				},
			}, nil
		},
	}, cluster: "burst-cluster"}

	statuses, err := c.DescribeTasks(context.Background(), []string{taskARN})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(statuses) != 1 {
		t.Fatalf("got %d statuses, want 1", len(statuses))
	}
	if statuses[0].Status != "STOPPED" {
		t.Errorf("status: got %q, want \"STOPPED\"", statuses[0].Status)
	}
	if statuses[0].Failed {
		t.Error("exit code 0 should not be failed")
	}
}

func tagMap(tags []types.Tag) map[string]string {
	m := map[string]string{}
	for _, t := range tags {
		m[aws.ToString(t.Key)] = aws.ToString(t.Value)
	}
	return m
}

func TestRunTask_startedByAndTags(t *testing.T) {
	const sessionID = "go-20261204-a3f7b2c1"
	var got *ecs.RunTaskInput
	c := &ECSClient{client: &mockECS{
		runTask: func(_ context.Context, in *ecs.RunTaskInput, _ ...func(*ecs.Options)) (*ecs.RunTaskOutput, error) {
			got = in
			return &ecs.RunTaskOutput{Tasks: []types.Task{{TaskArn: aws.String("arn:task/1")}}}, nil
		},
	}, cluster: "burst-cluster"}

	if _, err := c.RunTask(context.Background(), RunTaskOptions{
		TaskDefinitionARN: "arn:td",
		SessionID:         sessionID,
		TaskID:            "task-0003",
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if aws.ToString(got.StartedBy) != sessionID {
		t.Errorf("StartedBy = %q, want %q", aws.ToString(got.StartedBy), sessionID)
	}
	tags := tagMap(got.Tags)
	want := map[string]string{
		"managed-by":       "burst-core",
		"burst-session-id": sessionID,
		"burst-task-id":    "task-0003",
	}
	for k, v := range want {
		if tags[k] != v {
			t.Errorf("tag %s = %q, want %q", k, tags[k], v)
		}
	}
}

func TestRunTask_noSessionID(t *testing.T) {
	var got *ecs.RunTaskInput
	c := &ECSClient{client: &mockECS{
		runTask: func(_ context.Context, in *ecs.RunTaskInput, _ ...func(*ecs.Options)) (*ecs.RunTaskOutput, error) {
			got = in
			return &ecs.RunTaskOutput{Tasks: []types.Task{{TaskArn: aws.String("arn:task/1")}}}, nil
		},
	}, cluster: "burst-cluster"}

	if _, err := c.RunTask(context.Background(), RunTaskOptions{TaskDefinitionARN: "arn:td"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.StartedBy != nil {
		t.Errorf("StartedBy = %q, want unset", aws.ToString(got.StartedBy))
	}
	if len(got.Tags) != 1 {
		t.Errorf("tags = %v, want only managed-by", tagMap(got.Tags))
	}
}

func TestRunTask_invalidStartedBy(t *testing.T) {
	for _, id := range []string{"bad id", "go:20261204", strings.Repeat("a", 129)} {
		c := &ECSClient{client: &mockECS{
			runTask: func(_ context.Context, _ *ecs.RunTaskInput, _ ...func(*ecs.Options)) (*ecs.RunTaskOutput, error) {
				t.Fatal("RunTask should not be called with an invalid startedBy")
				return nil, nil
			},
		}, cluster: "burst-cluster"}
		if _, err := c.RunTask(context.Background(), RunTaskOptions{TaskDefinitionARN: "arn:td", SessionID: id}); err == nil {
			t.Errorf("session ID %q: expected error", id)
		}
	}
}

func TestListSessionTasks(t *testing.T) {
	const sessionID = "go-20261204-a3f7b2c1"
	arn := func(i int) string { return fmt.Sprintf("arn:aws:ecs:us-east-1:123:task/burst-cluster/%03d", i) }

	// RUNNING: arns 0-119 over two pages. STOPPED: arns 119-149 (119 moved
	// from RUNNING to STOPPED between the two calls), so 150 unique tasks.
	var runningPage1, runningPage2, stopped []string
	for i := 0; i < 100; i++ {
		runningPage1 = append(runningPage1, arn(i))
	}
	for i := 100; i < 120; i++ {
		runningPage2 = append(runningPage2, arn(i))
	}
	for i := 119; i < 150; i++ {
		stopped = append(stopped, arn(i))
	}

	var listed []types.DesiredStatus
	var batches []int
	exit137 := int32(137)
	c := &ECSClient{client: &mockECS{
		listTasks: func(_ context.Context, in *ecs.ListTasksInput, _ ...func(*ecs.Options)) (*ecs.ListTasksOutput, error) {
			if aws.ToString(in.Cluster) != "burst-cluster" {
				t.Errorf("Cluster = %q", aws.ToString(in.Cluster))
			}
			// The family filter combines with desiredStatus; startedBy must be
			// the only filter, so it is not used.
			if aws.ToString(in.Family) != "burst-"+sessionID {
				t.Errorf("Family = %q, want %q", aws.ToString(in.Family), "burst-"+sessionID)
			}
			if in.StartedBy != nil {
				t.Errorf("StartedBy = %q, want unset", aws.ToString(in.StartedBy))
			}
			if in.DesiredStatus == "" {
				t.Error("DesiredStatus unset")
			}
			listed = append(listed, in.DesiredStatus)
			switch {
			case in.DesiredStatus == types.DesiredStatusRunning && in.NextToken == nil:
				return &ecs.ListTasksOutput{TaskArns: runningPage1, NextToken: aws.String("page2")}, nil
			case in.DesiredStatus == types.DesiredStatusRunning && aws.ToString(in.NextToken) == "page2":
				return &ecs.ListTasksOutput{TaskArns: runningPage2}, nil
			case in.DesiredStatus == types.DesiredStatusStopped && in.NextToken == nil:
				return &ecs.ListTasksOutput{TaskArns: stopped}, nil
			}
			t.Errorf("unexpected ListTasks input: %+v", in)
			return &ecs.ListTasksOutput{}, nil
		},
		describeTasks: func(_ context.Context, in *ecs.DescribeTasksInput, _ ...func(*ecs.Options)) (*ecs.DescribeTasksOutput, error) {
			if len(in.Tasks) > 100 {
				t.Errorf("DescribeTasks called with %d tasks, max 100", len(in.Tasks))
			}
			if len(in.Include) != 1 || in.Include[0] != types.TaskFieldTags {
				t.Errorf("Include = %v, want [TAGS]", in.Include)
			}
			batches = append(batches, len(in.Tasks))
			out := &ecs.DescribeTasksOutput{}
			for _, a := range in.Tasks {
				i, _ := strconv.Atoi(a[len(a)-3:])
				task := types.Task{TaskArn: aws.String(a), LastStatus: aws.String("RUNNING")}
				if i == 140 {
					// No env override: the ID comes from the burst-task-id tag.
					task.Tags = []types.Tag{{Key: aws.String("burst-task-id"), Value: aws.String("task-0140")}}
					task.LastStatus = aws.String("STOPPED")
					task.StopCode = types.TaskStopCodeEssentialContainerExited
					task.StoppedReason = aws.String("Essential container in task exited")
					task.Containers = []types.Container{{
						Name:     aws.String("worker"),
						ExitCode: &exit137,
						Reason:   aws.String("OutOfMemoryError: Container killed due to memory usage"),
					}}
				} else {
					task.Overrides = &types.TaskOverride{ContainerOverrides: []types.ContainerOverride{{
						Name: aws.String("worker"),
						Environment: []types.KeyValuePair{
							{Name: aws.String("BURST_FUNCTION_NAME"), Value: aws.String("f")},
							{Name: aws.String("BURST_TASK_ID"), Value: aws.String(fmt.Sprintf("task-%04d", i))},
						},
					}}}
					// The tag disagrees on purpose: the override wins.
					task.Tags = []types.Tag{{Key: aws.String("burst-task-id"), Value: aws.String("from-tag")}}
				}
				out.Tasks = append(out.Tasks, task)
			}
			return out, nil
		},
	}, cluster: "burst-cluster"}

	tasks, err := c.ListSessionTasks(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(tasks) != 150 {
		t.Fatalf("got %d tasks, want 150", len(tasks))
	}
	if want := []types.DesiredStatus{"RUNNING", "RUNNING", "STOPPED"}; fmt.Sprint(listed) != fmt.Sprint(want) {
		t.Errorf("ListTasks desired statuses = %v, want %v", listed, want)
	}
	if fmt.Sprint(batches) != "[100 50]" {
		t.Errorf("DescribeTasks batch sizes = %v, want [100 50]", batches)
	}

	byID := map[string]SessionTask{}
	for _, st := range tasks {
		byID[st.BurstTaskID] = st
	}
	if st := byID["task-0007"]; st.TaskARN != arn(7) || st.LastStatus != "RUNNING" {
		t.Errorf("task-0007 = %+v", st)
	}
	st, ok := byID["task-0140"]
	if !ok {
		t.Fatal("task-0140 (ID from tag) missing")
	}
	if st.LastStatus != "STOPPED" || st.StopCode != "EssentialContainerExited" ||
		st.StoppedReason != "Essential container in task exited" {
		t.Errorf("task-0140 = %+v", st)
	}
	if len(st.Containers) != 1 || st.Containers[0].Name != "worker" ||
		st.Containers[0].ExitCode == nil || *st.Containers[0].ExitCode != 137 ||
		st.Containers[0].Reason != "OutOfMemoryError: Container killed due to memory usage" {
		t.Errorf("task-0140 containers = %+v", st.Containers)
	}
	if _, ok := byID["from-tag"]; ok {
		t.Error("BURST_TASK_ID override should take precedence over the burst-task-id tag")
	}
}

func TestListSessionTasks_familyAndDesiredStatusQueries(t *testing.T) {
	// Exactly two queries, family + RUNNING then family + STOPPED, and never
	// startedBy, which ECS documents as usable only as the sole filter.
	const sessionID = "go-20261204-a3f7b2c1"
	var queries []string
	c := &ECSClient{client: &mockECS{
		listTasks: func(_ context.Context, in *ecs.ListTasksInput, _ ...func(*ecs.Options)) (*ecs.ListTasksOutput, error) {
			queries = append(queries, fmt.Sprintf("cluster=%s family=%s desired=%s startedBy=%s",
				aws.ToString(in.Cluster), aws.ToString(in.Family), in.DesiredStatus, aws.ToString(in.StartedBy)))
			return &ecs.ListTasksOutput{TaskArns: []string{"arn:" + string(in.DesiredStatus)}}, nil
		},
		describeTasks: func(_ context.Context, in *ecs.DescribeTasksInput, _ ...func(*ecs.Options)) (*ecs.DescribeTasksOutput, error) {
			out := &ecs.DescribeTasksOutput{}
			for _, a := range in.Tasks {
				out.Tasks = append(out.Tasks, types.Task{TaskArn: aws.String(a)})
			}
			return out, nil
		},
	}, cluster: "burst-cluster"}

	tasks, err := c.ListSessionTasks(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(tasks) != 2 {
		t.Fatalf("got %d tasks, want 2", len(tasks))
	}
	want := []string{
		"cluster=burst-cluster family=burst-" + sessionID + " desired=RUNNING startedBy=",
		"cluster=burst-cluster family=burst-" + sessionID + " desired=STOPPED startedBy=",
	}
	if fmt.Sprint(queries) != fmt.Sprint(want) {
		t.Errorf("ListTasks queries:\n got %q\nwant %q", queries, want)
	}
}

func TestSessionTaskFamily(t *testing.T) {
	if got := SessionTaskFamily("go-20261204-a3f7b2c1"); got != "burst-go-20261204-a3f7b2c1" {
		t.Errorf("SessionTaskFamily = %q", got)
	}
}

func TestListSessionTasks_errors(t *testing.T) {
	c := &ECSClient{client: &mockECS{
		listTasks: func(_ context.Context, _ *ecs.ListTasksInput, _ ...func(*ecs.Options)) (*ecs.ListTasksOutput, error) {
			return nil, errors.New("AccessDeniedException: not authorized to perform ecs:ListTasks")
		},
	}, cluster: "burst-cluster"}
	if _, err := c.ListSessionTasks(context.Background(), "go-20261204-a3f7b2c1"); err == nil {
		t.Error("expected ListTasks error to be returned")
	}

	c = &ECSClient{client: &mockECS{
		listTasks: func(_ context.Context, _ *ecs.ListTasksInput, _ ...func(*ecs.Options)) (*ecs.ListTasksOutput, error) {
			return &ecs.ListTasksOutput{TaskArns: []string{"arn:1"}}, nil
		},
		describeTasks: func(_ context.Context, _ *ecs.DescribeTasksInput, _ ...func(*ecs.Options)) (*ecs.DescribeTasksOutput, error) {
			return nil, errors.New("AccessDeniedException: not authorized to perform ecs:DescribeTasks")
		},
	}, cluster: "burst-cluster"}
	if _, err := c.ListSessionTasks(context.Background(), "go-20261204-a3f7b2c1"); err == nil {
		t.Error("expected DescribeTasks error to be returned")
	}
}

func TestListSessionTasks_none(t *testing.T) {
	c := &ECSClient{client: &mockECS{
		describeTasks: func(_ context.Context, _ *ecs.DescribeTasksInput, _ ...func(*ecs.Options)) (*ecs.DescribeTasksOutput, error) {
			t.Fatal("DescribeTasks should not be called with no tasks")
			return nil, nil
		},
	}, cluster: "burst-cluster"}
	tasks, err := c.ListSessionTasks(context.Background(), "go-20261204-a3f7b2c1")
	if err != nil || len(tasks) != 0 {
		t.Fatalf("got %v, %v; want no tasks, no error", tasks, err)
	}
}

// Workers log to the group setup creates (WorkerLogGroup), and can still
// create it themselves if it was deleted (the execution role's burst-logs
// policy grants logs:CreateLogGroup for this).
func TestRegisterTaskDefinition_logConfiguration(t *testing.T) {
	var got map[string]string
	c := &ECSClient{client: &mockECS{
		registerTaskDefinition: func(_ context.Context, in *ecs.RegisterTaskDefinitionInput, _ ...func(*ecs.Options)) (*ecs.RegisterTaskDefinitionOutput, error) {
			lc := in.ContainerDefinitions[0].LogConfiguration
			if lc == nil || lc.LogDriver != types.LogDriverAwslogs {
				t.Fatalf("LogConfiguration = %+v, want the awslogs driver", lc)
			}
			got = lc.Options
			return &ecs.RegisterTaskDefinitionOutput{TaskDefinition: &types.TaskDefinition{TaskDefinitionArn: aws.String("arn:td")}}, nil
		},
	}, region: "us-west-2", cluster: "burst-cluster"}

	if _, err := c.RegisterTaskDefinition(context.Background(), "burst-s", "img", 1, 2048, "arn:exec", "arn:task", nil, "amd64"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := map[string]string{
		"awslogs-group":         "/burst/workers",
		"awslogs-region":        "us-west-2",
		"awslogs-stream-prefix": "burst",
		"awslogs-create-group":  "true",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("log option %s = %q, want %q", k, got[k], v)
		}
	}
}
