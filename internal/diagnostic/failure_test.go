package diagnostic

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFailure(t *testing.T) {
	cause := errors.New("private")
	require.NoError(t, SafeError(nil))
	require.Empty(t, Class(nil))
	for want, err := range map[string]error{
		"outcome_unknown":   errors.Join(ErrSkipped, ErrOutcomeUnknown, context.Canceled),
		"skipped":           errors.Join(context.DeadlineExceeded, ErrSkipped),
		"deadline_exceeded": context.DeadlineExceeded,
		"canceled":          context.Canceled,
		"failed":            cause,
	} {
		got := SafeError(errors.Join(cause, err))
		require.EqualError(t, got, want)
		require.NotErrorIs(t, got, cause)
	}
}
