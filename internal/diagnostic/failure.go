// Package diagnostic limits automatic failure records to operational categories.
package diagnostic

import (
	"context"
	"errors"
)

// These sentinels are exposed by tool. Keeping their identities here lets
// lower layers classify wrapped failures without importing tool.
var (
	ErrOutcomeUnknown = errors.New("tool: outcome unknown")
	ErrSkipped        = errors.New("tool: call skipped")
)

// Class never calls Error or includes caller-controlled text.
func Class(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrOutcomeUnknown):
		return "outcome_unknown"
	case errors.Is(err, ErrSkipped):
		return "skipped"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "failed"
	}
}

// SafeError gives a span a failure status without exporting the original chain.
func SafeError(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(Class(err))
}
