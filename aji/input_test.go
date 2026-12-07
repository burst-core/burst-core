package aji

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	internalaws "github.com/scttfrdmn/burst-core/internal/aws"
	internalconfig "github.com/scttfrdmn/burst-core/internal/config"
)

func inputTestDouble(x int) (int, error) { return 2 * x, nil }

func init() { Register("inputTestDouble", inputTestDouble) }

// emptyHome gives the test a HOME with no ~/.burst/config.json, so anything
// that reads the config fails with BurstSetupError.
func emptyHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

// writeTestConfig writes a valid ~/.burst/config.json under a new HOME, after
// edit (if not nil) has adjusted it.
func writeTestConfig(t *testing.T, edit func(*internalconfig.Config)) {
	t.Helper()
	emptyHome(t)
	cfg := &internalconfig.Config{
		Region:           "us-east-1",
		S3Bucket:         "burst-test",
		ECSCluster:       "burst-cluster",
		ECRBaseURI:       "123456789012.dkr.ecr.us-east-1.amazonaws.com",
		ExecutionRoleARN: "arn:aws:iam::123456789012:role/burst-execution-role",
		TaskRoleARN:      "arn:aws:iam::123456789012:role/burst-task-role",
		DefaultCPU:       2,
		DefaultMemoryGB:  4,
		DefaultWorkers:   10,
	}
	if edit != nil {
		edit(cfg)
	}
	if err := cfg.Save(); err != nil {
		t.Fatalf("writing config: %v", err)
	}
}

// quotaOnlyAWS points the AWS SDK at a loopback server that answers Service
// Quotas GetServiceQuota for the Fargate on-demand vCPU quota with vcpu, and
// fails the test on any other request. It returns the operations received.
func quotaOnlyAWS(t *testing.T, vcpu float64) func() []string {
	t.Helper()
	var mu sync.Mutex
	var ops []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		target := r.Header.Get("X-Amz-Target")
		mu.Lock()
		ops = append(ops, target)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		if target != "ServiceQuotasV20190624.GetServiceQuota" {
			t.Errorf("unexpected AWS request %s %s (target %q)", r.Method, r.URL.Path, target)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"__type":"ValidationException","message":"not faked"}`)
			return
		}
		var in struct{ ServiceCode, QuotaCode string }
		_ = json.Unmarshal(body, &in)
		if in.QuotaCode != internalaws.QuotaFargateOnDemandVCPU {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"__type":"NoSuchResourceException","message":"no such quota"}`)
			return
		}
		out, _ := json.Marshal(map[string]any{"Quota": map[string]any{
			"ServiceCode": in.ServiceCode, "QuotaCode": in.QuotaCode, "Value": vcpu,
		}})
		_, _ = w.Write(out)
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	t.Setenv("AWS_ENDPOINT_URL", srv.URL)
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "aws-config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "aws-credentials"))
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), ops...)
	}
}

func TestMap_emptyItems(t *testing.T) {
	emptyHome(t) // reading the config would fail
	for _, items := range [][]int{{}, nil} {
		got, err := Map(context.Background(), items, inputTestDouble)
		if err != nil {
			t.Fatalf("Map(%#v): %v", items, err)
		}
		if got == nil || len(got) != 0 {
			t.Errorf("Map(%#v) = %#v, want an empty, non-nil slice", items, got)
		}
	}
}

func TestMapTolerant_emptyItems(t *testing.T) {
	emptyHome(t) // reading the config would fail
	for _, items := range [][]int{{}, nil} {
		got, err := MapTolerant(context.Background(), items, inputTestDouble)
		if err != nil {
			t.Fatalf("MapTolerant(%#v): %v", items, err)
		}
		if got == nil || len(got) != 0 {
			t.Errorf("MapTolerant(%#v) = %#v, want an empty, non-nil slice", items, got)
		}
	}
}

func TestMap_emptyItemsStillChecksRegistration(t *testing.T) {
	emptyHome(t)
	unregistered := func(x int) (int, error) { return x, nil }
	if _, err := Map(context.Background(), []int{}, unregistered); err == nil {
		t.Error("Map with an unregistered function returned no error")
	}
}

func TestSubmit_emptyItems(t *testing.T) {
	emptyHome(t) // reading the config would fail
	s := &DetachedSession{}
	for _, items := range [][]int{{}, nil} {
		id, err := Submit(context.Background(), s, items, inputTestDouble)
		if !errors.Is(err, errNothingToSubmit) {
			t.Fatalf("Submit(%#v) = %q, %v; want errNothingToSubmit", items, id, err)
		}
	}
	if s.sessionID != "" || s.fnName != "" {
		t.Errorf("failed Submit changed the session: %+v", s)
	}
}

