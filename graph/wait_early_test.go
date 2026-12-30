package graph_test

import (
	"context"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/stretchr/testify/require"
)

func TestWaitEarly(t *testing.T) {
	ctx := t.Context()
	store := &faultStore{Checkpointer: checkpoint.NewInMemoryCheckpointer()}
	now := followAt.Add(-time.Nanosecond)
	calls := 0
	g, err := graph.New().WithClock(func() time.Time { return now }).WithWorkflow("wait", 1).WithCheckpointer(store, "job").Node("plan", func(context.Context, graph.Scope) (*graph.Command, error) {
		calls++
		return graph.Cmd().WaitUntil(followAt).To("work")
	}, "work").Node("work", func(context.Context, graph.Scope) (*graph.Command, error) { calls++; return graph.To(graph.END) }, graph.END).Start("plan").Build()
	require.NoError(t, err)
	var wait *graph.WaitError
	_, err = graph.Collect(g.Run(ctx, nil))
	require.ErrorAs(t, err, &wait)
	head, err := g.Inspect(ctx, "job")
	require.NoError(t, err)
	require.Equal(t, graph.PhaseWaiting, head.Phase)
	require.Equal(t, followAt.UTC(), head.WaitUntil)
	cp, err := store.Load(ctx, "job")
	require.NoError(t, err)
	detached, err := graph.New().WithWorkflow("wait", 1).Node("work", func(context.Context, graph.Scope) (*graph.Command, error) {
		calls++
		return graph.To(graph.END)
	}, graph.END).Start("work").Build()
	require.NoError(t, err)
	_, err = graph.Collect(detached.Resume(ctx, "job", graph.WithCheckpoint(cp)))
	require.Error(t, err)
	require.Equal(t, 1, calls)
	writes := store.saves
	for range 100 {
		now = now.Add(-time.Second)
		_, err = graph.Collect(g.Resume(ctx, "job"))
		require.ErrorAs(t, err, &wait)
		require.Equal(t, head.WaitUntil, wait.Until)
	}
	_, err = graph.Collect(g.Continue(ctx, "job", head.Superstep, nil))
	require.ErrorIs(t, err, graph.ErrInvalidContinuation)
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithApproval("old", "work", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})))
	require.ErrorIs(t, err, graph.ErrStaleApproval)
	again, err := g.Inspect(ctx, "job")
	require.NoError(t, err)
	require.Equal(t, head, again)
	pending, err := store.ListPendingApprovals(ctx)
	require.NoError(t, err)
	require.Empty(t, pending)
	require.Equal(t, writes, store.saves)
	require.Equal(t, 1, calls)
}
