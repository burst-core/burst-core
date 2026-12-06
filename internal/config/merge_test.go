package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var testProvisioned = Provisioned{
	Region:           "us-east-1",
	S3Bucket:         "burst-123456789012-us-east-1",
	ECSCluster:       "burst-cluster",
	ECRBaseURI:       "123456789012.dkr.ecr.us-east-1.amazonaws.com",
	ExecutionRoleARN: "arn:aws:iam::123456789012:role/burst-execution-role",
	TaskRoleARN:      "arn:aws:iam::123456789012:role/burst-task-role",
}

// userConfig is an existing config whose user settings all differ from the
// defaults, and whose provisioned fields differ from testProvisioned.
func userConfig() *Config {
	return &Config{
		Region:             "us-east-1",
		S3Bucket:           "my-old-bucket",
		ECSCluster:         "old-cluster",
		ECRBaseURI:         "old.dkr.ecr.us-east-1.amazonaws.com",
		ExecutionRoleARN:   "arn:aws:iam::123456789012:role/old-exec",
		TaskRoleARN:        "arn:aws:iam::123456789012:role/old-task",
		DefaultCPU:         8,
		DefaultMemoryGB:    16,
		DefaultWorkers:     50,
		MaxCostPerJob:      5,
		CostAlertThreshold: 2.5,
		Backend:            "fargate",
		Spot:               true,
		FargateQuotaVCPU:   256,
	}
}

// TestMergeSetup_keepsUserSettings: a setup re-run replaces only the fields
// setup provisions and keeps every user setting, above all max_cost_per_job,
// the cost guard (#63).
func TestMergeSetup_keepsUserSettings(t *testing.T) {
	existing := userConfig()
	before := *existing

	got := MergeSetup(existing, testProvisioned)

	want := *existing
	want.Region = testProvisioned.Region
	want.S3Bucket = testProvisioned.S3Bucket
	want.ECSCluster = testProvisioned.ECSCluster
	want.ECRBaseURI = testProvisioned.ECRBaseURI
	want.ExecutionRoleARN = testProvisioned.ExecutionRoleARN
	want.TaskRoleARN = testProvisioned.TaskRoleARN
	if !configsEqual(*got, want) {
		t.Errorf("MergeSetup =\n%+v\nwant\n%+v", *got, want)
	}
	if !configsEqual(*existing, before) {
		t.Errorf("MergeSetup modified existing: %+v", *existing)
	}
}

// TestMergeSetup_otherRegionKeepsUserSettings: the user settings are not
// regional, so they are kept when setup moves to another region too.
func TestMergeSetup_otherRegionKeepsUserSettings(t *testing.T) {
	existing := userConfig()
	existing.Region = "eu-west-1"
	got := MergeSetup(existing, testProvisioned)
	if got.Region != "us-east-1" || got.S3Bucket != testProvisioned.S3Bucket {
		t.Errorf("provisioned fields not replaced: %+v", *got)
	}
	if got.MaxCostPerJob != 5 || got.DefaultCPU != 8 || !got.Spot {
		t.Errorf("user settings lost: %+v", *got)
	}
}

// TestMergeSetup_noExistingConfig: a first setup writes the defaults.
func TestMergeSetup_noExistingConfig(t *testing.T) {
	got := MergeSetup(nil, testProvisioned)
	want := *DefaultConfig()
	want.Region = testProvisioned.Region
	want.S3Bucket = testProvisioned.S3Bucket
	want.ECSCluster = testProvisioned.ECSCluster
	want.ECRBaseURI = testProvisioned.ECRBaseURI
	want.ExecutionRoleARN = testProvisioned.ExecutionRoleARN
	want.TaskRoleARN = testProvisioned.TaskRoleARN
	if !configsEqual(*got, want) {
		t.Errorf("MergeSetup(nil) =\n%+v\nwant\n%+v", *got, want)
	}
}

// TestLoadSave_keepsUnknownKeys: keys Config has no field for, such as
// another library's settings, survive a load and save, and their values are
// unchanged.
func TestLoadSave_keepsUnknownKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	in := `{
  "region": "us-east-1",
  "s3_bucket": "b",
  "max_cost_per_job": 5,
  "python": {"worker_image": "custom", "retries": [1, 2]},
  "note": "kept"
}`
	if err := os.WriteFile(path, []byte(in), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.S3Bucket = "new-bucket"
	if err := saveTo(cfg, path); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("saved config is not JSON: %v\n%s", err, data)
	}
	if out["s3_bucket"] != "new-bucket" || out["max_cost_per_job"] != 5.0 {
		t.Errorf("known fields = %v, %v", out["s3_bucket"], out["max_cost_per_job"])
	}
	if out["note"] != "kept" {
		t.Errorf(`"note" = %v, want "kept"`, out["note"])
	}
	py, _ := json.Marshal(out["python"])
	if string(py) != `{"retries":[1,2],"worker_image":"custom"}` {
		t.Errorf(`"python" = %s`, py)
	}
	// Known fields keep the struct order; unknown keys follow them.
	if i, j := strings.Index(string(data), `"fargate_quota_vcpu"`), strings.Index(string(data), `"note"`); i < 0 || j < i {
		t.Errorf("unknown keys are not after the known fields:\n%s", data)
	}

	// A known key never appears twice, even if extra somehow holds it.
	cfg.extra["region"] = json.RawMessage(`"stale"`)
	if err := saveTo(cfg, path); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if n := strings.Count(string(data), `"region"`); n != 1 {
		t.Errorf(`"region" appears %d times:\n%s`, n, data)
	}
	if reloaded, err := loadFrom(path); err != nil || reloaded.Region != "us-east-1" {
		t.Errorf("reloaded region = %v, %v", reloaded, err)
	}
}

// configsEqual compares the exported fields; extra is compared by the
// load/save test.
func configsEqual(a, b Config) bool {
	a.extra, b.extra = nil, nil
	return reflect.DeepEqual(a, b)
}
