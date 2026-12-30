package main

import (
	"strconv"
	"testing"

	"github.com/hupe1980/agentmesh/vectorstore"
	local "github.com/hupe1980/agentmesh/vectorstore/vecgo"
	"github.com/hupe1980/vecgo"
	"github.com/stretchr/testify/require"
)

func TestHybridEligibility(t *testing.T) {
	ids := map[vecgo.ID]int{1: 0, 2: 1, 3: 100}
	for _, r := range [][]vecgo.Candidate{{{ID: 99}}, {{ID: 2}}, {{ID: 1}, {ID: 1}}} {
		_, err := checked(r, ids, 1)
		require.Error(t, err)
	}
	out, err := checked([]vecgo.Candidate{{ID: 3}, {ID: 1}}, ids, 1)
	require.NoError(t, err)
	require.Equal(t, []int{100, 0}, out)
}

// BenchmarkAdapter measures a complete, hydrated local search separately from
// the ID-only ranking experiments. The result includes adapter validation.
func BenchmarkAdapter(b *testing.B) {
	ctx := b.Context()
	s, err := local.Open(ctx, b.TempDir(), dim)
	require.NoError(b, err)
	defer s.Close()
	docs := make([]vectorstore.Document, 10000)
	for i := range docs {
		docs[i] = vectorstore.Document{ID: strconv.Itoa(i), Embedding: vector(i), Content: body(i)}
	}
	require.NoError(b, s.Add(ctx, docs))
	q := vector(0)
	b.ReportAllocs()
	for b.Loop() {
		hits, err := s.Search(ctx, q, vectorstore.SearchOptions{K: 10})
		if err != nil || len(hits) != 10 || hits[0].ID != "0" {
			b.Fatalf("search failed: %v", err)
		}
	}
}
