package main

import (
	"testing"

	internalaws "github.com/scttfrdmn/burst-core/internal/aws"
)

func TestLogGroupSetupState(t *testing.T) {
	tests := []struct {
		in   internalaws.LogGroupSetup
		want string
	}{
		{internalaws.LogGroupSetup{Created: true, RetentionSet: true, RetentionDays: 30}, "created, retention 30 days"},
		{internalaws.LogGroupSetup{RetentionSet: true, RetentionDays: 30}, "exists, retention set to 30 days"},
		{internalaws.LogGroupSetup{RetentionDays: 90}, "exists, retention 90 days"},
	}
	for _, tt := range tests {
		if got := logGroupSetupState(tt.in); got != tt.want {
			t.Errorf("logGroupSetupState(%+v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestLogRetention(t *testing.T) {
	if got, want := logRetention(14), "retention 14 days"; got != want {
		t.Errorf("logRetention(14) = %q, want %q", got, want)
	}
	if got, want := logRetention(0), "no retention, logs never expire; run burst-core setup to set 30 days"; got != want {
		t.Errorf("logRetention(0) = %q, want %q", got, want)
	}
}