func TestValidateResources(t *testing.T) {
	tests := []struct {
		name string
		o    options
		want []string // substrings of the error; nil means no error
	}{
		{"valid", options{Workers: 1, CPU: 1, MemoryGB: 1}, nil},
		{"zero workers", options{Workers: 0, CPU: 2, MemoryGB: 4},
			[]string{"workers must be greater than 0, got 0", "WithWorkers", "default_workers"}},
		{"zero CPU", options{Workers: 10, CPU: 0, MemoryGB: 4},
			[]string{"CPU per worker must be greater than 0, got 0", "WithCPU", "default_cpu"}},
		{"negative memory", options{Workers: 10, CPU: 2, MemoryGB: -4},
			[]string{"memory per worker (GB) must be greater than 0, got -4", "WithMemory", "default_memory_gb"}},
		{"all three", options{Workers: -1},
			[]string{"workers must be", "CPU per worker must be", "memory per worker (GB) must be"}},
		{"fargate backend", options{Workers: 1, CPU: 1, MemoryGB: 1, Backend: "fargate"}, nil},
		{"ec2 backend", options{Workers: 1, CPU: 1, MemoryGB: 1, Backend: "ec2"},
			[]string{`backend "ec2" is not supported`, `"fargate" is the only backend`, "WithBackend", `"backend" in ~/.burst/config.json`}},
		{"misspelled backend", options{Workers: 1, CPU: 1, MemoryGB: 1, Backend: "Fargate"},
			[]string{`backend "Fargate" is not supported`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateResources(&tt.o)
			if tt.want == nil {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not contain %q", err, w)
				}
			}
		})
	}
}

// TestInvalidResources_noAWSCalls: invalid merged resources are rejected
// before any AWS call, whether they come from options or from the config.
func TestInvalidResources_noAWSCalls(t *testing.T) {
	ctx := context.Background()
	items := []int{1, 2, 3}

	t.Run("Map, negative default_cpu", func(t *testing.T) {
		writeTestConfig(t, func(c *internalconfig.Config) { c.DefaultCPU = -2 })
		calls := quotaOnlyAWS(t, 100)
		_, err := Map(ctx, items, inputTestDouble)
		if err == nil || !strings.Contains(err.Error(), "CPU per worker must be greater than 0, got -2") {
			t.Fatalf("Map error = %v", err)
		}
		if c := calls(); len(c) != 0 {
			t.Errorf("AWS calls before validation: %q", c)
		}
	})

	t.Run("MapTolerant, negative WithWorkers", func(t *testing.T) {
		writeTestConfig(t, nil)
		calls := quotaOnlyAWS(t, 100)
		_, err := MapTolerant(ctx, items, inputTestDouble, WithWorkers(-1))
		if err == nil || !strings.Contains(err.Error(), "workers must be greater than 0, got -1") {
			t.Fatalf("MapTolerant error = %v", err)
		}
		if c := calls(); len(c) != 0 {
			t.Errorf("AWS calls before validation: %q", c)
		}
	})

	t.Run("Submit, negative WithMemory", func(t *testing.T) {
		writeTestConfig(t, nil)
		calls := quotaOnlyAWS(t, 100)
		s, err := Session(ctx, WithMemory(-8))
		if err != nil {
			t.Fatalf("Session: %v", err)
		}
		_, err = Submit(ctx, s, items, inputTestDouble)
		if err == nil || !strings.Contains(err.Error(), "memory per worker (GB) must be greater than 0, got -8") {
			t.Fatalf("Submit error = %v", err)
		}
		if c := calls(); len(c) != 0 {
			t.Errorf("AWS calls before validation: %q", c)
		}
	})
}

