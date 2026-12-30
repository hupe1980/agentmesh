package integration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/event"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
	"github.com/stretchr/testify/require"
)

type closureStore struct {
	checkpoint.Checkpointer
	dropWrite, dropAck bool
}

func (s *closureStore) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if s.dropWrite {
		return context.DeadlineExceeded
	}
	if err := s.Checkpointer.Save(ctx, cp); err != nil {
		return err
	}
	if s.dropAck {
		return context.DeadlineExceeded
	}
	return nil
}

func TestReviewClosure(t *testing.T) {
	for _, mode := range []string{"confirmed", "dropped", "lost-ack"} {
		t.Run(mode, func(t *testing.T) { checkReviewClosure(t, mode) })
	}
}

func checkReviewClosure(t *testing.T, mode string) {
	t.Helper()
	const run, user, ref = "order-7", "private-operator", "private-case"
	base := checkpoint.NewInMemoryCheckpointer(checkpoint.WithSigning(make([]byte, 32)))
	wrapped, err := checkpoint.NewMultiKeyCheckpointer(base, make([]byte, 32))
	require.NoError(t, err)
	store := &closureStore{Checkpointer: wrapped}
	bus := event.NewBus()
	ctx := event.WithBus(t.Context(), bus)
	var events []event.Event
	bus.Subscribe(event.HandlerFunc(func(_ context.Context, e event.Event) error {
		events = append(events, e)
		return nil
	}), event.EventReconciliationRequired, event.EventReviewClosed)
	rec := testutil.NewConversationRecorder()
	mdl := testutil.NewModelBuilder().WithRecorder(rec).WithToolCalls(message.ToolCall{ID: "first", Name: "send", Arguments: `{"key":"7"}`}).WithResponse("unexpected").Build()
	send := testutil.NewToolBuilder("send").WithError(tool.ErrOutcomeUnknown).Build()
	g, err := agent.NewReAct(mdl, agent.WithTools(send), agent.WithToolReview(agent.ToolReview{
		Store: store, Workflow: checkpoint.Workflow{Name: "packing", Revision: 1},
		Authorize: func(context.Context, tool.Call) (string, error) { return "tenant-a/send-v1", nil },
	}))
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("send")}, graph.WithRunID(run)))
	var pause *graph.InterruptError
	require.ErrorAs(t, err, &pause)
	id := pause.PauseID
	require.ErrorIs(t, g.CloseReview(ctx, run, id, user, ref), graph.ErrStaleApproval)
	decision := graph.WithApproval(id, "tool", &graph.ApprovalResponse{Decision: graph.ApprovalApproved, User: "approver"})
	_, err = graph.Collect(g.Resume(ctx, run, decision))
	require.ErrorIs(t, err, tool.ErrOutcomeUnknown)
	require.ErrorIs(t, err, graph.ErrReconciliationRequired)
	queue, err := store.ListPendingApprovals(ctx)
	require.NoError(t, err)
	require.Empty(t, queue)
	head := func() *checkpoint.Checkpoint {
		cp, loadErr := store.Load(ctx, run)
		require.NoError(t, loadErr)
		require.NotNil(t, cp.Stop)
		return cp
	}
	before := head()
	outcomes, err := agent.UnresolvedToolCalls(before)
	require.NoError(t, err)
	require.Len(t, outcomes, 1)
	require.Equal(t, checkpoint.Unknown, outcomes[0].Status)
	_, err = agent.PendingToolCalls(before)
	require.Error(t, err)
	_, err = graph.Collect(g.Resume(ctx, run))
	require.ErrorIs(t, err, graph.ErrReconciliationRequired)
	_, err = graph.Collect(g.Continue(ctx, run, before.Superstep, nil))
	require.ErrorIs(t, err, graph.ErrInvalidContinuation)
	require.ErrorIs(t, g.Reject(ctx, run, id, user), graph.ErrStaleApproval)
	require.ErrorIs(t, g.CloseReview(ctx, run, "old", user, ref), graph.ErrStaleApproval)
	require.Error(t, g.CloseReview(ctx, run, id, "", ref))
	for _, bad := range []string{"", "case\n7", "id/path", strings.Repeat("x", 129)} {
		require.Error(t, g.CloseReview(ctx, run, id, user, bad))
	}
	store.dropWrite, store.dropAck = mode == "dropped", mode == "lost-ack"
	err = g.CloseReview(ctx, run, id, user, ref)
	if mode == "confirmed" {
		require.NoError(t, err)
	} else {
		require.ErrorIs(t, err, graph.ErrReviewSave)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Len(t, events, 1)
		store.dropWrite, store.dropAck = false, false
		if head().Stop.Kind == checkpoint.StopReconcile {
			require.Equal(t, "dropped", mode)
			require.NoError(t, g.CloseReview(ctx, run, id, user, ref))
		}
	}
	closed := head()
	require.Equal(t, checkpoint.StopClosed, closed.Stop.Kind)
	require.Equal(t, before.ApprovalMetadata, closed.ApprovalMetadata)
	require.Len(t, closed.ApprovalMetadata.ApprovalHistory, 1)
	require.Equal(t, before.Stop.Statuses, closed.Stop.Statuses)
	require.Equal(t, user, closed.Stop.Closure.User)
	require.Equal(t, ref, closed.Stop.Closure.CaseID)
	require.False(t, closed.Stop.Closure.Timestamp.IsZero())
	_, err = agent.UnresolvedToolCalls(closed)
	require.Error(t, err)
	require.ErrorIs(t, g.CloseReview(ctx, run, id, user, "other"), graph.ErrStaleApproval)
	_, err = graph.Collect(g.Resume(ctx, run, decision))
	require.ErrorIs(t, err, graph.ErrStaleApproval)
	_, err = graph.Collect(g.Resume(ctx, run))
	require.ErrorIs(t, err, graph.ErrReviewClosed)
	require.Equal(t, 1, send.CallCount())
	require.Equal(t, 1, rec.RequestCount())
	require.Equal(t, event.EventReconciliationRequired, events[0].Type)
	if mode != "lost-ack" {
		require.Len(t, events, 2)
		require.Equal(t, event.EventReviewClosed, events[1].Type)
	}
	for _, e := range events {
		require.Equal(t, map[string]any{"phase": "before", "count": 1}, e.Data)
	}
}
