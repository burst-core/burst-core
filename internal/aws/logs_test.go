package aws

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"

	"github.com/scttfrdmn/burst-core/pkg/protocol"
)

// fakeLogs is an in-memory CloudWatch Logs: groups maps a log group name to
// its retention in days (0 = none). It records the calls that change state.
type fakeLogs struct {
	groups map[string]int32
	// pageSize > 0 splits DescribeLogGroups results into pages of that size.
	pageSize int

	describeErr  error
	createErr    error
	retentionErr error
	deleteErr    error
	// onCreate, if set, runs before CreateLogGroup checks for the group, to
	// simulate a group created concurrently.
	onCreate func()

	created   []string
	retention map[string]int32 // PutRetentionPolicy calls
	deleted   []string
}

func (f *fakeLogs) DescribeLogGroups(_ context.Context, in *cloudwatchlogs.DescribeLogGroupsInput, _ ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DescribeLogGroupsOutput, error) {
	if f.describeErr != nil {
		return nil, f.describeErr
	}
	prefix := aws.ToString(in.LogGroupNamePrefix)
	var all []types.LogGroup
	for _, name := range slices.Sorted(maps.Keys(f.groups)) {
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		g := types.LogGroup{LogGroupName: aws.String(name)}
		if days := f.groups[name]; days > 0 {
			g.RetentionInDays = aws.Int32(days)
		}
		all = append(all, g)
	}
	if f.pageSize <= 0 {
		return &cloudwatchlogs.DescribeLogGroupsOutput{LogGroups: all}, nil
	}
	start := 0
	if in.NextToken != nil {
		start, _ = strconv.Atoi(aws.ToString(in.NextToken))
	}
	end := min(start+f.pageSize, len(all))
	out := &cloudwatchlogs.DescribeLogGroupsOutput{LogGroups: all[start:end]}
	if end < len(all) {
		out.NextToken = aws.String(strconv.Itoa(end))
	}
	return out, nil
}

func (f *fakeLogs) CreateLogGroup(_ context.Context, in *cloudwatchlogs.CreateLogGroupInput, _ ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.CreateLogGroupOutput, error) {
	if f.onCreate != nil {
		f.onCreate()
	}
	if f.createErr != nil {
		return nil, f.createErr
	}
	name := aws.ToString(in.LogGroupName)
	if _, ok := f.groups[name]; ok {
		return nil, &types.ResourceAlreadyExistsException{}
	}
	f.groups[name] = 0
	f.created = append(f.created, name)
	return &cloudwatchlogs.CreateLogGroupOutput{}, nil
}

func (f *fakeLogs) PutRetentionPolicy(_ context.Context, in *cloudwatchlogs.PutRetentionPolicyInput, _ ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.PutRetentionPolicyOutput, error) {
	if f.retentionErr != nil {
		return nil, f.retentionErr
	}
	name := aws.ToString(in.LogGroupName)
	if _, ok := f.groups[name]; !ok {
		return nil, &types.ResourceNotFoundException{}
	}
	f.groups[name] = aws.ToInt32(in.RetentionInDays)
	if f.retention == nil {
		f.retention = map[string]int32{}
	}
	f.retention[name] = aws.ToInt32(in.RetentionInDays)
	return &cloudwatchlogs.PutRetentionPolicyOutput{}, nil
}

func (f *fakeLogs) DeleteLogGroup(_ context.Context, in *cloudwatchlogs.DeleteLogGroupInput, _ ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DeleteLogGroupOutput, error) {
	if f.deleteErr != nil {
		return nil, f.deleteErr
	}
	name := aws.ToString(in.LogGroupName)
	if _, ok := f.groups[name]; !ok {
		return nil, &types.ResourceNotFoundException{}
	}
	delete(f.groups, name)
	f.deleted = append(f.deleted, name)
	return &cloudwatchlogs.DeleteLogGroupOutput{}, nil
}

func TestWorkerLogRetentionDays(t *testing.T) {
	// PutRetentionPolicy rejects values outside this list.
	valid := map[int32]bool{1: true, 3: true, 5: true, 7: true, 14: true, 30: true, 60: true, 90: true,
		120: true, 150: true, 180: true, 365: true, 400: true, 545: true, 731: true, 1096: true,
		1827: true, 2192: true, 2557: true, 2922: true, 3288: true, 3653: true}
	if !valid[WorkerLogRetentionDays] {
		t.Errorf("WorkerLogRetentionDays = %d, not a value PutRetentionPolicy accepts", WorkerLogRetentionDays)
	}
}

func TestEnsureLogGroup_missingCreatesAndSetsRetention(t *testing.T) {
	f := &fakeLogs{groups: map[string]int32{}}
	c := &LogsClient{client: f}

	got, err := c.EnsureLogGroup(context.Background(), WorkerLogGroup, WorkerLogRetentionDays)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := LogGroupSetup{Created: true, RetentionSet: true, RetentionDays: WorkerLogRetentionDays}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if len(f.created) != 1 || f.created[0] != WorkerLogGroup {
		t.Errorf("created = %v, want [%s]", f.created, WorkerLogGroup)
	}
	if f.retention[WorkerLogGroup] != WorkerLogRetentionDays {
		t.Errorf("retention put = %v, want %s: %d", f.retention, WorkerLogGroup, WorkerLogRetentionDays)
	}
}

