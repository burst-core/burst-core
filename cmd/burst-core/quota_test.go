package main

import (
	"errors"
	"fmt"
	"testing"

	internalaws "github.com/scttfrdmn/burst-core/internal/aws"
)

func TestClassifyQuotaErr(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want quotaOutcome
	}{
		{"nil", nil, quotaKnown},
		{"bare sentinel", internalaws.ErrQuotaNotFound, quotaUnknown},
		// The forms QuotaClient actually returns (internal/aws/quota.go).
		{"wrapped NoSuchResource", fmt.Errorf("%w: service=fargate quota=L-3032A538", internalaws.ErrQuotaNotFound), quotaUnknown},
		{"wrapped nil value", fmt.Errorf("%w: service=fargate quota=L-3032A538 (nil value)", internalaws.ErrQuotaNotFound), quotaUnknown},
		{"wrapped twice", fmt.Errorf("status: %w", fmt.Errorf("%w: service=fargate quota=L-7F6USBRE", internalaws.ErrQuotaNotFound)), quotaUnknown},
		{"other error", errors.New("getting quota fargate/L-3032A538: AccessDeniedException"), quotaFailed},
		{"same text, not the sentinel", errors.New(internalaws.ErrQuotaNotFound.Error()), quotaFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyQuotaErr(tt.err); got != tt.want {
				t.Errorf("classifyQuotaErr(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}
