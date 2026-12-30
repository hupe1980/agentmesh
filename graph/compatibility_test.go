package graph_test

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/stretchr/testify/require"
)

func TestCompatibleResume(t *testing.T) {
	store := checkpoint.NewInMemoryCheckpointer()
	calls := 0
	builder := func() *graph.Builder {
		return graph.New().Node("ship", func(context.Context, graph.Scope) (*graph.Command, error) {
			calls++
			return graph.To(graph.END)
		}, graph.END).Start("ship").InterruptBefore("ship").WithCheckpointer(store, "job")
	}
	_, err := builder().Build()
	require.ErrorIs(t, err, graph.ErrIncompatibleCheckpoint)
	v1, err := builder().WithWorkflow("orders", 1).Build()
	require.NoError(t, err)
	_, err = graph.Collect(v1.Run(t.Context(), nil))
	var pause *graph.InterruptError
	require.ErrorAs(t, err, &pause)
	allow := graph.WithApproval(pause.PauseID, "ship", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})
	for _, b := range []*graph.Builder{builder().WithWorkflow("orders", 2), builder().WithWorkflow("returns", 1)} {
		g, err := b.Build()
		require.NoError(t, err)
		_, err = graph.Collect(g.Resume(t.Context(), "job", allow))
		require.ErrorIs(t, err, graph.ErrIncompatibleCheckpoint)
		var mismatch *graph.WorkflowMismatchError
		require.ErrorAs(t, err, &mismatch)
		require.Equal(t, checkpoint.Workflow{Name: "orders", Revision: 1}, mismatch.Saved)
		require.NotEqual(t, mismatch.Saved, mismatch.Expected)
		require.Zero(t, calls)
	}
	_, err = graph.Collect(v1.Resume(t.Context(), "job", allow))
	require.NoError(t, err)
	require.Equal(t, 1, calls)
}

func TestRejectInvalidPosition(t *testing.T) {
	calls := 0
	g, err := graph.New().WithWorkflow("orders", 1).Node("ship", func(context.Context, graph.Scope) (*graph.Command, error) {
		calls++
		return graph.To(graph.END)
	}, graph.END).Start("ship").Build()
	require.NoError(t, err)
	ctx := t.Context()
	for _, cp := range []*checkpoint.Checkpoint{
		{Committed: true}, {Committed: false}, {Committed: true, Finished: true, NextNodes: []string{"ship"}},
		{Committed: true, NextNodes: []string{"ship"}, PendingWrites: []checkpoint.PendingWrite{{NodeName: "ship"}}},
		{CompletedNodes: []string{"ship"}, PendingWrites: []checkpoint.PendingWrite{{NodeName: "someone"}}},
		{Committed: true, NextNodes: []string{"ship", "ship"}},
	} {
		cp.RunID = "job"
		cp.Turn = checkpoint.Turn{Limit: 10}
		cp.Workflow = checkpoint.Workflow{Name: "orders", Revision: 1}
		_, err = graph.Collect(g.Resume(ctx, "job", graph.WithCheckpoint(cp)))
		require.Error(t, err)
		require.Zero(t, calls)
	}
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithCheckpoint(&checkpoint.Checkpoint{RunID: "job", Committed: true, NextNodes: []string{"ship"}})))
	require.ErrorIs(t, err, graph.ErrIncompatibleCheckpoint)
	require.Zero(t, calls)
}

