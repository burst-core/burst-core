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

// fargateQuota is the Fargate vCPU quota that limits a job's workers.
type fargateQuota struct {
	name  string  // as reported in BurstQuotaError.QuotaName
	vcpu  float64 // the quota's value; when known, 0 is a real 0
	known bool    // false if Service Quotas had no value or could not be read
}

// fargateVCPUQuota returns the Fargate vCPU quota that limits a job's
// workers: the Spot quota for a Spot job if it can be read, otherwise the
// on-demand quota. It is unknown if neither can be read, which includes
// Service Quotas having no value for it (ErrQuotaNotFound).
func fargateVCPUQuota(ctx context.Context, qc quotaGetter, spot bool) fargateQuota {
	if spot {
		if v, err := qc.GetFargateSpotVCPUQuota(ctx); err == nil {
			return fargateQuota{name: quotaNameSpot, vcpu: v, known: true}
		}
	}
	v, err := qc.GetFargateOnDemandVCPUQuota(ctx)
	return fargateQuota{name: quotaNameOnDemand, vcpu: v, known: err == nil}
}

// workersWithinQuota returns how many of the requested workers, at cpu vCPUs
// each, fit in quota q. An unknown quota allows all of them. If not even one
// worker fits, including when the quota is a real 0, it returns
// BurstQuotaError with ActualWorkers 0.
func workersWithinQuota(requested, cpu int, q fargateQuota) (int, error) {
	if !q.known || cpu <= 0 {
		return requested, nil
	}
	fit := int(q.vcpu) / cpu
	if fit >= requested {
		return requested, nil
	}
	if fit < 1 {
		return 0, &BurstQuotaError{
			RequestedWorkers: requested,
			ActualWorkers:    0,
			QuotaName:        q.name,
			QuotaValue:       q.vcpu,
		}
	}
	return fit, nil
}
