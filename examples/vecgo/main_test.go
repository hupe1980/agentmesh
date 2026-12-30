package main

import (
	"testing"

	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/hupe1980/agentmesh/vectorstore/vecgo"
	"github.com/stretchr/testify/require"
)

func TestPassage(t *testing.T) {
	dir := t.TempDir()
	hit, err := passage(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, "guide-7", hit.ID)
	require.Equal(t, "Commit before reporting success.", hit.Content)
	require.InDelta(t, .6, hit.Score, 1e-5)
	s, err := vecgo.Open(t.Context(), dir, 2)
	require.NoError(t, err)
	defer s.Close()
	results, err := s.Search(t.Context(), []float32{1, 0}, vectorstore.SearchOptions{Namespace: "other"})
	require.NoError(t, err)
	require.Empty(t, results)
}
