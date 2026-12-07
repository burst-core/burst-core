package aji

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	internalconfig "github.com/scttfrdmn/burst-core/internal/config"
	internalcost "github.com/scttfrdmn/burst-core/internal/cost"
	"github.com/scttfrdmn/burst-core/pkg/protocol"
)

// configWithLimits sets spot, a cost limit and a cost alert in the config.
func configWithLimits(c *internalconfig.Config) {
	c.Spot = true
	c.MaxCostPerJob = 0.01
	c.CostAlertThreshold = 0.02
}

// TestApplyConfig_explicitZeroOverridesConfig: WithSpot(false),
// WithMaxCost(0) and WithCostAlert(0) win over spot, max_cost_per_job and
// cost_alert_threshold in the config; without them the config applies (#53).
func TestApplyConfig_explicitZeroOverridesConfig(t *testing.T) {
	writeTestConfig(t, configWithLimits)

	o := &options{}
	for _, opt := range []Option{WithSpot(false), WithMaxCost(0), WithCostAlert(0)} {
		opt(o)
	}
	if _, err := applyConfig(o); err != nil {
		t.Fatal(err)
	}
	if o.Spot || o.MaxCost != 0 || o.CostAlert != 0 {
		t.Errorf("explicit options: spot %v, max cost %v, cost alert %v; want false, 0, 0", o.Spot, o.MaxCost, o.CostAlert)
	}

	o = &options{}
	if _, err := applyConfig(o); err != nil {
		t.Fatal(err)
	}
	if !o.Spot || o.MaxCost != 0.01 || o.CostAlert != 0.02 {
		t.Errorf("no options: spot %v, max cost %v, cost alert %v; want the config's true, 0.01, 0.02", o.Spot, o.MaxCost, o.CostAlert)
	}

	// Merging again, as Submit does for a Session, changes nothing.
	o = &options{}
	WithSpot(false)(o)
	if _, err := applyConfig(o); err != nil {
		t.Fatal(err)
	}
	if _, err := applyConfig(o); err != nil {
		t.Fatal(err)
	}
	if o.Spot {
		t.Error("a second merge brought back spot from the config")
	}
}

// TestMaxCostZero_disablesConfigLimit: with max_cost_per_job in the config,
// Map and PoolMap refuse the job, unless WithMaxCost(0) disables the limit.
// A vCPU quota below one worker then stops them with BurstQuotaError, which
// shows they passed the cost check without reaching ECR, S3 or ECS.
func TestMaxCostZero_disablesConfigLimit(t *testing.T) {
	ctx := context.Background()
	items := []int{1, 2, 3}
	opts := []Option{WithWorkers(3), WithCPU(4)}
	wantErr := func(t *testing.T, err error, cost bool) {
		t.Helper()
		var ce *BurstCostLimitError
		var qe *BurstQuotaError
		if cost && !errors.As(err, &ce) {
			t.Fatalf("expected BurstCostLimitError, got %T: %v", err, err)
		}
		if !cost && !errors.As(err, &qe) {
			t.Fatalf("expected BurstQuotaError after the cost check, got %T: %v", err, err)
		}
	}

	t.Run("Map, config limit applies", func(t *testing.T) {
		writeTestConfig(t, configWithLimits)
		quotaOnlyAWS(t, 2)
		_, err := Map(ctx, items, inputTestDouble, opts...)
		wantErr(t, err, true)
	})
	t.Run("Map, WithMaxCost(0)", func(t *testing.T) {
		writeTestConfig(t, configWithLimits)
		quotaOnlyAWS(t, 2)
		_, err := Map(ctx, items, inputTestDouble, append(opts, WithMaxCost(0))...)
		wantErr(t, err, false)
	})
	t.Run("PoolMap, WithMaxCost(0)", func(t *testing.T) {
		writeTestConfig(t, configWithLimits)
		quotaOnlyAWS(t, 2)
		p, err := NewPool(ctx, append(opts, WithMaxCost(0))...)
		if err != nil {
			t.Fatal(err)
		}
		_, err = PoolMap(ctx, p, items, inputTestDouble)
		wantErr(t, err, false)
	})
	t.Run("PoolMapTolerant, WithMaxCost(0)", func(t *testing.T) {
		writeTestConfig(t, configWithLimits)
		quotaOnlyAWS(t, 2)
		p, err := NewPool(ctx, append(opts, WithMaxCost(0))...)
		if err != nil {
			t.Fatal(err)
		}
		_, err = PoolMapTolerant(ctx, p, items, inputTestDouble)
		wantErr(t, err, false)
	})
}

