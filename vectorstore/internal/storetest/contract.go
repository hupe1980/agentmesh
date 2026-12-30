// Package storetest runs the shared VectorStore contract with fixed vectors.
package storetest

import (
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/stretchr/testify/require"
)

// Run checks store ownership, scoped retrieval and replacement. If reopen is
// supplied it must open the same directory after the suite closes the store.
func Run(t *testing.T, store vectorstore.VectorStore, reopen func() vectorstore.VectorStore) {
	t.Helper()
	ctx := t.Context()
	defer func() { require.NoError(t, store.Close()) }()
	restart := func() {
		t.Helper()
		if reopen != nil {
			require.NoError(t, store.Close())
			store = reopen()
		}
	}
	add := func(ns string, upsert bool, docs ...vectorstore.Document) {
		t.Helper()
		require.NoError(t, store.Add(ctx, docs, func(o *vectorstore.AddOptions) {
			o.Namespace, o.Upsert = ns, upsert
		}))
	}
	query := []float32{1, 0}
	find := func(ns string) []vectorstore.Document {
		t.Helper()
		hits, err := store.Search(ctx, query, vectorstore.SearchOptions{K: 1, Namespace: ns})
		require.NoError(t, err)
		return hits
	}
	const id = "part/42:⚙"
	const ns = "group/β"
	stamp := time.Date(2024, 6, 8, 12, 4, 56, 789, time.FixedZone("local", 3600))
	d := vectorstore.Document{
		ID: id, Content: "mine", Timestamp: stamp, Embedding: []float32{3, 4},
		Metadata: vectorstore.Metadata{"n": int64(1<<53 + 1), "ratio": 2.5, "safe": true, "label": "🧭"},
	}
	other := vectorstore.Document{ID: id, Content: "other", Embedding: query}
	add("", true, other)
	add(ns, true, d)
	d.Metadata["label"] = "modified"
	d.Embedding[0] = 0
	restart()
	for range 2 {
		hits := find(ns)
		require.Len(t, hits, 1)
		h := hits[0]
		require.Equal(t, id, h.ID)
		require.Equal(t, "mine", h.Content)
		require.True(t, stamp.Equal(h.Timestamp))
		require.InDelta(t, 0.6, h.Score, 1e-5)
		require.Empty(t, h.Embedding)
		require.Equal(t, vectorstore.Metadata{"n": int64(1<<53 + 1), "ratio": 2.5, "safe": true, "label": "🧭"}, h.Metadata)
		h.Metadata["label"] = "another modification"
	}
	add(ns, false, other)
	require.Equal(t, "mine", find(ns)[0].Content)
	latest := other
	latest.Content = "latest"
	add(ns, true, other, latest)
	restart()
	require.Equal(t, "latest", find(ns)[0].Content)
	require.Equal(t, "other", find("")[0].Content)
	require.NoError(t, store.Delete(ctx, []string{id, "missing", id}, ns))
	require.NoError(t, store.Delete(ctx, nil, ns))
	restart()
	require.Empty(t, find(ns))
	require.Equal(t, "other", find("")[0].Content)
	add(ns, false, latest, other)
	require.Equal(t, "latest", find(ns)[0].Content)
	require.NoError(t, store.Add(ctx, []vectorstore.Document{{Embedding: query}}))
	hits, err := store.Search(ctx, query, vectorstore.SearchOptions{})
	require.NoError(t, err)
	require.Len(t, hits, 2)
	for _, h := range hits {
		require.NotEmpty(t, h.ID)
		require.False(t, h.Timestamp.IsZero())
	}
}
