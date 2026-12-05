package aji

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	internalaws "github.com/scttfrdmn/burst-core/internal/aws"
	internalcost "github.com/scttfrdmn/burst-core/internal/cost"
	"github.com/scttfrdmn/burst-core/pkg/protocol"
)

// objectStore is the subset of *internalaws.S3Client used by the upload, poll,
// download and worker paths. Tests substitute an in-memory fake.
type objectStore interface {
	GetObject(ctx context.Context, bucket, key string) ([]byte, error)
	PutObject(ctx context.Context, bucket, key string, body []byte) error
}

// sessionTaskLister is the subset of *internalaws.ECSClient used to check
// whether a session's workers are still alive. Tests substitute a fake.
type sessionTaskLister interface {
	ListSessionTasks(ctx context.Context, sessionID string) ([]internalaws.SessionTask, error)
}

const (
	// statusPollInterval is how often the client reads task status files.
	statusPollInterval = 2 * time.Second
	// livenessCheckInterval is how often the client asks ECS whether the
	// workers of unfinished tasks are still alive.
	livenessCheckInterval = 15 * time.Second
)

// chunkItems splits items into n equal-sized chunks.
// The last chunk absorbs any remainder so all items are included.
func chunkItems[T any](items []T, n int) [][]T {
	if n <= 0 || len(items) == 0 {
		return nil
	}
	if n > len(items) {
		n = len(items)
	}
	size := len(items) / n
	chunks := make([][]T, n)
	start := 0
	for i := range chunks {
		end := start + size
		if i == n-1 {
			end = len(items) // last chunk absorbs remainder
		}
		chunks[i] = items[start:end]
		start = end
	}
	return chunks
}

// avgChunkSize returns the average number of items per chunk, or 0 when
// there are no chunks.
func avgChunkSize(items, chunks int) int {
	if chunks <= 0 {
		return 0
	}
	return items / chunks
}

// chunkSizes returns the item count of each chunk.
func chunkSizes[T any](chunks [][]T) []int {
	sizes := make([]int, len(chunks))
	for i, c := range chunks {
		sizes[i] = len(c)
	}
	return sizes
}

type uploadArgs struct {
	s3c       objectStore
	bucket    string
	sessionID string
	fnName    string
}

// uploadTasks serializes and uploads all task files to S3 concurrently.
func uploadTasks[T any](ctx context.Context, args uploadArgs, chunks [][]T) error {
	const maxConcurrent = 20
	sem := make(chan struct{}, maxConcurrent)
	errCh := make(chan error, len(chunks))
	var wg sync.WaitGroup

	keys := protocol.S3Keys(args.bucket, args.sessionID)

	for i, chunk := range chunks {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, c []T) {
			defer wg.Done()
			defer func() { <-sem }()

			data, err := SerializeTask(args.fnName, idx, c)
			if err != nil {
				errCh <- fmt.Errorf("serializing chunk %d: %w", idx, err)
				return
			}
			taskID := protocol.TaskID(idx)
			if err := args.s3c.PutObject(ctx, args.bucket, keys.TaskKey(taskID), data); err != nil {
				errCh <- fmt.Errorf("uploading task %s: %w", taskID, err)
			}
		}(i, chunk)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		return err
	}
	return nil
}

type launchOpts struct {
	ecsc             *internalaws.ECSClient
	s3c              objectStore
	imageURI         string
	sessionID        string
	bucket           string
	region           string
	fnName           string
	taskCount        int
	cpu              int
	memoryMB         int
	executionRoleARN string
	taskRoleARN      string
	subnets          []string
	securityGroups   []string
	spot             bool
	quotaVCPU        float64
	arch             string // "amd64" or "arm64"
}

