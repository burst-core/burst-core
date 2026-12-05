package aji

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"

	internalaws "github.com/scttfrdmn/burst-core/internal/aws"
	"github.com/scttfrdmn/burst-core/pkg/protocol"
)

// workerLog receives worker diagnostics such as panic stack traces. On ECS,
// stderr goes to CloudWatch Logs.
var workerLog io.Writer = os.Stderr

// IsWorkerMode returns true if the binary was invoked with --aji-worker flag
// or the BURST_WORKER=1 environment variable is set.
//
// Users must add this check as the first line of main():
//
//	func main() {
//	    if aji.IsWorkerMode() {
//	        os.Exit(aji.RunWorker(context.Background()))
//	    }
//	    // ... normal application code
//	}
func IsWorkerMode() bool {
	if os.Getenv("BURST_WORKER") == "1" {
		return true
	}
	for _, arg := range os.Args[1:] {
		if arg == "--aji-worker" {
			return true
		}
	}
	return false
}

// RunWorker executes in worker mode: downloads a task from S3, executes the registered
// function on each item, and uploads the result. Returns an exit code for os.Exit.
//
// A panic in the registered function fails only the item being processed; its
// error is "panic: <value>" and the stack trace goes to stderr. Any other
// failure after the task is marked running, including a panic, writes the
// task's .error and status "failed" before RunWorker returns.
func RunWorker(ctx context.Context) int {
	if err := runWorker(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "aji worker error: %v\n", err)
		return 1
	}
	return 0
}

func runWorker(ctx context.Context) error {
	sessionID := os.Getenv("BURST_SESSION_ID")
	taskID := os.Getenv("BURST_TASK_ID")
	bucket := os.Getenv("BURST_S3_BUCKET")
	region := os.Getenv("BURST_REGION")
	fnName := os.Getenv("BURST_FUNCTION_NAME")

	for _, pair := range []struct{ key, val string }{
		{"BURST_SESSION_ID", sessionID},
		{"BURST_TASK_ID", taskID},
		{"BURST_S3_BUCKET", bucket},
		{"BURST_REGION", region},
		{"BURST_FUNCTION_NAME", fnName},
	} {
		if pair.val == "" {
			return fmt.Errorf("missing required env var: %s", pair.key)
		}
	}

	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return fmt.Errorf("loading AWS config: %w", err)
	}
	return runTask(ctx, internalaws.NewS3Client(awsCfg), bucket, sessionID, taskID, fnName)
}

// runTask marks the task running, calls the registered function on each item,
// then uploads the result and the final status ("done" or "partial").
//
// Once the task is marked running, every failure, including a panic outside
// the registered function, writes .error and status "failed" (best effort)
// before runTask returns, so the task never stays "running" after the worker
// exits.
func runTask(ctx context.Context, store objectStore, bucket, sessionID, taskID, fnName string) (err error) {
	keys := protocol.S3Keys(bucket, sessionID)

	// Signal running
	if err := store.PutObject(ctx, bucket, keys.StatusKey(taskID), []byte("running")); err != nil {
		return fmt.Errorf("writing running status: %w", err)
	}
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(workerLog, "aji worker panic: %v\n%s", r, debug.Stack())
			err = fmt.Errorf("panic: %v", r)
		}
		if err != nil {
			markTaskFailed(ctx, store, bucket, keys, taskID, err.Error())
		}
	}()

	entry, ok := lookupEntry(fnName)
	if !ok {
		return fmt.Errorf("function %q not registered", fnName)
	}

	// Download task
	taskData, err := store.GetObject(ctx, bucket, keys.TaskKey(taskID))
	if err != nil {
		return fmt.Errorf("downloading task: %w", err)
	}

	payload, err := DeserializeTask(taskData)
	if err != nil {
		return fmt.Errorf("deserializing task: %w", err)
	}

	items, err := DeserializeItems(payload.Items, entry.inputType)
	if err != nil {
		return fmt.Errorf("deserializing items: %w", err)
	}

	results := make([]any, len(items))
	errs := make([]string, len(items))
	anyFailed := false

	for i, item := range items {
		result, err := callRegistered(entry, item)
		if err != nil {
			errs[i] = err.Error()
			anyFailed = true
		} else {
			results[i] = result
		}
	}

	// Upload result
	resultData, err := SerializeResult(results, errs)
	if err != nil {
		return fmt.Errorf("serializing result: %w", err)
	}

	if err := store.PutObject(ctx, bucket, keys.ResultKey(taskID), resultData); err != nil {
		return fmt.Errorf("uploading result: %w", err)
	}

	status := "done"
	if anyFailed {
		status = "partial"
	}
	if err := store.PutObject(ctx, bucket, keys.StatusKey(taskID), []byte(status)); err != nil {
		return fmt.Errorf("writing %s status: %w", status, err)
	}
	return nil
}

// markTaskFailed writes msg as the task's .error, then sets its status to
// "failed". It is best effort: write failures are only logged. It does not
// inherit ctx's cancellation, so it still runs while the worker shuts down.
func markTaskFailed(ctx context.Context, store objectStore, bucket string, keys protocol.SessionKeys, taskID, msg string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := store.PutObject(ctx, bucket, keys.ErrorKey(taskID), []byte(msg)); err != nil {
		fmt.Fprintf(workerLog, "aji worker: writing error for %s: %v\n", taskID, err)
	}
	if err := store.PutObject(ctx, bucket, keys.StatusKey(taskID), []byte("failed")); err != nil {
		fmt.Fprintf(workerLog, "aji worker: writing failed status for %s: %v\n", taskID, err)
	}
}
