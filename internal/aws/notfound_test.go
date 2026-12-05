package aws

import (
	"errors"
	"fmt"
	"testing"

	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

func TestIsNoSuchKey(t *testing.T) {
	tests := []struct {
		err  error
		want bool
	}{
		{&s3types.NoSuchKey{}, true},
		{fmt.Errorf("get: %w", &s3types.NoSuchKey{}), true},
		{&s3types.NotFound{}, true},
		{&s3types.NoSuchBucket{}, false},
		{errors.New("AccessDenied"), false},
		{nil, false},
	}
	for _, tt := range tests {
		if got := IsNoSuchKey(tt.err); got != tt.want {
			t.Errorf("IsNoSuchKey(%v) = %v, want %v", tt.err, got, tt.want)
		}
	}
}
