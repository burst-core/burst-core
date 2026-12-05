package config

import (
	"strings"
	"testing"
)

const testAccount = "123456789012"

func TestDefaultBucketName(t *testing.T) {
	got, err := DefaultBucketName(testAccount, "us-east-1")
	if err != nil {
		t.Fatalf("DefaultBucketName: %v", err)
	}
	if want := "burst-123456789012-us-east-1"; got != want {
		t.Errorf("DefaultBucketName = %q, want %q", got, want)
	}
}

// Every name derived for a real AWS region must be a valid S3 bucket name,
// and well under the 63-character limit.
func TestDefaultBucketName_realRegionsAreValid(t *testing.T) {
	regions := []string{
		"us-east-1", "us-east-2", "us-west-1", "us-west-2",
		"ca-central-1", "ca-west-1", "mx-central-1", "sa-east-1",
		"eu-west-1", "eu-west-2", "eu-west-3", "eu-central-1", "eu-central-2",
		"eu-north-1", "eu-south-1", "eu-south-2",
		"ap-east-1", "ap-south-1", "ap-south-2",
		"ap-northeast-1", "ap-northeast-2", "ap-northeast-3",
		"ap-southeast-1", "ap-southeast-2", "ap-southeast-3", "ap-southeast-4",
		"ap-southeast-5", "ap-southeast-7",
		"me-south-1", "me-central-1", "il-central-1", "af-south-1",
		"cn-north-1", "cn-northwest-1",
		"us-gov-east-1", "us-gov-west-1",
		"us-iso-east-1", "us-isob-east-1", "us-isof-southeast-1", "eu-isoe-west-1",
	}
	for _, r := range regions {
		got, err := DefaultBucketName(testAccount, r)
		if err != nil {
			t.Errorf("DefaultBucketName(%q): %v", r, err)
			continue
		}
		if len(got) > 50 {
			t.Errorf("DefaultBucketName(%q) = %q is %d characters; expected well under 63", r, got, len(got))
		}
	}
}

func TestDefaultBucketName_errors(t *testing.T) {
	tests := []struct {
		name, account, region string
	}{
		{"empty account", "", "us-east-1"},
		{"empty region", testAccount, ""},
		{"uppercase region", testAccount, "US-EAST-1"},
		{"underscore", testAccount, "us_east_1"},
		{"dot", testAccount, "us.east.1"},
		{"trailing hyphen", testAccount, "us-east-"},
		// burst- (6) + account (12) + - (1) + 45 = 64 characters.
		{"too long", testAccount, strings.Repeat("a", 45)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DefaultBucketName(tt.account, tt.region)
			if err == nil {
				t.Errorf("DefaultBucketName(%q, %q) = %q, want error", tt.account, tt.region, got)
			}
		})
	}
}

func TestDefaultBucketName_maxLength(t *testing.T) {
	// burst- (6) + account (12) + - (1) + 44 = 63 characters: the S3 maximum.
	got, err := DefaultBucketName(testAccount, strings.Repeat("a", 44))
	if err != nil {
		t.Fatalf("63-character name rejected: %v", err)
	}
	if len(got) != 63 {
		t.Fatalf("len = %d, want 63", len(got))
	}
}

func TestValidateBucketName(t *testing.T) {
	tests := []struct {
		name  string
		valid bool
	}{
		{"burst-123456789012-us-east-1", true},
		{"abc", true},
		{"0ab", true},
		{strings.Repeat("a", 63), true},
		{"ab", false},
		{strings.Repeat("a", 64), false},
		{"Burst-us-east-1", false},
		{"burst_us_east_1", false},
		{"burst.us-east-1", false},
		{"burst us", false},
		{"-burst", false},
		{"burst-", false},
		{"", false},
	}
	for _, tt := range tests {
		err := validateBucketName(tt.name)
		if tt.valid && err != nil {
			t.Errorf("validateBucketName(%q) = %v, want nil", tt.name, err)
		}
		if !tt.valid && err == nil {
			t.Errorf("validateBucketName(%q) = nil, want error", tt.name)
		}
	}
}

func TestResolveBucket(t *testing.T) {
	const region = "us-east-1"
	defaultName := "burst-123456789012-us-east-1"
	matching := &Config{Region: region, S3Bucket: "burst-us-east-1"}
	otherRegion := &Config{Region: "us-west-2", S3Bucket: "burst-us-west-2"}
	noBucket := &Config{Region: region}

	tests := []struct {
		name       string
		flag       string
		existing   *Config
		wantBucket string
		wantSource BucketSource
	}{
		{"flag wins over matching config", "my-bucket", matching, "my-bucket", BucketFromFlag},
		{"flag without config", "my-bucket", nil, "my-bucket", BucketFromFlag},
		{"matching config keeps its bucket", "", matching, "burst-us-east-1", BucketFromConfig},
		{"config for another region is ignored", "", otherRegion, defaultName, BucketFromDefault},
		{"config without a bucket is ignored", "", noBucket, defaultName, BucketFromDefault},
		{"no config", "", nil, defaultName, BucketFromDefault},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, src, err := ResolveBucket(tt.flag, tt.existing, region, testAccount)
			if err != nil {
				t.Fatalf("ResolveBucket: %v", err)
			}
			if got != tt.wantBucket {
				t.Errorf("bucket = %q, want %q", got, tt.wantBucket)
			}
			if src != tt.wantSource {
				t.Errorf("source = %v, want %v", src, tt.wantSource)
			}
		})
	}
}

func TestResolveBucket_emptyRegionDoesNotMatchConfig(t *testing.T) {
	existing := &Config{S3Bucket: "burst-us-east-1"} // region missing from config
	if _, _, err := ResolveBucket("", existing, "", testAccount); err == nil {
		t.Error("expected an error when region is empty and no flag is set")
	}
}

func TestResolveBucket_defaultError(t *testing.T) {
	if _, _, err := ResolveBucket("", nil, "us-east-1", ""); err == nil {
		t.Error("expected an error when the account ID is empty")
	}
}
