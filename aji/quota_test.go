package aji

import (
	"context"
	"errors"
	"testing"
)

// fakeQuotas is a quotaGetter with fixed answers.
type fakeQuotas struct {
	onDemand, spot       float64
	onDemandErr, spotErr error
}

func (f fakeQuotas) GetFargateOnDemandVCPUQuota(context.Context) (float64, error) {
	return f.onDemand, f.onDemandErr
}

func (f fakeQuotas) GetFargateSpotVCPUQuota(context.Context) (float64, error) {
	return f.spot, f.spotErr
}

func TestFargateVCPUQuota(t *testing.T) {
	unreadable := errors.New("AccessDenied")
	tests := []struct {
		name     string
		q        fakeQuotas
		spot     bool
		wantName string
		wantVCPU float64
	}{
		{"on-demand", fakeQuotas{onDemand: 64, spot: 32}, false, quotaNameOnDemand, 64},
		{"on-demand unreadable is unknown", fakeQuotas{onDemandErr: unreadable}, false, quotaNameOnDemand, 0},
		{"spot", fakeQuotas{onDemand: 64, spot: 32}, true, quotaNameSpot, 32},
		{"spot unreadable falls back to on-demand", fakeQuotas{onDemand: 64, spotErr: unreadable}, true, quotaNameOnDemand, 64},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, vcpu := fargateVCPUQuota(context.Background(), tt.q, tt.spot)
			if name != tt.wantName || vcpu != tt.wantVCPU {
				t.Errorf("fargateVCPUQuota = (%q, %v), want (%q, %v)", name, vcpu, tt.wantName, tt.wantVCPU)
			}
		})
	}
}

func TestWorkersWithinQuota(t *testing.T) {
	tests := []struct {
		name           string
		requested, cpu int
		quota          float64
		want           int
		wantQuotaErr   bool
	}{
		{"unknown quota allows all", 10, 4, 0, 10, false},
		{"quota with room", 10, 2, 64, 10, false},
		{"quota exactly enough", 10, 2, 20, 10, false},
		{"quota short", 10, 4, 16, 4, false},
		{"fractional quota rounds down", 10, 2, 7.5, 3, false},
		{"room for one", 10, 4, 4, 1, false},
		{"quota below per-worker CPU", 10, 8, 4, 0, true},
		{"quota below CPU for a single worker", 1, 4, 2, 0, true},
		{"zero CPU does not divide by zero", 10, 0, 16, 10, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := workersWithinQuota(tt.requested, tt.cpu, quotaNameOnDemand, tt.quota)
			if got != tt.want {
				t.Errorf("workers = %d, want %d", got, tt.want)
			}
			if !tt.wantQuotaErr {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			var qe *BurstQuotaError
			if !errors.As(err, &qe) {
				t.Fatalf("expected BurstQuotaError, got %T: %v", err, err)
			}
			want := BurstQuotaError{
				RequestedWorkers: tt.requested,
				ActualWorkers:    0,
				QuotaName:        quotaNameOnDemand,
				QuotaValue:       tt.quota,
			}
			if *qe != want {
				t.Errorf("BurstQuotaError = %+v, want %+v", *qe, want)
			}
		})
	}
}