// TestUnsupportedBackend_noAWSCalls: a backend other than "fargate", from
// WithBackend or from "backend" in the config, is rejected before any AWS
// call. RunTask only launches Fargate tasks, so "ec2" used to be accepted,
// recorded in the manifest and ignored (#86).
func TestUnsupportedBackend_noAWSCalls(t *testing.T) {
	ctx := context.Background()
	items := []int{1, 2, 3}
	const want = `backend "ec2" is not supported`
	check := func(t *testing.T, what string, err error, calls func() []string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s error = %v, want it to contain %q", what, err, want)
		}
		if c := calls(); len(c) != 0 {
			t.Errorf("AWS calls before the backend was rejected: %q", c)
		}
	}
	configEC2 := func(c *internalconfig.Config) { c.Backend = "ec2" }

	t.Run("Map, WithBackend", func(t *testing.T) {
		writeTestConfig(t, nil)
		calls := quotaOnlyAWS(t, 100)
		_, err := Map(ctx, items, inputTestDouble, WithBackend("ec2"))
		check(t, "Map", err, calls)
	})
	t.Run("Map, config", func(t *testing.T) {
		writeTestConfig(t, configEC2)
		calls := quotaOnlyAWS(t, 100)
		_, err := Map(ctx, items, inputTestDouble)
		check(t, "Map", err, calls)
	})
	t.Run("MapTolerant, WithBackend", func(t *testing.T) {
		writeTestConfig(t, nil)
		calls := quotaOnlyAWS(t, 100)
		_, err := MapTolerant(ctx, items, inputTestDouble, WithBackend("ec2"))
		check(t, "MapTolerant", err, calls)
	})
	t.Run("MapTolerant, config", func(t *testing.T) {
		writeTestConfig(t, configEC2)
		calls := quotaOnlyAWS(t, 100)
		_, err := MapTolerant(ctx, items, inputTestDouble)
		check(t, "MapTolerant", err, calls)
	})
	t.Run("Session, WithBackend", func(t *testing.T) {
		writeTestConfig(t, nil)
		calls := quotaOnlyAWS(t, 100)
		_, err := Session(ctx, WithBackend("ec2"))
		check(t, "Session", err, calls)
	})
	t.Run("Session, config", func(t *testing.T) {
		writeTestConfig(t, configEC2)
		calls := quotaOnlyAWS(t, 100)
		_, err := Session(ctx)
		check(t, "Session", err, calls)
	})
	t.Run("Submit", func(t *testing.T) {
		writeTestConfig(t, nil)
		calls := quotaOnlyAWS(t, 100)
		s := &DetachedSession{opts: options{Backend: "ec2"}}
		_, err := Submit(ctx, s, items, inputTestDouble)
		check(t, "Submit", err, calls)
	})
	t.Run("NewPool, WithBackend", func(t *testing.T) {
		writeTestConfig(t, nil)
		calls := quotaOnlyAWS(t, 100)
		_, err := NewPool(ctx, WithBackend("ec2"))
		check(t, "NewPool", err, calls)
	})
	t.Run("NewPool, config", func(t *testing.T) {
		writeTestConfig(t, configEC2)
		calls := quotaOnlyAWS(t, 100)
		_, err := NewPool(ctx)
		check(t, "NewPool", err, calls)
	})
}

// TestQuotaFitsNoWorker: when the vCPU quota is below the CPU of one worker,
// Map and MapTolerant return BurstQuotaError after the quota lookup, without
// calling ECR, S3 or ECS.
func TestQuotaFitsNoWorker(t *testing.T) {
	ctx := context.Background()
	items := []int{1, 2, 3}
	check := func(t *testing.T, err error, calls []string) {
		t.Helper()
		var qe *BurstQuotaError
		if !errors.As(err, &qe) {
			t.Fatalf("expected BurstQuotaError, got %T: %v", err, err)
		}
		if qe.RequestedWorkers != 3 || qe.ActualWorkers != 0 || qe.QuotaValue != 2 ||
			!strings.Contains(qe.QuotaName, internalaws.QuotaFargateOnDemandVCPU) {
			t.Errorf("BurstQuotaError = %+v", *qe)
		}
		if len(calls) == 0 {
			t.Error("no quota lookup reached AWS")
		}
		for _, c := range calls {
			if c != "ServiceQuotasV20190624.GetServiceQuota" {
				t.Errorf("AWS call %q after the quota check failed", c)
			}
		}
	}

	t.Run("Map", func(t *testing.T) {
		writeTestConfig(t, nil)
		calls := quotaOnlyAWS(t, 2)
		_, err := Map(ctx, items, inputTestDouble, WithWorkers(3), WithCPU(4))
		check(t, err, calls())
	})
	t.Run("MapTolerant", func(t *testing.T) {
		writeTestConfig(t, nil)
		calls := quotaOnlyAWS(t, 2)
		_, err := MapTolerant(ctx, items, inputTestDouble, WithWorkers(3), WithCPU(4))
		check(t, err, calls())
	})
	// A quota that reads as exactly 0 is a real 0, not an unknown quota (#53,
	// found in #74).
	t.Run("Map, quota 0", func(t *testing.T) {
		writeTestConfig(t, nil)
		calls := quotaOnlyAWS(t, 0)
		_, err := Map(ctx, items, inputTestDouble, WithWorkers(3), WithCPU(4))
		var qe *BurstQuotaError
		if !errors.As(err, &qe) || qe.QuotaValue != 0 || qe.ActualWorkers != 0 {
			t.Fatalf("expected BurstQuotaError for a 0 quota, got %T: %v", err, err)
		}
		for _, c := range calls() {
			if c != "ServiceQuotasV20190624.GetServiceQuota" {
				t.Errorf("AWS call %q after the quota check failed", c)
			}
		}
	})
}

func TestAvgChunkSize(t *testing.T) {
	for _, tt := range []struct{ items, chunks, want int }{
		{10, 3, 3},
		{12, 4, 3},
		{0, 0, 0},
		{5, 0, 0},
	} {
		if got := avgChunkSize(tt.items, tt.chunks); got != tt.want {
			t.Errorf("avgChunkSize(%d, %d) = %d, want %d", tt.items, tt.chunks, got, tt.want)
		}
	}
}