// launchWorkers registers one ECS task definition per session, then launches tasks in waves.
// Wave size is determined by the Fargate vCPU quota divided by per-task CPU.
// Each wave waits for completion before the next wave is launched.
func launchWorkers(ctx context.Context, opts launchOpts) error {
	// One family per session; ListSessionTasks finds the session's tasks by it.
	family := internalaws.SessionTaskFamily(opts.sessionID)
	staticEnv := map[string]string{
		"BURST_SESSION_ID": opts.sessionID,
		"BURST_S3_BUCKET":  opts.bucket,
		"BURST_REGION":     opts.region,
		"BURST_LANG":       "go",
	}
	taskDefARN, err := opts.ecsc.RegisterTaskDefinition(
		ctx, family, opts.imageURI, opts.cpu, opts.memoryMB,
		opts.executionRoleARN, opts.taskRoleARN, staticEnv, opts.arch,
	)
	if err != nil {
		return fmt.Errorf("registering task definition: %w", err)
	}

	// Wave size: floor(quota vCPUs / per-task CPUs), capped at taskCount
	waveSize := opts.taskCount
	if opts.quotaVCPU > 0 && opts.cpu > 0 {
		ws := int(opts.quotaVCPU) / opts.cpu
		if ws > 0 && ws < waveSize {
			waveSize = ws
		}
	}

	for launched := 0; launched < opts.taskCount; launched += waveSize {
		end := launched + waveSize
		if end > opts.taskCount {
			end = opts.taskCount
		}
		for i := launched; i < end; i++ {
			taskID := protocol.TaskID(i)
			_, err := opts.ecsc.RunTask(ctx, internalaws.RunTaskOptions{
				TaskDefinitionARN: taskDefARN,
				Subnets:           opts.subnets,
				SecurityGroups:    opts.securityGroups,
				UseSpot:           opts.spot,
				ContainerEnvOverrides: map[string]string{
					"BURST_TASK_ID":       taskID,
					"BURST_FUNCTION_NAME": opts.fnName,
				},
				SessionID: opts.sessionID,
				TaskID:    taskID,
			})
			if err != nil {
				return fmt.Errorf("launching task %s: %w", taskID, err)
			}
		}
		// Wait for this wave before launching the next one
		if end < opts.taskCount {
			st := sessionTasks{
				store:     opts.s3c,
				ecs:       opts.ecsc,
				bucket:    opts.bucket,
				sessionID: opts.sessionID,
				taskCount: opts.taskCount,
			}
			if err := waitForTasks(ctx, st, launched, end); err != nil {
				return err
			}
		}
	}
	return nil
}

// sessionTasks names a session's tasks in S3 and, for liveness checks, in ECS.
type sessionTasks struct {
	store     objectStore
	ecs       sessionTaskLister // nil: S3 status files only, no liveness checks
	bucket    string
	sessionID string
	taskCount int
}

// isTerminalStatus reports whether a task status file value is final.
func isTerminalStatus(s string) bool {
	switch s {
	case "done", "failed", "partial":
		return true
	}
	return false
}

// taskWatcher polls the S3 status files of a session's tasks. Every
// livenessEvery it also asks ECS whether the workers of unfinished tasks are
// still alive. When a worker's ECS task has stopped without writing a terminal
// status (OOM kill, image pull failure, crash, Spot interruption), the watcher
// writes the task's .error and status "failed" on the worker's behalf, so Map,
// Collect, DetachedSession.Status and the CLI all see the same state.
//
// ECS keeps stopped tasks visible for only about an hour, and they are found
// by the session's task definition family (see ListSessionTasks). A worker
// that died longer ago than that, or whose task definition was already
// deregistered, cannot be detected, and waiting falls back to the context
// deadline.
type taskWatcher struct {
	sessionTasks
	pollEvery     time.Duration
	livenessEvery time.Duration
	progress      io.Writer // nil: no progress lines

	statuses       []string // last status read per task index
	livenessWarned bool
}

func newTaskWatcher(st sessionTasks, progress io.Writer) *taskWatcher {
	return &taskWatcher{
		sessionTasks:  st,
		pollEvery:     statusPollInterval,
		livenessEvery: livenessCheckInterval,
		progress:      progress,
		statuses:      make([]string, st.taskCount),
	}
}

// waitAll waits until every task has a terminal status, writing progress
// lines. It returns BurstTimeoutError if ctx is done first.
func (w *taskWatcher) waitAll(ctx context.Context) error {
	start := time.Now()
	if err := w.wait(ctx, 0, w.taskCount); err != nil {
		done, failed := w.counts()
		return &BurstTimeoutError{
			SessionID: w.sessionID,
			Status: &protocol.SessionStatus{
				SessionID:      w.sessionID,
				Status:         protocol.StatusRunning,
				TasksTotal:     w.taskCount,
				TasksComplete:  done,
				TasksFailed:    failed,
				ElapsedSeconds: time.Since(start).Seconds(),
			},
		}
	}
	return nil
}