// TestPoolMap_keepsArchAndBinaryPath: PoolMap runs with every option the
// pool was created with. It used to drop WithArch and WithWorkerBinaryPath,
// so it looked up the amd64 image of the running binary.
func TestPoolMap_keepsArchAndBinaryPath(t *testing.T) {
	bin := writeBinary(t, "worker", "pool worker binary")
	fake := &fakeAWS{t: t} // no image: Map stops at the image check
	useFakeAWS(t, fake, nil)
	ctx := context.Background()
	p, err := NewPool(ctx, WithArch("arm64"), WithWorkerBinaryPath(bin))
	if err != nil {
		t.Fatal(err)
	}
	_, err = PoolMap(ctx, p, []int{1, 2}, submitTestDouble)
	var se *BurstSetupError
	if !errors.As(err, &se) {
		t.Fatalf("expected BurstSetupError for the missing image, got %T: %v", err, err)
	}
	var lookups int
	for _, c := range fake.recorded() {
		if c.op != "ecr:BatchGetImage" {
			continue
		}
		lookups++
		if _, tag := imageLookupTag(t, c); tag != mustEnvHash(t, bin)+"-arm64" {
			t.Errorf("PoolMap looked up tag %s, want the arm64 image of %s", tag, bin)
		}
	}
	if lookups != 1 {
		t.Errorf("%d image lookups, want 1", lookups)
	}
}

func payload(errs ...string) *resultPayload {
	p := &resultPayload{Results: make([]json.RawMessage, len(errs)), Errors: errs}
	for i, e := range errs {
		if e == "" {
			p.Results[i] = json.RawMessage("1")
		}
	}
	return p
}

// TestSessionOutcome: the final manifest status is complete only if every
// item succeeded, partial if some failed and failed if all did (#53). A task
// counts as failed if any of its items did.
func TestSessionOutcome(t *testing.T) {
	tests := []struct {
		name             string
		payloads         []*resultPayload
		want             string
		wantOK, wantFail int
	}{
		{"all succeeded", []*resultPayload{payload("", ""), payload("")}, protocol.StatusComplete, 2, 0},
		{"one item failed", []*resultPayload{payload("", "boom"), payload("")}, protocol.StatusPartial, 1, 1},
		{"one task failed as a whole", []*resultPayload{payload(""), failedTaskPayload(2, "ECS task stopped")}, protocol.StatusPartial, 1, 1},
		{"every item failed", []*resultPayload{payload("a"), failedTaskPayload(3, "x")}, protocol.StatusFailed, 0, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, ok, failed := sessionOutcome(tt.payloads)
			if status != tt.want || ok != tt.wantOK || failed != tt.wantFail {
				t.Errorf("sessionOutcome = %q, %d done, %d failed; want %q, %d, %d", status, ok, failed, tt.want, tt.wantOK, tt.wantFail)
			}
		})
	}
}

