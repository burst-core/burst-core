package aji

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// captureWorkerLog redirects workerLog for the duration of the test.
func captureWorkerLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	orig := workerLog
	workerLog = &buf
	t.Cleanup(func() { workerLog = orig })
	return &buf
}

func putTask(t *testing.T, store *fakeStore, fnName string, items any) {
	t.Helper()
	data, err := SerializeTask(fnName, 0, items)
	if err != nil {
		t.Fatal(err)
	}
	store.set(taskKey(0), string(data))
}

func TestCallRegistered_recoversPanic(t *testing.T) {
	log := captureWorkerLog(t)
	Register("panicOnTwo", func(x int) (int, error) {
		if x == 2 {
			var s []int
			return s[x], nil // runtime panic: index out of range
		}
		return x, nil
	})
	entry, _ := lookupEntry("panicOnTwo")

	const want = "panic: runtime error: index out of range [2] with length 0"
	if _, err := callRegistered(entry, 2); err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if !strings.Contains(log.String(), "goroutine") {
		t.Errorf("expected a stack trace in the worker log, got:\n%s", log.String())
	}
	if got, err := callRegistered(entry, 3); err != nil || got != 3 {
		t.Fatalf("after a panic: got %v, %v; want 3, nil", got, err)
	}

	// A panic converting the item (wrong input type) is recovered too.
	if _, err := callRegistered(entry, "not an int"); err == nil || !strings.HasPrefix(err.Error(), "panic: ") {
		t.Fatalf("conversion panic: err = %v, want a panic error", err)
	}
}

func TestRunTask_panickingItemFailsAlone(t *testing.T) {
	captureWorkerLog(t)
	Register("panicOnOdd", func(x int) (int, error) {
		if x%2 == 1 {
			panic("odd")
		}
		return x * 10, nil
	})
	store := newFakeStore()
	putTask(t, store, "panicOnOdd", []int{2, 3, 4})

	if err := runTask(context.Background(), store, testBucket, testSession, "task-0000", "panicOnOdd"); err != nil {
		t.Fatalf("runTask: %v", err)
	}
	if s, _ := store.get(statusKey(0)); s != "partial" {
		t.Errorf("status = %q, want partial", s)
	}
	data, _ := store.get(resultKey(0))
	p, err := DeserializeResult([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"", "panic: odd", ""}; !reflect.DeepEqual(p.Errors, want) {
		t.Errorf("errors = %q, want %q", p.Errors, want)
	}
	if string(p.Results[0]) != "20" || string(p.Results[2]) != "40" {
		t.Errorf("results = %s, want 20 and 40 around the failed item", p.Results)
	}
}

func TestRunTask_success(t *testing.T) {
	Register("times3", func(x int) (int, error) { return x * 3, nil })
	store := newFakeStore()
	putTask(t, store, "times3", []int{1, 2})

	if err := runTask(context.Background(), store, testBucket, testSession, "task-0000", "times3"); err != nil {
		t.Fatalf("runTask: %v", err)
	}
	if s, _ := store.get(statusKey(0)); s != "done" {
		t.Errorf("status = %q, want done", s)
	}
	if _, ok := store.get(errorKey(0)); ok {
		t.Error("unexpected .error")
	}
}

// panicMarshaler panics when the worker serializes it, outside the
// registered function.
type panicMarshaler struct{}

func (panicMarshaler) MarshalJSON() ([]byte, error) { panic("marshal boom") }

func TestRunTask_failuresWriteFailedStatus(t *testing.T) {
	captureWorkerLog(t)
	Register("wInc", func(x int) (int, error) { return x + 1, nil })
	Register("wChan", func(x int) (chan int, error) { return make(chan int), nil })
	Register("wPanicMarshal", func(x int) (panicMarshaler, error) { return panicMarshaler{}, nil })

	failPut := func(key, body string) func(string, []byte) error {
		return func(k string, b []byte) error {
			if k == key && (body == "" || string(b) == body) {
				return errors.New("SlowDown")
			}
			return nil
		}
	}
	tests := []struct {
		name  string
		fn    string
		task  string // raw .task content; "" means none
		onPut func(string, []byte) error
		want  string
	}{
		{"unregistered function", "wNope", `{"items":[1],"function":"wNope"}`, nil, `function "wNope" not registered`},
		{"task download fails", "wInc", "", nil, "downloading task: "},
		{"malformed task", "wInc", "{nope", nil, "deserializing task: "},
		{"items of the wrong type", "wInc", `{"items":["a"],"function":"wInc"}`, nil, "deserializing items: "},
		{"result serialization fails", "wChan", `{"items":[1],"function":"wChan"}`, nil, "serializing result: "},
		{"result upload fails", "wInc", `{"items":[1],"function":"wInc"}`, failPut(resultKey(0), ""), "uploading result: SlowDown"},
		{"final status write fails", "wInc", `{"items":[1],"function":"wInc"}`, failPut(statusKey(0), "done"), "writing done status: SlowDown"},
		{"panic outside the registered function", "wPanicMarshal", `{"items":[1],"function":"wPanicMarshal"}`, nil, "panic: marshal boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			if tt.task != "" {
				store.set(taskKey(0), tt.task)
			}
			store.onPut = tt.onPut

			err := runTask(context.Background(), store, testBucket, testSession, "task-0000", tt.fn)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("runTask error = %v, want it to contain %q", err, tt.want)
			}
			if s, _ := store.get(statusKey(0)); s != "failed" {
				t.Errorf("status = %q, want failed", s)
			}
			if e, _ := store.get(errorKey(0)); !strings.Contains(e, tt.want) {
				t.Errorf(".error = %q, want it to contain %q", e, tt.want)
			}
		})
	}
}

func TestRunTask_cancelledContextStillMarksFailed(t *testing.T) {
	// The worker's context is cancelled (e.g. on SIGTERM) right after it marks
	// the task running, so downloading the task fails. Writing "failed" must
	// not inherit that cancellation.
	Register("wCancel", func(x int) (int, error) { return x, nil })
	store := newFakeStore()
	putTask(t, store, "wCancel", []int{1})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store.onPut = func(_ string, body []byte) error {
		if string(body) == "running" {
			cancel()
		}
		return nil
	}

	err := runTask(ctx, store, testBucket, testSession, "task-0000", "wCancel")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if s, _ := store.get(statusKey(0)); s != "failed" {
		t.Errorf("status = %q, want failed", s)
	}
	if e, _ := store.get(errorKey(0)); !strings.Contains(e, "downloading task") {
		t.Errorf(".error = %q, want the download error", e)
	}
}

func TestRunTask_runningStatusWriteFails(t *testing.T) {
	// Before "running" is written there is nothing to mark failed.
	store := newFakeStore()
	store.onPut = func(string, []byte) error { return errors.New("AccessDenied") }
	err := runTask(context.Background(), store, testBucket, testSession, "task-0000", "times3")
	if err == nil || !strings.Contains(err.Error(), "writing running status") {
		t.Fatalf("err = %v, want a running-status error", err)
	}
}
