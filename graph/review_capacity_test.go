package graph_test

import (
	"context"
	"strings"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/stretchr/testify/require"
)

type denialStore struct {
	*faultStore
	reject  bool
	checked int
}

func (s *denialStore) CheckSize(_ context.Context, cp *checkpoint.Checkpoint) error {
	if cp.Stop != nil && cp.Stop.Kind == checkpoint.StopDenied {
		s.checked++
		if s.reject {
			return checkpoint.ErrTooLarge
		}
	}
	return nil
}

func TestReviewCapacity(t *testing.T) {
	store := &denialStore{faultStore: &faultStore{Checkpointer: checkpoint.NewInMemoryCheckpointer()}, reject: true}
	g, err := graph.New().Node("write", func(context.Context, graph.Scope) (*graph.Command, error) { panic("unexpected dispatch") }, graph.END).Start("write").WithWorkflow("test", 1).WithCheckpointer(store, "job").InterruptBefore("write").Build()
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(t.Context(), nil))
	require.ErrorIs(t, err, checkpoint.ErrTooLarge)
	require.NotErrorIs(t, err, graph.ErrReviewSave)
	require.Zero(t, store.saves)
	store.reject = false
	_, err = graph.Collect(g.Run(t.Context(), nil))
	var pause *graph.InterruptError
	require.ErrorAs(t, err, &pause)
	require.Equal(t, 2, store.checked)
	require.NoError(t, g.Reject(t.Context(), "job", pause.PauseID, strings.Repeat("<", 128)))
	require.Equal(t, 2, store.saves)
}