// wait blocks until tasks [start, end) all have a terminal status. It returns
// ctx.Err() if ctx is done first.
func (w *taskWatcher) wait(ctx context.Context, start, end int) error {
	ticker := time.NewTicker(w.pollEvery)
	defer ticker.Stop()
	began := time.Now()
	lastLiveness := began

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		w.refresh(ctx, start, end)
		if w.ecs != nil && !w.allTerminal(start, end) && time.Since(lastLiveness) >= w.livenessEvery {
			w.checkLiveness(ctx, start, end)
			lastLiveness = time.Now()
		}
		if w.progress != nil {
			done, failed := w.counts()
			fmt.Fprint(w.progress, internalcost.ProgressLine(done+failed, w.taskCount, time.Since(began)))
		}
		if w.allTerminal(start, end) {
			return nil
		}
	}
}

// refresh re-reads the status file of every unfinished task in [start, end).
// A missing or unreadable status file leaves the task pending.
func (w *taskWatcher) refresh(ctx context.Context, start, end int) {
	keys := protocol.S3Keys(w.bucket, w.sessionID)
	for i := start; i < end; i++ {
		if isTerminalStatus(w.statuses[i]) {
			continue
		}
		data, err := w.store.GetObject(ctx, w.bucket, keys.StatusKey(protocol.TaskID(i)))
		if err != nil {
			continue
		}
		w.statuses[i] = string(data)
	}
}

func (w *taskWatcher) allTerminal(start, end int) bool {
	for i := start; i < end; i++ {
		if !isTerminalStatus(w.statuses[i]) {
			return false
		}
	}
	return true
}

// counts returns the number of done tasks and of failed or partial tasks,
// as last read.
func (w *taskWatcher) counts() (done, failed int) {
	for _, s := range w.statuses {
		switch s {
		case "done":
			done++
		case "failed", "partial":
			failed++
		}
	}
	return done, failed
}

// checkLiveness asks ECS for the session's tasks and marks every unfinished
// task in [start, end) whose worker has stopped as failed. If ECS cannot be
// queried, nothing is marked and polling carries on with S3 status only.
func (w *taskWatcher) checkLiveness(ctx context.Context, start, end int) {
	tasks, err := w.ecs.ListSessionTasks(ctx, w.sessionID)
	if err != nil {
		if ctx.Err() == nil && !w.livenessWarned && w.progress != nil {
			fmt.Fprintf(w.progress, "\n⚠ Cannot check ECS task state (%v); waiting on S3 status files only\n", err)
		}
		w.livenessWarned = true
		return
	}
	byID := map[string][]internalaws.SessionTask{}
	for _, t := range tasks {
		if t.BurstTaskID != "" {
			byID[t.BurstTaskID] = append(byID[t.BurstTaskID], t)
		}
	}

	keys := protocol.S3Keys(w.bucket, w.sessionID)
	for i := start; i < end; i++ {
		if isTerminalStatus(w.statuses[i]) {
			continue
		}
		taskID := protocol.TaskID(i)
		stopped, ok := stoppedTask(byID[taskID])
		if !ok {
			continue
		}
		// The worker may have written its final status just before it exited.
		data, err := w.store.GetObject(ctx, w.bucket, keys.StatusKey(taskID))
		if err == nil && isTerminalStatus(string(data)) {
			w.statuses[i] = string(data)
			continue
		}
		if err != nil && !internalaws.IsNoSuchKey(err) {
			continue // cannot tell; try again at the next check
		}
		reason := stoppedTaskReason(stopped)
		if err := w.store.PutObject(ctx, w.bucket, keys.ErrorKey(taskID), []byte(reason)); err != nil {
			continue
		}
		if err := w.store.PutObject(ctx, w.bucket, keys.StatusKey(taskID), []byte("failed")); err != nil {
			continue
		}
		w.statuses[i] = "failed"
	}
}

