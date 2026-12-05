package config

import (
	"errors"
	"fmt"
)

// BucketSource records where ResolveBucket found the S3 bucket name.
type BucketSource int

const (
	// BucketFromFlag means the name came from the --bucket flag.
	BucketFromFlag BucketSource = iota
	// BucketFromConfig means the name is the s3_bucket of an existing
	// ~/.burst/config.json for the same region.
	BucketFromConfig
	// BucketFromDefault means the name was derived by DefaultBucketName.
	BucketFromDefault
)

// DefaultBucketName returns the default S3 bucket name for an AWS account and
// region: burst-{accountID}-{region}, e.g. burst-123456789012-us-east-1.
//
// S3 bucket names are global across all AWS accounts, so the account ID is
// part of the name: a name without it can be owned by only one account in the
// world. The result is checked against S3 naming rules.
func DefaultBucketName(accountID, region string) (string, error) {
	if accountID == "" {
		return "", errors.New("default bucket name: AWS account ID is empty")
	}
	if region == "" {
		return "", errors.New("default bucket name: region is empty")
	}
	name := "burst-" + accountID + "-" + region
	if err := validateBucketName(name); err != nil {
		return "", fmt.Errorf("default bucket name: %w", err)
	}
	return name, nil
}

// ResolveBucket picks the S3 bucket that setup and teardown operate on, in
// this order:
//
//  1. flagBucket (the --bucket flag), if set;
//  2. existing.S3Bucket, if existing is a loaded ~/.burst/config.json whose
//     Region equals region, so an existing install keeps its bucket;
//  3. DefaultBucketName(accountID, region).
//
// existing may be nil when there is no config file.
func ResolveBucket(flagBucket string, existing *Config, region, accountID string) (string, BucketSource, error) {
	if flagBucket != "" {
		return flagBucket, BucketFromFlag, nil
	}
	if existing != nil && existing.S3Bucket != "" && region != "" && existing.Region == region {
		return existing.S3Bucket, BucketFromConfig, nil
	}
	name, err := DefaultBucketName(accountID, region)
	if err != nil {
		return "", BucketFromDefault, err
	}
	return name, BucketFromDefault, nil
}

// validateBucketName checks name against the subset of S3 bucket naming rules
// that burst-core uses for names it generates: 3 to 63 characters, only
// lowercase letters, digits and hyphens, beginning and ending with a letter or
// digit. (S3 also allows dots; generated names avoid them because they break
// virtual-hosted-style TLS.)
func validateBucketName(name string) error {
	if n := len(name); n < 3 || n > 63 {
		return fmt.Errorf("bucket name %q is %d characters; S3 requires 3 to 63", name, n)
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		alnum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if !alnum && c != '-' {
			return fmt.Errorf("bucket name %q contains %q; only lowercase letters, digits and hyphens are allowed", name, c)
		}
		if !alnum && (i == 0 || i == len(name)-1) {
			return fmt.Errorf("bucket name %q must begin and end with a lowercase letter or digit", name)
		}
	}
	return nil
}