func TestAnswerCannotApproveEffect(t *testing.T) {
	store := checkpoint.NewInMemoryCheckpointer()
	quantity := graph.NewKey[int]("quantity")
	var calls atomic.Int32
	work := func(_ context.Context, s graph.Scope) (*graph.Command, error) {
		calls.Add(1)
		return graph.To(graph.END)
	}
	g, err := graph.New(quantity).WithWorkflow("orders", 1).WithCheckpointer(store, "order").
		Node("ship", work, graph.END).Node("ask", work, graph.END).Start("ship", "ask").
		InterruptBefore("ship").InterruptBefore("ask", graph.WithInputKey(quantity)).Build()
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(t.Context(), nil, graph.WithInitialValue(quantity, 1)))
	var pause *graph.InterruptError
	require.ErrorAs(t, err, &pause)
	first := pause.PauseID
	for _, answer := range []graph.ResumeOption{graph.WithResumeValue(first, "ship", "quantity", 99), graph.WithResumeValue(first, "ask", "messages", nil)} {
		_, err = graph.Collect(g.Resume(t.Context(), "order", answer))
		require.ErrorIs(t, err, graph.ErrInvalidAnswer)
	}
	approve := func(id string) graph.ResumeOption {
		return graph.WithApproval(id, "ship", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})
	}
	_, err = graph.Collect(g.Resume(t.Context(), "order", graph.WithResumeValue(first, "ask", "quantity", 2), approve(first)))
	require.ErrorAs(t, err, &pause)
	require.NotEqual(t, first, pause.PauseID)
	require.Equal(t, []string{"ship"}, pause.Pending)
	_, err = graph.Collect(g.Resume(t.Context(), "order", approve(first)))
	require.ErrorIs(t, err, graph.ErrStaleApproval)
	require.Zero(t, calls.Load())
	_, err = graph.Collect(g.Resume(t.Context(), "order", approve(pause.PauseID)))
	require.NoError(t, err)
	require.Equal(t, int32(2), calls.Load())
}

func TestContinueObservedStep(t *testing.T) {
	ctx := t.Context()
	store := checkpoint.NewInMemoryCheckpointer()
	name := graph.NewKey[string]("name")
	calls := 0
	g, err := graph.New(name).WithWorkflow("turns", 1).WithCheckpointer(store, "chat").Node("say", func(context.Context, graph.Scope) (*graph.Command, error) {
		calls++
		return graph.To(graph.END)
	}, graph.END).Start("say").Build()
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(ctx, nil))
	require.NoError(t, err)
	cp, err := store.Load(ctx, "chat")
	require.NoError(t, err)
	updates := map[string]any{name.Name(): "Paris"}
	_, err = graph.Collect(g.Continue(ctx, "chat", cp.Superstep, nil))
	require.ErrorIs(t, err, graph.ErrInvalidContinuation)
	_, err = graph.Collect(g.Continue(ctx, "chat", cp.Superstep, updates))
	require.NoError(t, err)
	_, err = graph.Collect(g.Continue(ctx, "chat", cp.Superstep, updates))
	require.ErrorIs(t, err, graph.ErrInvalidContinuation)
	for range 2 {
		_, err = graph.Collect(g.Resume(ctx, "chat"))
		require.NoError(t, err)
	}
	require.Equal(t, 2, calls)
}

func TestInvalidInputDeclaration(t *testing.T) {
	city := graph.NewKey[string]("city")
	node := func(context.Context, graph.Scope) (*graph.Command, error) { return graph.To(graph.END) }
	build := func() *graph.Builder { return graph.New(city).Node("ask", node, graph.END).Start("ask") }
	for _, b := range []*graph.Builder{
		build().InterruptBefore("ask", graph.WithInputKey(nil)),
		build().InterruptBefore("ask", graph.WithInputKey(graph.NewKey[int]("unknown"))),
		build().InterruptAfter("ask", graph.WithInputKey(city)),
		build().InterruptBefore("ask", graph.WithInputKey(graph.NewKey[string](graph.MessagesKeyName))),
	} {
		require.NotEmpty(t, b.Validate())
		_, err := b.Build()
		require.ErrorIs(t, err, graph.ErrInvalidAnswer)
	}
	for _, b := range []*graph.Builder{build().InterruptBefore("ask").InterruptBefore("ask"), build().InterruptAfter("ask").InterruptAfter("ask")} {
		_, err := b.Build()
		require.ErrorContains(t, err, "duplicate interrupt")
	}
}