// stoppedTask returns the ECS task to report for a burst task if every ECS
// task launched for it has stopped. It returns false if there is none (ECS
// has no record, or not yet) or if one is still alive.
func stoppedTask(ts []internalaws.SessionTask) (internalaws.SessionTask, bool) {
	if len(ts) == 0 {
		return internalaws.SessionTask{}, false
	}
	for _, t := range ts {
		if t.LastStatus != "STOPPED" {
			return internalaws.SessionTask{}, false
		}
	}
	return ts[len(ts)-1], true
}

// stoppedTaskReason describes why a worker's ECS task stopped, e.g.
//
//	ECS task stopped: OutOfMemoryError: Container killed due to memory usage (exit 137)
func stoppedTaskReason(t internalaws.SessionTask) string {
	var detail string
	var exitCode *int32
	for _, c := range t.Containers {
		if detail == "" {
			detail = c.Reason
		}
		if exitCode == nil {
			exitCode = c.ExitCode
		}
	}
	if detail == "" {
		detail = t.StoppedReason
	}
	if detail == "" {
		detail = t.StopCode
	}
	if detail == "" {
		detail = "no reason reported"
	}
	msg := "ECS task stopped: " + detail
	if exitCode != nil {
		msg += fmt.Sprintf(" (exit %d)", *exitCode)
	}
	return msg
}

// waitForTasks waits until tasks [start, end) have a terminal status, with
// the same ECS liveness checks as pollResults. It returns ctx.Err() if ctx is
// done first.
func waitForTasks(ctx context.Context, st sessionTasks, start, end int) error {
	return newTaskWatcher(st, nil).wait(ctx, start, end)
}

// countTaskStatuses returns the count of done tasks and failed/partial tasks.
// Tasks whose status file does not yet exist are counted as pending (neither done nor failed).
func countTaskStatuses(ctx context.Context, s3c objectStore, bucket, sessionID string, taskCount int) (done, failed int, err error) {
	keys := protocol.S3Keys(bucket, sessionID)
	for i := range taskCount {
		taskID := protocol.TaskID(i)
		data, getErr := s3c.GetObject(ctx, bucket, keys.StatusKey(taskID))
		if getErr != nil {
			continue // pending
		}
		switch string(data) {
		case "done":
			done++
		case "failed", "partial":
			failed++
		}
	}
	return done, failed, nil
}

// pollResults polls task status files every 2 seconds, and ECS task state
// every 15 seconds, until all tasks reach a terminal state. Progress lines are
// written to w. Returns BurstTimeoutError if ctx is done first.
func pollResults(ctx context.Context, st sessionTasks, w io.Writer) error {
	return newTaskWatcher(st, w).waitAll(ctx)
}

// downloadResults downloads all result files concurrently and returns them in task order.
//
// A task whose status is "failed" and that has no .result (its worker failed
// before running any item, or died) gets a synthesized payload with one error
// per item in its chunk, carrying the task's .error text ("task failed" if
// there is none). chunkSizes gives each chunk's item count; when it is nil, as
// in Collect, the count is read from the task's .task file.
func downloadResults(ctx context.Context, st sessionTasks, chunkSizes []int) ([]*resultPayload, error) {
	payloads := make([]*resultPayload, st.taskCount)
	var mu sync.Mutex
	var wg sync.WaitGroup
	errCh := make(chan error, st.taskCount)
	sem := make(chan struct{}, 20)

	for i := range st.taskCount {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int) {
			defer wg.Done()
			defer func() { <-sem }()

			p, err := downloadResult(ctx, st, idx, chunkSizes)
			if err != nil {
				errCh <- err
				return
			}
			mu.Lock()
			payloads[idx] = p
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		return nil, err
	}
	return payloads, nil
}

