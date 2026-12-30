package graph_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/stretchr/testify/require"
)

type breakCommit struct {
	checkpoint.Checkpointer
	failed bool
}

func (s *breakCommit) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if cp.Committed && !s.failed {
		s.failed = true
		return errors.New("stop after prepare")
	}
	return s.Checkpointer.Save(ctx, cp)
}

func TestMapRecovery(t *testing.T) {
	store := &breakCommit{Checkpointer: checkpoint.NewInMemoryCheckpointer()}
	var calls atomic.Int32
	var got []int
	fn, err := graph.NewMapNode(itemsKey, mappedKey, "join", graph.MapLimits{MaxItems: 3, Concurrency: 2}, func(_ context.Context, x int) (int, error) { calls.Add(1); return x * 6, nil })
	require.NoError(t, err)
	g, err := graph.New(itemsKey, mappedKey).Node("expand", fn, "join").Node("join", func(_ context.Context, s graph.Scope) (*graph.Command, error) {
		got = graph.Get(s, mappedKey)
		return graph.To(graph.END)
	}, graph.END).Start("expand").WithWorkflow("map", 1).WithCheckpointer(store, "job").Build()
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(t.Context(), nil, graph.WithInitialValue(itemsKey, []int{1, 2, 3})))
	require.Error(t, err)
	require.Nil(t, got)
	_, err = graph.Collect(g.Resume(t.Context(), "job"))
	require.NoError(t, err)
	require.Equal(t, []int{6, 12, 18}, got)
	require.EqualValues(t, 3, calls.Load())
}
