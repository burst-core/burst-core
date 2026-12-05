package aji

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"

	internalaws "github.com/scttfrdmn/burst-core/internal/aws"
	"github.com/scttfrdmn/burst-core/pkg/protocol"
)

const (
	testBucket  = "burst-test"
	testSession = "go-20261204-a3f7b2c1"
)

var testKeys = protocol.S3Keys(testBucket, testSession)

func statusKey(i int) string { return testKeys.StatusKey(protocol.TaskID(i)) }
func errorKey(i int) string  { return testKeys.ErrorKey(protocol.TaskID(i)) }
func resultKey(i int) string { return testKeys.ResultKey(protocol.TaskID(i)) }
func taskKey(i int) string   { return testKeys.TaskKey(protocol.TaskID(i)) }

// fakeStore is an in-memory objectStore. Missing keys return *s3types.NoSuchKey
// and a done context fails the call, like the real client.
type fakeStore struct {
	mu      sync.Mutex
	objects map[string][]byte
	getErr  map[string]error
	// onPut, if set, can fail a PutObject by returning an error.
	onPut func(key string, body []byte) error
}

func newFakeStore() *fakeStore {
	return &fakeStore{objects: map[string][]byte{}, getErr: map[string]error{}}
}

func (f *fakeStore) GetObject(ctx context.Context, _, key string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.getErr[key]; err != nil {
		return nil, err
	}
	data, ok := f.objects[key]
	if !ok {
		return nil, &s3types.NoSuchKey{Message: aws.String("no such key: " + key)}
	}
	return append([]byte(nil), data...), nil
}

func (f *fakeStore) PutObject(ctx context.Context, _, key string, body []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.onPut != nil {
		if err := f.onPut(key, body); err != nil {
			return err
		}
	}
	f.objects[key] = append([]byte(nil), body...)
	return nil
}

func (f *fakeStore) set(key, val string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[key] = []byte(val)
}

func (f *fakeStore) get(key string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.objects[key]
	return string(v), ok
}

// fakeTaskLister is a sessionTaskLister returning fixed tasks or an error.
type fakeTaskLister struct {
	mu     sync.Mutex
	tasks  []internalaws.SessionTask
	err    error
	calls  int
	onList func(call int) // runs before the result is returned
}

func (f *fakeTaskLister) ListSessionTasks(_ context.Context, sessionID string) ([]internalaws.SessionTask, error) {
	f.mu.Lock()
	f.calls++
	call := f.calls
	f.mu.Unlock()
	if sessionID != testSession {
		return nil, errors.New("unexpected session " + sessionID)
	}
	if f.onList != nil {
		f.onList(call)
	}
	return f.tasks, f.err
}

func (f *fakeTaskLister) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func testTasks(store objectStore, lister sessionTaskLister, n int) sessionTasks {
	return sessionTasks{store: store, ecs: lister, bucket: testBucket, sessionID: testSession, taskCount: n}
}

// fastWatcher polls S3 and ECS every millisecond.
func fastWatcher(st sessionTasks, progress io.Writer) *taskWatcher {
	w := newTaskWatcher(st, progress)
	w.pollEvery = time.Millisecond
	w.livenessEvery = time.Millisecond
	return w
}

func int32p(v int32) *int32 { return &v }

func oomTask(taskID string) internalaws.SessionTask {
	return internalaws.SessionTask{
		TaskARN:       "arn:aws:ecs:us-east-1:123:task/burst-cluster/" + taskID,
		BurstTaskID:   taskID,
		LastStatus:    "STOPPED",
		StopCode:      "EssentialContainerExited",
		StoppedReason: "Essential container in task exited",
		Containers: []internalaws.ContainerState{{
			Name:     "worker",
			ExitCode: int32p(137),
			Reason:   "OutOfMemoryError: Container killed due to memory usage",
		}},
	}
}

// --- timeout ---

func TestWithTimeout_appliedToPoll(t *testing.T) {
	o := &options{Timeout: 50 * time.Millisecond}
	ctx, cancel := o.withTimeout(context.Background())
	defer cancel()
	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("withTimeout: expected a deadline when Timeout > 0")
	}

	// The tasks never finish and ECS has no record of them, so only the
	// timeout ends pollResults (the function Map, MapTolerant and Collect use).
	store := newFakeStore()
	store.set(statusKey(0), "running")
	begin := time.Now()
	err := pollResults(ctx, testTasks(store, &fakeTaskLister{}, 1), io.Discard)
	var te *BurstTimeoutError
	if !errors.As(err, &te) {
		t.Fatalf("expected BurstTimeoutError, got %T: %v", err, err)
	}
	if te.SessionID != testSession || te.Status.TasksTotal != 1 {
		t.Errorf("unexpected timeout error: %+v %+v", te, te.Status)
	}
	if elapsed := time.Since(begin); elapsed > 5*time.Second {
		t.Errorf("pollResults took %v; the timeout was not applied", elapsed)
	}
}