func TestEnsureLogGroup_existsWithoutRetentionSetsIt(t *testing.T) {
	f := &fakeLogs{groups: map[string]int32{WorkerLogGroup: 0}}
	c := &LogsClient{client: f}

	got, err := c.EnsureLogGroup(context.Background(), WorkerLogGroup, 30)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := (LogGroupSetup{RetentionSet: true, RetentionDays: 30}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if len(f.created) != 0 {
		t.Errorf("CreateLogGroup called for an existing group: %v", f.created)
	}
	if f.retention[WorkerLogGroup] != 30 {
		t.Errorf("retention put = %v, want %s: 30", f.retention, WorkerLogGroup)
	}
}

func TestEnsureLogGroup_existsWithRetentionUntouched(t *testing.T) {
	f := &fakeLogs{groups: map[string]int32{WorkerLogGroup: 90}}
	c := &LogsClient{client: f}

	got, err := c.EnsureLogGroup(context.Background(), WorkerLogGroup, 30)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := (LogGroupSetup{RetentionDays: 90}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if len(f.created) != 0 || len(f.retention) != 0 {
		t.Errorf("group with a retention was changed: created=%v retention=%v", f.created, f.retention)
	}
	if f.groups[WorkerLogGroup] != 90 {
		t.Errorf("retention = %d, want 90", f.groups[WorkerLogGroup])
	}
}

// DescribeLogGroups filters by prefix; a group that only shares the prefix
// must not count as the worker log group.
func TestEnsureLogGroup_prefixMatchIsNotTheGroup(t *testing.T) {
	f := &fakeLogs{groups: map[string]int32{WorkerLogGroup + "-old": 7}}
	c := &LogsClient{client: f}

	got, err := c.EnsureLogGroup(context.Background(), WorkerLogGroup, 30)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got.Created || got.RetentionDays != 30 {
		t.Errorf("got %+v, want the group created with 30 days", got)
	}
	if f.groups[WorkerLogGroup+"-old"] != 7 {
		t.Errorf("other group's retention changed to %d", f.groups[WorkerLogGroup+"-old"])
	}
}

func TestDescribeLogGroup_paginates(t *testing.T) {
	// One group per page, in name order: /burst/workers, /burst/workers-a,
	// /burst/workers-b. Finding -b takes two NextToken round trips.
	f := &fakeLogs{pageSize: 1, groups: map[string]int32{
		WorkerLogGroup:        14,
		WorkerLogGroup + "-a": 0,
		WorkerLogGroup + "-b": 0,
	}}
	c := &LogsClient{client: f}

	got, err := c.DescribeLogGroup(context.Background(), WorkerLogGroup+"-b")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got.Exists {
		t.Errorf("group on the last page not found")
	}

	got, err = c.DescribeLogGroup(context.Background(), WorkerLogGroup)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := (LogGroupInfo{Exists: true, RetentionDays: 14}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}

	got, err = c.DescribeLogGroup(context.Background(), "/burst/other")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Exists {
		t.Errorf("missing group reported as existing")
	}
}

// A group created between DescribeLogGroups and CreateLogGroup (e.g. by a
// worker's awslogs driver) is treated as existing, and its retention is kept.
func TestEnsureLogGroup_createdConcurrently(t *testing.T) {
	f := &fakeLogs{groups: map[string]int32{}}
	f.onCreate = func() { f.groups[WorkerLogGroup] = 7 }
	c := &LogsClient{client: f}

	got, err := c.EnsureLogGroup(context.Background(), WorkerLogGroup, 30)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := (LogGroupSetup{RetentionDays: 7}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if len(f.retention) != 0 {
		t.Errorf("retention overridden: %v", f.retention)
	}
}

func TestEnsureLogGroup_errors(t *testing.T) {
	tests := []struct {
		name     string
		f        *fakeLogs
		wantStep string
	}{
		{"describe", &fakeLogs{groups: map[string]int32{}, describeErr: errors.New("AccessDenied")}, "check CloudWatch log group"},
		{"create", &fakeLogs{groups: map[string]int32{}, createErr: errors.New("AccessDenied")}, "create CloudWatch log group"},
		{"retention", &fakeLogs{groups: map[string]int32{WorkerLogGroup: 0}, retentionErr: errors.New("AccessDenied")}, "set CloudWatch log group retention"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &LogsClient{client: tt.f}
			_, err := c.EnsureLogGroup(context.Background(), WorkerLogGroup, 30)
			var setupErr *protocol.BurstSetupError
			if !errors.As(err, &setupErr) {
				t.Fatalf("expected BurstSetupError, got %T: %v", err, err)
			}
			if setupErr.Step != tt.wantStep {
				t.Errorf("Step = %q, want %q", setupErr.Step, tt.wantStep)
			}
		})
	}
}

func TestDeleteLogGroup(t *testing.T) {
	f := &fakeLogs{groups: map[string]int32{WorkerLogGroup: 30}}
	c := &LogsClient{client: f}

	deleted, err := c.DeleteLogGroup(context.Background(), WorkerLogGroup)
	if err != nil || !deleted {
		t.Fatalf("DeleteLogGroup = %v, %v; want true, nil", deleted, err)
	}
	if _, ok := f.groups[WorkerLogGroup]; ok {
		t.Error("group still exists")
	}
}

func TestDeleteLogGroup_notFoundIsSuccess(t *testing.T) {
	c := &LogsClient{client: &fakeLogs{groups: map[string]int32{}}}

	deleted, err := c.DeleteLogGroup(context.Background(), WorkerLogGroup)
	if err != nil || deleted {
		t.Errorf("DeleteLogGroup = %v, %v; want false, nil", deleted, err)
	}
}

func TestDeleteLogGroup_error(t *testing.T) {
	c := &LogsClient{client: &fakeLogs{groups: map[string]int32{WorkerLogGroup: 0}, deleteErr: errors.New("AccessDenied")}}

	if deleted, err := c.DeleteLogGroup(context.Background(), WorkerLogGroup); err == nil || deleted {
		t.Errorf("DeleteLogGroup = %v, %v; want false and an error", deleted, err)
	}
}
