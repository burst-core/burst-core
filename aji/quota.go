package aji

import (
	"context"

	internalaws "github.com/scttfrdmn/burst-core/internal/aws"
)

// Names of the Fargate vCPU quotas, as reported in BurstQuotaError.QuotaName.
const (
	quotaNameOnDemand = "Fargate On-Demand vCPU resource count (" + internalaws.QuotaFargateOnDemandVCPU + ")"
	quotaNameSpot     = "Fargate Spot vCPU resource count (" + internalaws.QuotaFargateSpotVCPU + ")"
)

// quotaGetter is the subset of *internalaws.QuotaClient used to look up the
// Fargate vCPU quotas. Tests substitute a fake.
type quotaGetter interface {
	GetFargateOnDemandVCPUQuota(ctx context.Context) (float64, error)
	GetFargateSpotVCPUQuota(ctx context.Context) (float64, error)
}

// fargateVCPUQuota returns the name and value of the Fargate vCPU quota that
// limits a job's workers: the Spot quota for a Spot job if it can be read,
// otherwise the on-demand quota. The value is 0, meaning unknown, if neither
// can be read.
func fargateVCPUQuota(ctx context.Context, qc quotaGetter, spot bool) (name string, vcpu float64) {
	vcpu, _ = qc.GetFargateOnDemandVCPUQuota(ctx)
	if spot {
		if v, err := qc.GetFargateSpotVCPUQuota(ctx); err == nil {
			return quotaNameSpot, v
		}
	}
	return quotaNameOnDemand, vcpu
}

// workersWithinQuota returns how many of the requested workers, at cpu vCPUs
// each, fit in a vCPU quota of quotaVCPU. A quota of 0 is unknown and allows
// all of them. If not even one worker fits, it returns BurstQuotaError with
// ActualWorkers 0.
func workersWithinQuota(requested, cpu int, quotaName string, quotaVCPU float64) (int, error) {
	if quotaVCPU <= 0 || cpu <= 0 {
		return requested, nil
	}
	fit := int(quotaVCPU) / cpu
	if fit >= requested {
		return requested, nil
	}
	if fit < 1 {
		return 0, &BurstQuotaError{
			RequestedWorkers: requested,
			ActualWorkers:    0,
			QuotaName:        quotaName,
			QuotaValue:       quotaVCPU,
		}
	}
	return fit, nil
}