func TestWithTimeout_zeroMeansNone(t *testing.T) {
	o := &options{}
	ctx, cancel := o.withTimeout(context.Background())
	defer cancel()
	if _, ok := ctx.Deadline(); ok {
		t.Fatal("withTimeout: expected no deadline when Timeout is 0")
	}
}

func TestWaitAll_timeoutReportsLastCounts(t *testing.T) {
	store := newFakeStore()
	store.set(statusKey(0), "done")
	store.set(statusKey(1), "partial")
	store.set(statusKey(2), "running")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	err := fastWatcher(testTasks(store, nil, 3), nil).waitAll(ctx)
	var te *BurstTimeoutError
	if !errors.As(err, &te) {
		t.Fatalf("expected BurstTimeoutError, got %T: %v", err, err)
	}
	if te.Status.TasksComplete != 1 || te.Status.TasksFailed != 1 || te.Status.TasksTotal != 3 {
		t.Errorf("counts = %d complete, %d failed of %d; want 1, 1 of 3",
			te.Status.TasksComplete, te.Status.TasksFailed, te.Status.TasksTotal)
	}
}

// --- ECS liveness ---

func TestWatcher_stoppedTaskMarkedFailed(t *testing.T) {
	store := newFakeStore()
	store.set(statusKey(0), "done")
	store.set(statusKey(1), "running") // OOM-killed after it started
	// task-0002 never started: its image could not be pulled.
	lister := &fakeTaskLister{tasks: []internalaws.SessionTask{
		{BurstTaskID: "task-0000", LastStatus: "STOPPED", Containers: []internalaws.ContainerState{{ExitCode: int32p(0)}}},
		oomTask("task-0001"),
		{
			BurstTaskID:   "task-0002",
			LastStatus:    "STOPPED",
			StopCode:      "TaskFailedToStart",
			StoppedReason: "CannotPullContainerError: pull image manifest has been retried 5 time(s)",
		},
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := fastWatcher(testTasks(store, lister, 3), nil).waitAll(ctx); err != nil {
		t.Fatalf("waitAll: %v", err)
	}

	want := map[int]string{
		1: "ECS task stopped: OutOfMemoryError: Container killed due to memory usage (exit 137)",
		2: "ECS task stopped: CannotPullContainerError: pull image manifest has been retried 5 time(s)",
	}
	for i, reason := range want {
		if s, _ := store.get(statusKey(i)); s != "failed" {
			t.Errorf("task %d status = %q, want failed", i, s)
		}
		if e, _ := store.get(errorKey(i)); e != reason {
			t.Errorf("task %d .error = %q, want %q", i, e, reason)
		}
	}
	if s, _ := store.get(statusKey(0)); s != "done" {
		t.Errorf("task 0 status = %q, want done (untouched)", s)
	}
	if _, ok := store.get(errorKey(0)); ok {
		t.Error("task 0 should have no .error")
	}
}

func TestWatcher_stoppedTaskFinalStatusOnReread(t *testing.T) {
	// The worker writes "done" and exits between the client's status read and
	// its ECS check. The re-read must see "done" and leave it alone.
	store := newFakeStore()
	store.set(statusKey(0), "running")
	lister := &fakeTaskLister{
		tasks: []internalaws.SessionTask{{
			BurstTaskID: "task-0000",
			LastStatus:  "STOPPED",
			StopCode:    "EssentialContainerExited",
			Containers:  []internalaws.ContainerState{{Name: "worker", ExitCode: int32p(0)}},
		}},
		onList: func(int) { store.set(statusKey(0), "done") },
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := fastWatcher(testTasks(store, lister, 1), nil).waitAll(ctx); err != nil {
		t.Fatalf("waitAll: %v", err)
	}
	if s, _ := store.get(statusKey(0)); s != "done" {
		t.Errorf("status = %q, want done (not overwritten)", s)
	}
	if e, ok := store.get(errorKey(0)); ok {
		t.Errorf("unexpected .error %q", e)
	}
	if lister.callCount() == 0 {
		t.Error("expected an ECS liveness check")
	}
}

func TestWatcher_liveTasksNotMarked(t *testing.T) {
	store := newFakeStore()
	for i := range 4 {
		store.set(statusKey(i), "running")
	}
	stopped := oomTask("task-0002")
	lister := &fakeTaskLister{tasks: []internalaws.SessionTask{
		{BurstTaskID: "task-0000", LastStatus: "RUNNING"},
		{BurstTaskID: "task-0001", LastStatus: "DEPROVISIONING"}, // stopping, not stopped yet
		// task-0002 has a stopped and a running ECS task: still alive.
		stopped,
		{BurstTaskID: "task-0002", LastStatus: "RUNNING"},
		// task-0003 has no ECS record (not listed yet, or expired): no information.
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	err := fastWatcher(testTasks(store, lister, 4), nil).waitAll(ctx)
	var te *BurstTimeoutError
	if !errors.As(err, &te) {
		t.Fatalf("expected BurstTimeoutError, got %T: %v", err, err)
	}
	for i := range 4 {
		if s, _ := store.get(statusKey(i)); s != "running" {
			t.Errorf("task %d status = %q, want running", i, s)
		}
		if _, ok := store.get(errorKey(i)); ok {
			t.Errorf("task %d should have no .error", i)
		}
	}
	if lister.callCount() == 0 {
		t.Error("expected ECS liveness checks")
	}
}

func TestWatcher_livenessUnavailableKeepsPolling(t *testing.T) {
	// ListTasks unsupported or not permitted: warn once, keep polling S3.
	store := newFakeStore()
	store.set(statusKey(0), "running")
	lister := &fakeTaskLister{
		err: errors.New("UnknownOperationException: ListTasks"),
		onList: func(call int) {
			if call == 3 {
				store.set(statusKey(0), "done")
			}
		},
	}
	var progress bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := fastWatcher(testTasks(store, lister, 1), &progress).waitAll(ctx); err != nil {
		t.Fatalf("waitAll: %v", err)
	}
	if n := strings.Count(progress.String(), "Cannot check ECS task state"); n != 1 {
		t.Errorf("warning printed %d times, want 1:\n%s", n, progress.String())
	}
}

func TestWatcher_markFailedWriteErrorRetries(t *testing.T) {
	// If the client cannot write "failed", the task stays pending in memory
	// too, so S3 remains the source of truth; the next check retries.
	store := newFakeStore()
	store.set(statusKey(0), "running")
	var mu sync.Mutex
	failWrites := true
	store.onPut = func(key string, _ []byte) error {
		mu.Lock()
		defer mu.Unlock()
		if failWrites && key == statusKey(0) {
			return errors.New("SlowDown")
		}
		return nil
	}
	lister := &fakeTaskLister{
		tasks: []internalaws.SessionTask{oomTask("task-0000")},
		onList: func(call int) {
			if call == 3 {
				mu.Lock()
				failWrites = false
				mu.Unlock()
			}
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := fastWatcher(testTasks(store, lister, 1), nil).waitAll(ctx); err != nil {
		t.Fatalf("waitAll: %v", err)
	}
	if got := lister.callCount(); got < 3 {
		t.Errorf("liveness checks = %d, want >= 3 (retry until the write succeeds)", got)
	}
	if s, _ := store.get(statusKey(0)); s != "failed" {
		t.Errorf("status = %q, want failed", s)
	}
}

func TestWatcher_livenessInterval(t *testing.T) {
	store := newFakeStore()
	store.set(statusKey(0), "running")
	lister := &fakeTaskLister{}
	w := fastWatcher(testTasks(store, lister, 1), nil)
	w.livenessEvery = time.Hour
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	_ = w.waitAll(ctx)
	if n := lister.callCount(); n != 0 {
		t.Errorf("ECS checked %d times within the first liveness interval, want 0", n)
	}
}

func TestStoppedTaskReason(t *testing.T) {
	tests := []struct {
		name string
		task internalaws.SessionTask
		want string
	}{
		{"oom", oomTask("task-0000"), "ECS task stopped: OutOfMemoryError: Container killed due to memory usage (exit 137)"},
		{
			"spot interruption",
			internalaws.SessionTask{
				StopCode:      "SpotInterruption",
				StoppedReason: "Your Spot Task was interrupted.",
				Containers:    []internalaws.ContainerState{{Name: "worker", ExitCode: int32p(143)}},
			},
			"ECS task stopped: Your Spot Task was interrupted. (exit 143)",
		},
		{"stop code only", internalaws.SessionTask{StopCode: "TaskFailedToStart"}, "ECS task stopped: TaskFailedToStart"},
		{"nothing", internalaws.SessionTask{}, "ECS task stopped: no reason reported"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stoppedTaskReason(tt.task); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// --- failed tasks without .result (#40) ---

func putResult(t *testing.T, store *fakeStore, i int, results []any, errs []string) {
	t.Helper()
	data, err := SerializeResult(results, errs)
	if err != nil {
		t.Fatal(err)
	}
	store.set(resultKey(i), string(data))
}

// failedMiddleTask is three tasks of sizes 2, 2, 3. Task 1 failed as a whole
// (status "failed", .error, no .result); task 2 has one failed item.
func failedMiddleTask(t *testing.T) *fakeStore {
	store := newFakeStore()
	putResult(t, store, 0, []any{1, 2}, []string{"", ""})
	store.set(statusKey(0), "done")
	store.set(statusKey(1), "failed")
	store.set(errorKey(1), "deserializing items: boom\n")
	putResult(t, store, 2, []any{5, nil, 7}, []string{"", "item failed", ""})
	store.set(statusKey(2), "partial")
	return store
}

func TestDownloadResults_failedTaskGivesPartialError(t *testing.T) {
	store := failedMiddleTask(t)
	payloads, err := downloadResults(context.Background(), testTasks(store, nil, 3), []int{2, 2, 3})
	if err != nil {
		t.Fatalf("downloadResults: %v", err)
	}
	_, err = assembleResults[int](payloads)
	var pe *BurstPartialError
	if !errors.As(err, &pe) {
		t.Fatalf("expected BurstPartialError, got %T: %v", err, err)
	}
	if pe.FailedCount != 3 || pe.SuccessCount != 4 {
		t.Errorf("FailedCount=%d SuccessCount=%d, want 3 and 4", pe.FailedCount, pe.SuccessCount)
	}
	wantErrs := []string{"", "", "deserializing items: boom", "deserializing items: boom", "", "item failed", ""}
	if len(pe.Errors) != len(wantErrs) || len(pe.Results) != len(wantErrs) {
		t.Fatalf("got %d results, %d errors; want %d each", len(pe.Results), len(pe.Errors), len(wantErrs))
	}
	for i, want := range wantErrs {
		if pe.Errors[i] != want {
			t.Errorf("Errors[%d] = %q, want %q", i, pe.Errors[i], want)
		}
	}
	for i, want := range map[int]string{0: "1", 1: "2", 4: "5", 6: "7"} {
		if string(pe.Results[i]) != want {
			t.Errorf("Results[%d] = %s, want %s", i, pe.Results[i], want)
		}
	}
	if pe.Results[2] != nil || pe.Results[3] != nil {
		t.Errorf("failed task's results = %s, %s; want nil", pe.Results[2], pe.Results[3])
	}
}

func TestDownloadResults_failedTaskTolerant(t *testing.T) {
	store := failedMiddleTask(t)
	payloads, err := downloadResults(context.Background(), testTasks(store, nil, 3), []int{2, 2, 3})
	if err != nil {
		t.Fatalf("downloadResults: %v", err)
	}
	results, err := assembleResultsTolerant[int](payloads)
	if err != nil {
		t.Fatalf("assembleResultsTolerant: %v", err)
	}
	if len(results) != 7 {
		t.Fatalf("got %d results, want 7", len(results))
	}
	for i, want := range map[int]int{0: 1, 1: 2, 4: 5, 6: 7} {
		if results[i].Err != nil || results[i].Value != want {
			t.Errorf("results[%d] = %+v, want %d", i, results[i], want)
		}
	}
	for i, want := range map[int]string{2: "deserializing items: boom", 3: "deserializing items: boom", 5: "item failed"} {
		if results[i].Err == nil || results[i].Err.Error() != want {
			t.Errorf("results[%d].Err = %v, want %q", i, results[i].Err, want)
		}
	}
}

func TestDownloadResults_allTasksFailed(t *testing.T) {
	// Every item failing is still BurstPartialError, with SuccessCount 0. A
	// missing .error reads as "task failed".
	store := newFakeStore()
	store.set(statusKey(0), "failed")
	store.set(errorKey(0), "ECS task stopped: OutOfMemoryError: Container killed due to memory usage (exit 137)")
	store.set(statusKey(1), "failed")
	payloads, err := downloadResults(context.Background(), testTasks(store, nil, 2), []int{2, 1})
	if err != nil {
		t.Fatalf("downloadResults: %v", err)
	}
	_, err = assembleResults[int](payloads)
	var pe *BurstPartialError
	if !errors.As(err, &pe) {
		t.Fatalf("expected BurstPartialError, got %T: %v", err, err)
	}
	if pe.FailedCount != 3 || pe.SuccessCount != 0 {
		t.Errorf("FailedCount=%d SuccessCount=%d, want 3 and 0", pe.FailedCount, pe.SuccessCount)
	}
	if pe.Errors[2] != "task failed" {
		t.Errorf("Errors[2] = %q, want %q", pe.Errors[2], "task failed")
	}
}

func TestDownloadResults_collectCountsItemsFromTaskFile(t *testing.T) {
	// Collect has no chunk sizes in memory; it reads the .task file.
	store := newFakeStore()
	putResult(t, store, 0, []any{"a", "b"}, []string{"", ""})
	store.set(statusKey(0), "done")
	task, err := SerializeTask("f", 1, []string{"x", "y", "z"})
	if err != nil {
		t.Fatal(err)
	}
	store.set(taskKey(1), string(task))
	store.set(statusKey(1), "failed")
	store.set(errorKey(1), "panic: boom")

	payloads, err := downloadResults(context.Background(), testTasks(store, nil, 2), nil)
	if err != nil {
		t.Fatalf("downloadResults: %v", err)
	}
	_, err = assembleResults[string](payloads)
	var pe *BurstPartialError
	if !errors.As(err, &pe) {
		t.Fatalf("expected BurstPartialError, got %T: %v", err, err)
	}
	if pe.FailedCount != 3 || pe.SuccessCount != 2 {
		t.Errorf("FailedCount=%d SuccessCount=%d, want 3 and 2", pe.FailedCount, pe.SuccessCount)
	}
	want := []string{"", "", "panic: boom", "panic: boom", "panic: boom"}
	for i := range want {
		if pe.Errors[i] != want[i] {
			t.Errorf("Errors[%d] = %q, want %q", i, pe.Errors[i], want[i])
		}
	}
}

func TestDownloadResults_infrastructureErrors(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*fakeStore)
		sizes []int
		want  string
	}{
		{
			"missing result for a done task",
			func(s *fakeStore) { s.set(statusKey(0), "done") },
			[]int{1}, "downloading result task-0000",
		},
		{
			"missing result and status",
			func(*fakeStore) {},
			[]int{1}, "downloading result task-0000",
		},
		{
			"result read fails",
			func(s *fakeStore) { s.getErr[resultKey(0)] = errors.New("AccessDenied") },
			[]int{1}, "AccessDenied",
		},
		{
			"status read fails",
			func(s *fakeStore) { s.getErr[statusKey(0)] = errors.New("AccessDenied") },
			[]int{1}, "reading status task-0000",
		},
		{
			"error read fails",
			func(s *fakeStore) {
				s.set(statusKey(0), "failed")
				s.getErr[errorKey(0)] = errors.New("AccessDenied")
			},
			[]int{1}, "reading error task-0000",
		},
		{
			"malformed result",
			func(s *fakeStore) { s.set(resultKey(0), "{not json") },
			[]int{1}, "deserializing result task-0000",
		},
		{
			"failed task without a task file (Collect)",
			func(s *fakeStore) { s.set(statusKey(0), "failed") },
			nil, "reading task task-0000",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			tt.setup(store)
			_, err := downloadResults(context.Background(), testTasks(store, nil, 1), tt.sizes)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want an error containing %q", err, tt.want)
			}
			var pe *BurstPartialError
			if errors.As(err, &pe) {
				t.Fatal("infrastructure errors must not be BurstPartialError")
			}
		})
	}
}

func TestChunkSizes(t *testing.T) {
	chunks := chunkItems(make([]int, 11), 3)
	got := chunkSizes(chunks)
	if len(got) != 3 || got[0] != 3 || got[1] != 3 || got[2] != 5 {
		t.Errorf("chunkSizes = %v, want [3 3 5]", got)
	}
}

func TestFailedTaskPayloadJSON(t *testing.T) {
	// Synthesized payloads have nil results, like BurstPartialError documents.
	p := failedTaskPayload(2, "task failed")
	if len(p.Results) != 2 || p.Results[0] != nil || p.Errors[1] != "task failed" {
		t.Errorf("unexpected payload %+v", p)
	}
	if _, err := json.Marshal(p); err != nil {
		t.Errorf("payload must stay serializable: %v", err)
	}
}
