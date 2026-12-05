package main

import (
	"fmt"

	internalaws "github.com/scttfrdmn/burst-core/internal/aws"
)

// logGroupSetupState describes what setup did to the worker log group, e.g.
// "created, retention 30 days".
func logGroupSetupState(r internalaws.LogGroupSetup) string {
	switch {
	case r.Created:
		return fmt.Sprintf("created, retention %d days", r.RetentionDays)
	case r.RetentionSet:
		return fmt.Sprintf("exists, retention set to %d days", r.RetentionDays)
	default:
		return fmt.Sprintf("exists, retention %d days", r.RetentionDays)
	}
}

// logRetention describes a log group's retention for status.
func logRetention(days int32) string {
	if days == 0 {
		return fmt.Sprintf("no retention, logs never expire; run burst-core setup to set %d days",
			internalaws.WorkerLogRetentionDays)
	}
	return fmt.Sprintf("retention %d days", days)
}