// TestRecordOutcome: the final manifest gets the outcome, the task counts,
// the time since launch began, and a cost for the tasks actually launched,
// not for the workers allowed (#53).
func TestRecordOutcome(t *testing.T) {
	m := &protocol.Manifest{
		SessionStatus: protocol.SessionStatus{Status: protocol.StatusRunning, TasksTotal: 2},
		WorkersActual: 10, // more workers than items: only 2 tasks ran
		CPU:           2,
		MemoryGB:      4,
		TaskCount:     2,
	}
	launched := time.Now().Add(-time.Hour)
	elapsed := recordOutcome(m, []*resultPayload{payload(""), payload("boom")}, launched)

	if elapsed < time.Hour || elapsed > time.Hour+time.Minute {
		t.Errorf("elapsed = %v, want about 1h (since launch began)", elapsed)
	}
	if m.Status != protocol.StatusPartial || m.TasksComplete != 1 || m.TasksFailed != 1 {
		t.Errorf("status %q, %d complete, %d failed; want partial, 1, 1", m.Status, m.TasksComplete, m.TasksFailed)
	}
	if math.Abs(m.ElapsedSeconds-elapsed.Seconds()) > 1e-6 {
		t.Errorf("ElapsedSeconds = %v, want %v", m.ElapsedSeconds, elapsed.Seconds())
	}
	want := internalcost.EstimateCost(2, 4, 2, elapsed.Hours())
	if math.Abs(m.CostActual-want) > 1e-9 {
		t.Errorf("CostActual = %v, want %v (2 tasks, not 10 workers)", m.CostActual, want)
	}
	if m.UpdatedAt.IsZero() {
		t.Error("UpdatedAt not set")
	}
}

// TestSessionTimeout: once the session exists, an error while ctx is done
// is reported as BurstTimeoutError for that session (#53, found in #61).
func TestSessionTimeout(t *testing.T) {
	m := &protocol.Manifest{SessionStatus: protocol.SessionStatus{
		SessionID: "go-20261206-abcdef01", Status: protocol.StatusRunning, TasksTotal: 4, CreatedAt: time.Now(),
	}}
	launchErr := errors.New("launching task task-0001: context deadline exceeded")

	if err := sessionTimeout(context.Background(), launchErr, m); err != launchErr {
		t.Errorf("live ctx: got %v, want the error unchanged", err)
	}
	if err := sessionTimeout(context.Background(), nil, m); err != nil {
		t.Errorf("nil error: got %v", err)
	}

	done, cancel := context.WithCancel(context.Background())
	cancel()
	var te *BurstTimeoutError
	if err := sessionTimeout(done, launchErr, m); !errors.As(err, &te) {
		t.Fatalf("done ctx: got %T %v, want BurstTimeoutError", err, err)
	}
	if te.SessionID != m.SessionID || te.Status == nil || te.Status.SessionID != m.SessionID || te.Status.TasksTotal != 4 {
		t.Errorf("BurstTimeoutError = %+v, status %+v", te, te.Status)
	}
	// One that already is a BurstTimeoutError, from polling, is kept.
	poll := &BurstTimeoutError{SessionID: "x"}
	if err := sessionTimeout(done, poll, m); err != poll {
		t.Errorf("got %v, want the poll's BurstTimeoutError", err)
	}
}

// TestMap_timeoutDuringLaunch: WithTimeout expiring while RunTask is in
// flight gives BurstTimeoutError naming the session, not a wrapped
// context.DeadlineExceeded (#53, found in #61).
func TestMap_timeoutDuringLaunch(t *testing.T) {
	fake := &fakeAWS{t: t, image: ptr(ociIndex("linux/amd64")), runTaskBlocks: true}
	useFakeAWS(t, fake, nil)
	_, err := Map(context.Background(), []int{1, 2}, submitTestDouble, WithWorkers(2), WithTimeout(2*time.Second))
	var te *BurstTimeoutError
	if !errors.As(err, &te) {
		t.Fatalf("expected BurstTimeoutError, got %T: %v", err, err)
	}
	if !strings.HasPrefix(te.SessionID, "go-") {
		t.Errorf("BurstTimeoutError.SessionID = %q, want the session's ID", te.SessionID)
	}
	var ran bool
	for _, c := range fake.recorded() {
		ran = ran || c.op == "ecs:RunTask"
	}
	if !ran {
		t.Error("Map timed out before RunTask")
	}
}

