package graph_test

import (
	"context"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/pregel"
	"github.com/stretchr/testify/require"
)

func acceptTurn(p *graph.InterruptError) graph.ResumeOption {
	return graph.WithApproval(p.PauseID, p.NodeName, &graph.ApprovalResponse{Decision: graph.ApprovalApproved})
}

func TestTurnLimit(t *testing.T) {
	ctx := t.Context()
	s := checkpoint.NewInMemoryCheckpointer()
	calls := 0
	step := func(context.Context, graph.Scope) (*graph.Command, error) {
		calls++
		if calls == 1 {
			return graph.To("second")
		}
		return graph.To("third")
	}
	g, err := graph.New().Node("first", step, "second").Node("second", step, "third").Node("third", step, "third").
		Start("first").InterruptBefore("second").WithWorkflow("turn", 1).WithCheckpointer(s, "job").Build()
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(ctx, nil, graph.WithMaxIterations(2)))
	var pause *graph.InterruptError
	require.ErrorAs(t, err, &pause)
	_, err = graph.Collect(g.Resume(ctx, "job", acceptTurn(pause), graph.WithMaxIterations(5)))
	require.ErrorIs(t, err, pregel.ErrMaxIterationsExceeded)
	require.Equal(t, 2, calls)
	_, err = graph.Collect(g.Resume(ctx, "job"))
	require.ErrorIs(t, err, pregel.ErrMaxIterationsExceeded)
	require.Equal(t, 2, calls)
}

func TestExhaustedSparseCheckpoint(t *testing.T) {
	s := checkpoint.NewInMemoryCheckpointer()
	calls := 0
	g, err := graph.New().Node("loop", func(context.Context, graph.Scope) (*graph.Command, error) { calls++; return graph.To("loop") }, "loop").
		Start("loop").WithWorkflow("sparse", 1).WithCheckpointer(s, "job").Build()
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(t.Context(), nil, graph.WithMaxIterations(2), graph.WithCheckpointInterval(10)))
	require.ErrorIs(t, err, pregel.ErrMaxIterationsExceeded)
	cp, err := s.Load(t.Context(), "job")
	require.NoError(t, err)
	require.NotNil(t, cp)
	require.Equal(t, int64(2), cp.Superstep)
	_, err = graph.Collect(g.Resume(t.Context(), "job"))
	require.ErrorIs(t, err, pregel.ErrMaxIterationsExceeded)
	require.Equal(t, 2, calls)
}

func TestTurnBoundaries(t *testing.T) {
	s := checkpoint.NewInMemoryCheckpointer()
	input := graph.NewKey[string]("input")
	calls := 0
	g, err := graph.New(input).Node("done", func(context.Context, graph.Scope) (*graph.Command, error) { calls++; return graph.To(graph.END) }, graph.END).
		Start("done").InterruptBefore("done").InterruptAfter("done").WithWorkflow("single", 1).WithCheckpointer(s, "job").Build()
	require.NoError(t, err)
	ctx := t.Context()
	_, err = graph.Collect(g.Run(ctx, nil, graph.WithMaxIterations(1)))
	for turn := range 2 {
		var before, after *graph.InterruptError
		require.ErrorAs(t, err, &before)
		require.True(t, before.Before)
		_, err = graph.Collect(g.Resume(ctx, "job", acceptTurn(before)))
		require.ErrorAs(t, err, &after)
		require.False(t, after.Before)
		_, err = graph.Collect(g.Resume(ctx, "job", acceptTurn(after)))
		require.NoError(t, err)
		_, err = graph.Collect(g.Resume(ctx, "job"))
		require.NoError(t, err)
		require.Equal(t, turn+1, calls)
		if turn == 0 {
			_, err = graph.Collect(g.Continue(ctx, "job", 1, map[string]any{"input": "new"}, graph.WithMaxIterations(1)))
		}
	}
}

func TestCommittedOnly(t *testing.T) {
	g, err := graph.New().Node("answer", func(_ context.Context, s graph.Scope) (*graph.Command, error) {
		s.Stream(message.NewAIMessageFromText("draft"))
		return graph.Reply(message.NewAIMessageFromText("done")).End()
	}, graph.END).Start("answer").Build()
	require.NoError(t, err)
	out, err := graph.Collect(g.Run(t.Context(), nil, graph.WithCommittedOnly()))
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Equal(t, "done", out[0].String())
	all, err := graph.Collect(g.Run(t.Context(), nil))
	require.NoError(t, err)
	require.Len(t, all, 2)
}

func TestInvalidTurn(t *testing.T) {
	calls := 0
	g, err := graph.New().Node("run", func(context.Context, graph.Scope) (*graph.Command, error) { calls++; return graph.To(graph.END) }, graph.END).
		Start("run").WithWorkflow("steps", 1).Build()
	require.NoError(t, err)
	for _, turn := range []checkpoint.Turn{{}, {Limit: -1}, {StartStep: -1, Limit: 5}, {StartStep: 4, Limit: 1}, {StartStep: 1, Limit: 1}} {
		cp := &checkpoint.Checkpoint{Workflow: checkpoint.Workflow{Name: "steps", Revision: 1}, RunID: "job", Superstep: 3, NextNodes: []string{"run"}, Committed: true, Turn: turn}
		_, err = graph.Collect(g.Resume(t.Context(), "job", graph.WithCheckpoint(cp)))
		require.ErrorIs(t, err, graph.ErrInvalidTurn)
	}
	require.Zero(t, calls)
}

func TestPreparedAtLimit(t *testing.T) {
	calls := 0
	store := checkpoint.NewInMemoryCheckpointer()
	g, err := graph.New().Node("run", func(context.Context, graph.Scope) (*graph.Command, error) { calls++; return graph.To("run") }, "run").
		Start("run").InterruptAfter("run").WithWorkflow("steps", 1).WithCheckpointer(store, "job").Build()
	require.NoError(t, err)
	cp := &checkpoint.Checkpoint{Workflow: checkpoint.Workflow{Name: "steps", Revision: 1}, RunID: "job", Superstep: 3, CompletedNodes: []string{"run"}, NextNodes: []string{"run"}, Turn: checkpoint.Turn{StartStep: 2, Limit: 1}}
	require.NoError(t, store.Save(t.Context(), cp))
	_, err = graph.Collect(g.Resume(t.Context(), "job"))
	var pause *graph.InterruptError
	require.ErrorAs(t, err, &pause)
	require.False(t, pause.Before)
	_, err = graph.Collect(g.Resume(t.Context(), "job", acceptTurn(pause)))
	require.ErrorIs(t, err, pregel.ErrMaxIterationsExceeded)
	_, err = graph.Collect(g.Resume(t.Context(), "job"))
	require.ErrorIs(t, err, pregel.ErrMaxIterationsExceeded)
	require.Zero(t, calls)
}
