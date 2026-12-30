package graph

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/stretchr/testify/require"
)

// Observe the exact bytes at each transition. Use a single fixed limit for
// each attempt, so larger later states cannot mask an earlier failure.
type measuringStore struct {
	checkpoint.Checkpointer
	limit int
	sizes []int
	last  *checkpoint.Checkpoint
}

func (s *measuringStore) CheckSize(_ context.Context, cp *checkpoint.Checkpoint) error {
	b, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	s.sizes = append(s.sizes, len(b))
	s.last = cp
	if len(b) > s.limit {
		return checkpoint.ErrTooLarge
	}
	return nil
}

func TestReviewReservation(t *testing.T) {
	ctx := t.Context()
	user := strings.Repeat("&", 128)
	now := reservationTime()
	rec := checkpoint.ApprovalRecord{PauseID: "first", User: user, Decision: "approved", NodeName: "tool", Timestamp: now}
	pending := &checkpoint.Checkpoint{
		RunID: "job", PauseID: "second", Committed: true, Timestamp: now,
		PausedNodes: []string{"tool"}, NextNodes: []string{"tool"},
		ApprovalMetadata: &checkpoint.ApprovalMetadata{ApprovalHistory: []checkpoint.ApprovalRecord{rec}},
	}
	rec.PauseID = pending.PauseID
	claim := consumeReview(pending, checkpoint.StopReconcile, 4, rec)
	for _, candidate := range []*checkpoint.Checkpoint{pending, claim} {
		seen := &measuringStore{limit: 1 << 20}
		require.NoError(t, reserveReview(ctx, seen, candidate))
		if candidate == pending {
			require.Len(t, seen.sizes, 2)
			require.Equal(t, checkpoint.StopDenied, seen.last.Stop.Kind)
		} else {
			require.Len(t, seen.sizes, 3)
			require.Equal(t, checkpoint.StopClosed, seen.last.Stop.Kind)
			require.Equal(t, strings.Repeat("a", 128), seen.last.Stop.Closure.CaseID)
		}
		for i, n := range seen.sizes {
			if i > 0 {
				require.Greater(t, n, seen.sizes[i-1])
			}
			short := &measuringStore{limit: n - 1}
			require.ErrorIs(t, reserveReview(ctx, short, candidate), checkpoint.ErrTooLarge)
			require.Len(t, short.sizes, i+1)
			exact := &measuringStore{limit: n}
			err := reserveReview(ctx, exact, candidate)
			if i+1 == len(seen.sizes) {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, checkpoint.ErrTooLarge)
				require.Len(t, exact.sizes, i+2)
			}
		}
		final := seen.last
		if candidate == claim {
			final.Stop.Statuses = []checkpoint.Outcome{checkpoint.Returned, checkpoint.Failed, checkpoint.Skipped, checkpoint.Unknown}
			final.Stop.Closure.User = user
		}
		require.NoError(t, final.ValidateIdentity())
		actual, err := json.Marshal(final)
		require.NoError(t, err)
		require.LessOrEqual(t, len(actual), seen.sizes[len(seen.sizes)-1])
	}
	require.Nil(t, pending.Stop)
	require.Len(t, claim.ApprovalMetadata.ApprovalHistory, 2)
	require.Empty(t, claim.Stop.Statuses)
}