// downloadResult returns task idx's result payload; see downloadResults.
func downloadResult(ctx context.Context, st sessionTasks, idx int, chunkSizes []int) (*resultPayload, error) {
	keys := protocol.S3Keys(st.bucket, st.sessionID)
	taskID := protocol.TaskID(idx)

	data, resultErr := st.store.GetObject(ctx, st.bucket, keys.ResultKey(taskID))
	if resultErr == nil {
		p, err := DeserializeResult(data)
		if err != nil {
			return nil, fmt.Errorf("deserializing result %s: %w", taskID, err)
		}
		return p, nil
	}
	if !internalaws.IsNoSuchKey(resultErr) {
		return nil, fmt.Errorf("downloading result %s: %w", taskID, resultErr)
	}

	// No .result: only a failed task may lack one.
	status, err := st.store.GetObject(ctx, st.bucket, keys.StatusKey(taskID))
	if err != nil && !internalaws.IsNoSuchKey(err) {
		return nil, fmt.Errorf("reading status %s: %w", taskID, err)
	}
	if string(status) != "failed" {
		return nil, fmt.Errorf("downloading result %s: %w", taskID, resultErr)
	}

	msg := "task failed"
	errText, err := st.store.GetObject(ctx, st.bucket, keys.ErrorKey(taskID))
	switch {
	case err == nil:
		if s := strings.TrimSpace(string(errText)); s != "" {
			msg = s
		}
	case !internalaws.IsNoSuchKey(err):
		return nil, fmt.Errorf("reading error %s: %w", taskID, err)
	}

	var n int
	if idx < len(chunkSizes) {
		n = chunkSizes[idx]
	} else if n, err = countTaskItems(ctx, st, taskID); err != nil {
		return nil, err
	}
	return failedTaskPayload(n, msg), nil
}

// countTaskItems returns the number of items in a task's .task file.
func countTaskItems(ctx context.Context, st sessionTasks, taskID string) (int, error) {
	keys := protocol.S3Keys(st.bucket, st.sessionID)
	data, err := st.store.GetObject(ctx, st.bucket, keys.TaskKey(taskID))
	if err != nil {
		return 0, fmt.Errorf("reading task %s to count its items: %w", taskID, err)
	}
	p, err := DeserializeTask(data)
	if err != nil {
		return 0, fmt.Errorf("counting items in task %s: %w", taskID, err)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(p.Items, &items); err != nil {
		return 0, fmt.Errorf("counting items in task %s: %w", taskID, err)
	}
	return len(items), nil
}

// failedTaskPayload is the result of a task that failed as a whole: n items,
// each with a nil result and the error msg.
func failedTaskPayload(n int, msg string) *resultPayload {
	p := &resultPayload{
		Results: make([]json.RawMessage, n),
		Errors:  make([]string, n),
	}
	for i := range p.Errors {
		p.Errors[i] = msg
	}
	return p
}

// assembleResults[U] flattens all result chunks into the original item order.
// Returns BurstPartialError if any items failed, including when all of them did.
func assembleResults[U any](payloads []*resultPayload) ([]U, error) {
	var allRaw []json.RawMessage
	var allErrors []string
	anyFailed := false

	for _, p := range payloads {
		for i, raw := range p.Results {
			allRaw = append(allRaw, raw)
			errStr := ""
			if i < len(p.Errors) {
				errStr = p.Errors[i]
			}
			allErrors = append(allErrors, errStr)
			if errStr != "" {
				anyFailed = true
			}
		}
	}

	if anyFailed {
		failedCount, successCount := 0, 0
		for _, e := range allErrors {
			if e != "" {
				failedCount++
			} else {
				successCount++
			}
		}
		return nil, &BurstPartialError{
			Results:      allRaw,
			Errors:       allErrors,
			FailedCount:  failedCount,
			SuccessCount: successCount,
		}
	}

	results := make([]U, len(allRaw))
	for i, raw := range allRaw {
		if err := json.Unmarshal(raw, &results[i]); err != nil {
			return nil, fmt.Errorf("deserializing result[%d]: %w", i, err)
		}
	}
	return results, nil
}

// assembleResultsTolerant[U] flattens result chunks like assembleResults but never returns
// BurstPartialError. Instead it returns per-item errors alongside results.
// Infrastructure errors (malformed JSON) are still returned as the error return.
func assembleResultsTolerant[U any](payloads []*resultPayload) ([]Result[U], error) {
	var out []Result[U]
	for _, p := range payloads {
		for i, raw := range p.Results {
			var r Result[U]
			errStr := ""
			if i < len(p.Errors) {
				errStr = p.Errors[i]
			}
			if errStr != "" {
				r.Err = fmt.Errorf("%s", errStr)
			} else if raw != nil {
				if err := json.Unmarshal(raw, &r.Value); err != nil {
					return nil, fmt.Errorf("deserializing result: %w", err)
				}
			}
			out = append(out, r)
		}
	}
	return out, nil
}
