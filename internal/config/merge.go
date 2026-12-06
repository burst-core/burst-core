package config

import "maps"

// Provisioned holds the values burst-core setup provisions. Setup owns these
// fields of ~/.burst/config.json; every other field is the user's.
type Provisioned struct {
	Region           string
	S3Bucket         string
	ECSCluster       string
	ECRBaseURI       string
	ExecutionRoleARN string
	TaskRoleARN      string
}

// MergeSetup returns the config that burst-core setup saves: existing, the
// loaded ~/.burst/config.json or nil if there is none, with only the fields
// setup provisions replaced by p. Everything else is kept, in whatever region
// existing was for: default_cpu, default_memory_gb, default_workers,
// max_cost_per_job, cost_alert_threshold, backend, spot, fargate_quota_vcpu and
// any keys Config has no field for. With no existing config, those get the
// defaults. existing is not modified.
func MergeSetup(existing *Config, p Provisioned) *Config {
	var c Config
	if existing != nil {
		c = *existing
		c.extra = maps.Clone(existing.extra)
	} else {
		c = *DefaultConfig()
	}
	c.Region = p.Region
	c.S3Bucket = p.S3Bucket
	c.ECSCluster = p.ECSCluster
	c.ECRBaseURI = p.ECRBaseURI
	c.ExecutionRoleARN = p.ExecutionRoleARN
	c.TaskRoleARN = p.TaskRoleARN
	return &c
}
