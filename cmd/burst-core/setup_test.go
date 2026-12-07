package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scttfrdmn/burst-core/internal/config"
)

// TestSaveSetupConfig_rerunKeepsUserSettings: re-running setup over an
// existing ~/.burst/config.json updates the provisioned fields and keeps the
// user's settings, including the max_cost_per_job cost guard, and keys burst-core
// does not know (#63). It used to rebuild the file from the defaults.
func TestSaveSetupConfig_rerunKeepsUserSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	path := filepath.Join(home, ".burst", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	existingJSON := `{
  "region": "us-east-1",
  "s3_bucket": "my-bucket",
  "ecs_cluster": "burst-cluster",
  "ecr_base_uri": "123456789012.dkr.ecr.us-east-1.amazonaws.com",
  "execution_role_arn": "arn:aws:iam::123456789012:role/old-exec",
  "task_role_arn": "arn:aws:iam::123456789012:role/old-task",
  "default_cpu": 8,
  "default_memory_gb": 16,
  "default_workers": 50,
  "max_cost_per_job": 5,
  "cost_alert_threshold": 2.5,
  "backend": "fargate",
  "spot": true,
  "my_note": "keep me"
}`
	if err := os.WriteFile(path, []byte(existingJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	existing, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	p := config.Provisioned{
		Region:           "us-east-1",
		S3Bucket:         "my-bucket",
		ECSCluster:       "burst-cluster",
		ECRBaseURI:       "123456789012.dkr.ecr.us-east-1.amazonaws.com",
		ExecutionRoleARN: "arn:aws:iam::123456789012:role/burst-execution-role",
		TaskRoleARN:      "arn:aws:iam::123456789012:role/burst-task-role",
	}
	if err := saveSetupConfig(existing, p); err != nil {
		t.Fatalf("saveSetupConfig: %v", err)
	}

	got, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got.MaxCostPerJob != 5 {
		t.Errorf("max_cost_per_job = %v, want 5 (kept)", got.MaxCostPerJob)
	}
	if got.CostAlertThreshold != 2.5 || got.DefaultCPU != 8 || got.DefaultMemoryGB != 16 ||
		got.DefaultWorkers != 50 || !got.Spot || got.Backend != "fargate" {
		t.Errorf("user settings not kept: %+v", *got)
	}
	if got.ExecutionRoleARN != p.ExecutionRoleARN || got.TaskRoleARN != p.TaskRoleARN {
		t.Errorf("provisioned role ARNs not updated: %+v", *got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"my_note": "keep me"`) {
		t.Errorf("unknown key dropped:\n%s", data)
	}
}

// TestSaveSetupConfig_firstRun writes the defaults and the provisioned values.
func TestSaveSetupConfig_firstRun(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	p := config.Provisioned{Region: "us-west-2", S3Bucket: "b", ECSCluster: "burst-cluster",
		ECRBaseURI: "e", ExecutionRoleARN: "x", TaskRoleARN: "t"}
	if err := saveSetupConfig(nil, p); err != nil {
		t.Fatal(err)
	}
	got, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	d := config.DefaultConfig()
	if got.Region != "us-west-2" || got.S3Bucket != "b" || got.DefaultCPU != d.DefaultCPU ||
		got.DefaultWorkers != d.DefaultWorkers || got.MaxCostPerJob != 0 || got.Spot {
		t.Errorf("first-run config = %+v", *got)
	}
}