// TestSubmit_noWaves: Submit launches every task and returns. With
// fargate_quota_vcpu set it used to launch in waves and wait for the first
// wave to finish, although the caller may exit after Submit (#53).
func TestSubmit_noWaves(t *testing.T) {
	bin := writeBinary(t, "worker", "submit worker binary")
	fake := &fakeAWS{t: t, image: ptr(ociIndex("linux/amd64"))}
	useFakeAWS(t, fake, func(c *internalconfig.Config) { c.FargateQuotaVCPU = 1 })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := Session(ctx, WithWorkers(2), WithCPU(1), WithWorkerBinaryPath(bin))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Submit(ctx, s, []int{1, 2, 3, 4}, submitTestDouble); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if runs := countOps(fake, "ecs:RunTask"); runs != 2 {
		t.Errorf("Submit ran %d tasks, want 2", runs)
	}
}

// TestSubmit_capsWorkersAtQuota: like Map, Submit runs fewer workers when
// the vCPU quota fits fewer, and returns BurstQuotaError before writing
// anything when it fits none.
func TestSubmit_capsWorkersAtQuota(t *testing.T) {
	ctx := context.Background()
	bin := writeBinary(t, "worker", "submit worker binary")

	t.Run("fits one of two", func(t *testing.T) {
		fake := &fakeAWS{t: t, image: ptr(ociIndex("linux/amd64")), onDemandVCPU: ptr(2.0)}
		useFakeAWS(t, fake, nil)
		s, err := Session(ctx, WithWorkers(2), WithCPU(2), WithWorkerBinaryPath(bin))
		if err != nil {
			t.Fatal(err)
		}
		id, err := Submit(ctx, s, []int{1, 2, 3, 4}, submitTestDouble)
		if err != nil {
			t.Fatalf("Submit: %v", err)
		}
		if runs := countOps(fake, "ecs:RunTask"); runs != 1 {
			t.Errorf("Submit ran %d tasks, want 1", runs)
		}
		if s.taskCount != 1 {
			t.Errorf("session task count = %d, want 1", s.taskCount)
		}
		var m protocol.Manifest
		for _, c := range fake.recorded() {
			if c.op == "s3:PutObject" && c.key == "sessions/"+id+"/manifest.json" {
				if err := json.Unmarshal(c.body, &m); err != nil {
					t.Fatal(err)
				}
				break
			}
		}
		if m.WorkersRequested != 2 || m.WorkersActual != 1 || m.TaskCount != 1 {
			t.Errorf("manifest workers %d requested, %d actual, %d tasks; want 2, 1, 1", m.WorkersRequested, m.WorkersActual, m.TaskCount)
		}
	})
	t.Run("fits none", func(t *testing.T) {
		fake := &fakeAWS{t: t, image: ptr(ociIndex("linux/amd64")), onDemandVCPU: ptr(1.0)}
		useFakeAWS(t, fake, nil)
		s, err := Session(ctx, WithWorkers(2), WithCPU(2), WithWorkerBinaryPath(bin))
		if err != nil {
			t.Fatal(err)
		}
		_, err = Submit(ctx, s, []int{1, 2, 3, 4}, submitTestDouble)
		var qe *BurstQuotaError
		if !errors.As(err, &qe) {
			t.Fatalf("expected BurstQuotaError, got %T: %v", err, err)
		}
		if puts := countOps(fake, "s3:PutObject"); puts != 0 {
			t.Errorf("Submit wrote %d S3 objects before the quota error", puts)
		}
	})
}

func countOps(fake *fakeAWS, op string) int {
	n := 0
	for _, c := range fake.recorded() {
		if c.op == op {
			n++
		}
	}
	return n
}
