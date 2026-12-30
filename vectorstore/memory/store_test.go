package memory

import (
	"context"
	"math"
	"strconv"
	"testing"

	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStore_Add(t *testing.T) {
	ctx := context.Background()
	store := New()

	docs := []vectorstore.Document{
		{ID: "1", Content: "hello", Embedding: []float32{1.0, 0.0, 0.0}},
		{ID: "2", Content: "world", Embedding: []float32{0.0, 1.0, 0.0}},
	}

	err := store.Add(ctx, docs)
	require.NoError(t, err)

	stats, err := store.Stats(ctx, "")
	require.NoError(t, err)
	assert.Equal(t, int64(2), stats.DocumentCount)
}

func TestStore_AddGeneratesIDs(t *testing.T) {
	ctx := context.Background()
	store := New()

	docs := []vectorstore.Document{
		{Content: "no id", Embedding: []float32{1.0, 0.0}},
	}

	err := store.Add(ctx, docs)
	require.NoError(t, err)

	// Search should find the document
	results, err := store.Search(ctx, []float32{1.0, 0.0}, vectorstore.SearchOptions{K: 1})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.NotEmpty(t, results[0].ID)
}

func TestStore_Search(t *testing.T) {
	ctx := context.Background()
	store := New()

	docs := []vectorstore.Document{
		{ID: "1", Content: "hello", Embedding: []float32{1.0, 0.0, 0.0}},
		{ID: "2", Content: "world", Embedding: []float32{0.0, 1.0, 0.0}},
		{ID: "3", Content: "foo", Embedding: []float32{0.0, 0.0, 1.0}},
	}

	err := store.Add(ctx, docs)
	require.NoError(t, err)

	// Search for vector closest to doc 1
	results, err := store.Search(ctx, []float32{0.9, 0.1, 0.0}, vectorstore.SearchOptions{K: 2})
	require.NoError(t, err)
	require.Len(t, results, 2)
	assert.Equal(t, "1", results[0].ID)
	assert.Greater(t, results[0].Score, results[1].Score)
}

func TestStore_SearchWithMinScore(t *testing.T) {
	ctx := context.Background()
	store := New()

	docs := []vectorstore.Document{
		{ID: "1", Content: "match", Embedding: embedding.Normalize([]float32{1.0, 0.0, 0.0})},
		{ID: "2", Content: "partial", Embedding: embedding.Normalize([]float32{0.7, 0.7, 0.0})},
		{ID: "3", Content: "no match", Embedding: embedding.Normalize([]float32{0.0, 0.0, 1.0})},
	}

	err := store.Add(ctx, docs)
	require.NoError(t, err)

	query := embedding.Normalize([]float32{1.0, 0.0, 0.0})
	results, err := store.Search(ctx, query, vectorstore.SearchOptions{K: 10, MinScore: 0.9})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "1", results[0].ID)
}

func TestStore_SearchWithFilter(t *testing.T) {
	ctx := context.Background()
	store := New()

	docs := []vectorstore.Document{
		{ID: "1", Content: "doc1", Embedding: []float32{1.0, 0.0}, Metadata: map[string]any{"type": "article"}},
		{ID: "2", Content: "doc2", Embedding: []float32{0.9, 0.1}, Metadata: map[string]any{"type": "blog"}},
		{ID: "3", Content: "doc3", Embedding: []float32{0.8, 0.2}, Metadata: map[string]any{"type": "article"}},
	}

	err := store.Add(ctx, docs)
	require.NoError(t, err)

	results, err := store.Search(ctx, []float32{1.0, 0.0}, vectorstore.SearchOptions{
		K:      10,
		Filter: vectorstore.Eq("type", "article"),
	})
	require.NoError(t, err)
	require.Len(t, results, 2)
	for _, r := range results {
		assert.Equal(t, "article", r.Metadata["type"])
	}
}

func TestStore_SearchWithNamespace(t *testing.T) {
	ctx := context.Background()
	store := New()

	// Add to namespace "a"
	err := store.Add(ctx, []vectorstore.Document{
		{ID: "1", Content: "ns-a", Embedding: []float32{1.0, 0.0}},
	}, func(o *vectorstore.AddOptions) { o.Namespace = "a" })
	require.NoError(t, err)

	// Add to namespace "b"
	err = store.Add(ctx, []vectorstore.Document{
		{ID: "2", Content: "ns-b", Embedding: []float32{0.0, 1.0}},
	}, func(o *vectorstore.AddOptions) { o.Namespace = "b" })
	require.NoError(t, err)

	// Search in namespace "a"
	results, err := store.Search(ctx, []float32{1.0, 0.0}, vectorstore.SearchOptions{K: 10, Namespace: "a"})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "1", results[0].ID)

	// Search in namespace "b"
	results, err = store.Search(ctx, []float32{1.0, 0.0}, vectorstore.SearchOptions{K: 10, Namespace: "b"})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "2", results[0].ID)
}

func TestStore_Delete(t *testing.T) {
	ctx := context.Background()
	store := New()

	docs := []vectorstore.Document{
		{ID: "1", Content: "keep", Embedding: []float32{1.0, 0.0}},
		{ID: "2", Content: "delete", Embedding: []float32{0.0, 1.0}},
	}

	err := store.Add(ctx, docs)
	require.NoError(t, err)

	err = store.Delete(ctx, []string{"2"}, "")
	require.NoError(t, err)

	stats, err := store.Stats(ctx, "")
	require.NoError(t, err)
	assert.Equal(t, int64(1), stats.DocumentCount)
}

func TestStore_Upsert(t *testing.T) {
	ctx := context.Background()
	store := New()

	// Add initial document
	err := store.Add(ctx, []vectorstore.Document{
		{ID: "1", Content: "original", Embedding: []float32{1.0, 0.0}},
	})
	require.NoError(t, err)

	// Upsert (default behavior)
	err = store.Add(ctx, []vectorstore.Document{
		{ID: "1", Content: "updated", Embedding: []float32{0.0, 1.0}},
	})
	require.NoError(t, err)

	results, err := store.Search(ctx, []float32{0.0, 1.0}, vectorstore.SearchOptions{K: 1})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "updated", results[0].Content)
}

func TestStore_NoUpsert(t *testing.T) {
	ctx := context.Background()
	store := New()

	// Add initial document
	err := store.Add(ctx, []vectorstore.Document{
		{ID: "1", Content: "original", Embedding: []float32{1.0, 0.0}},
	})
	require.NoError(t, err)

	// Try to add with upsert disabled
	err = store.Add(ctx, []vectorstore.Document{
		{ID: "1", Content: "should not update", Embedding: []float32{0.0, 1.0}},
	}, func(o *vectorstore.AddOptions) { o.Upsert = false })
	require.NoError(t, err)

	results, err := store.Search(ctx, []float32{1.0, 0.0}, vectorstore.SearchOptions{K: 1})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "original", results[0].Content)
}

func TestStore_Clear(t *testing.T) {
	ctx := context.Background()
	store := New()

	docs := []vectorstore.Document{
		{ID: "1", Content: "hello", Embedding: []float32{1.0, 0.0}},
	}

	err := store.Add(ctx, docs)
	require.NoError(t, err)

	store.Clear()

	stats, err := store.Stats(ctx, "")
	require.NoError(t, err)
	assert.Equal(t, int64(0), stats.DocumentCount)
}

func TestStore_ExcludeEmbeddings(t *testing.T) {
	ctx := context.Background()
	store := New()

	docs := []vectorstore.Document{
		{ID: "1", Content: "hello", Embedding: []float32{1.0, 0.0, 0.0}},
	}

	err := store.Add(ctx, docs)
	require.NoError(t, err)

	// By default, embeddings are excluded
	results, err := store.Search(ctx, []float32{1.0, 0.0, 0.0}, vectorstore.SearchOptions{K: 1})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Nil(t, results[0].Embedding)

	// Explicitly include embeddings
	results, err = store.Search(ctx, []float32{1.0, 0.0, 0.0}, vectorstore.SearchOptions{K: 1, IncludeEmbeddings: true})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.NotNil(t, results[0].Embedding)
}

func TestConcurrentSearchAndWrite(t *testing.T) {
	s := New()
	docs := []vectorstore.Document{{ID: "b", Embedding: embedding.Vector{1, 1}}, {ID: "a", Embedding: embedding.Vector{1, 1}}}
	ctx := t.Context()
	require.NoError(t, s.Add(ctx, docs))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 500 {
			if err := s.Add(ctx, docs); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	defer func() { <-done }()
	for range 500 {
		got, err := s.Search(ctx, embedding.Vector{1, 1}, vectorstore.SearchOptions{IncludeEmbeddings: true})
		require.NoError(t, err)
		require.Equal(t, "a", got[0].ID)
		require.Equal(t, float32(1), got[0].Embedding[0])
		got[0].Embedding[0] = 0
	}
}

func TestFilterScope(t *testing.T) {
	ctx := t.Context()
	s := New()
	for _, f := range []vectorstore.Filter{
		vectorstore.In("role"), vectorstore.Eq("", true), vectorstore.Eq("level", nil),
		vectorstore.Eq("level", math.NaN()), vectorstore.Eq("level", []string{"a"}),
		vectorstore.And(vectorstore.Eq("role", "admin"), vectorstore.Eq("role", "guest")),
	} {
		hits, err := s.Search(ctx, []float32{1, 0}, vectorstore.SearchOptions{Filter: f})
		require.Error(t, err)
		require.Empty(t, hits)
	}
}

func TestMetadataOwnership(t *testing.T) {
	s := New()
	nested := map[string]any{"verified": true}
	doc := vectorstore.Document{ID: "one", Metadata: map[string]any{"data": nested}, Embedding: []float32{1, 0}}
	require.NoError(t, s.Add(t.Context(), []vectorstore.Document{doc}))
	nested["verified"] = false
	for range 2 {
		out, err := s.Search(t.Context(), doc.Embedding, vectorstore.SearchOptions{})
		require.NoError(t, err)
		require.Len(t, out, 1)
		data := out[0].Metadata["data"].(map[string]any)
		require.Equal(t, true, data["verified"])
		data["verified"] = false
	}
}

func BenchmarkTopK(b *testing.B) {
	ctx := b.Context()
	s := New()
	docs := make([]vectorstore.Document, 10000)
	for i := range docs {
		docs[i] = vectorstore.Document{ID: strconv.Itoa(i), Embedding: []float32{1, float32(i), 2, 3}}
	}
	require.NoError(b, s.Add(ctx, docs))
	opts := vectorstore.SearchOptions{K: 10}
	query := embedding.Vector{1, 3, 2, 3}
	b.ReportAllocs()
	for b.Loop() {
		if hits, err := s.Search(ctx, query, opts); err != nil || len(hits) != 10 {
			b.Fatalf("search: %d hits, %v", len(hits), err)
		}
	}
}

func TestTopKReference(t *testing.T) {
	s := New()
	docs := make([]vectorstore.Document, 125)
	var want []string
	for i := range docs {
		id := strconv.Itoa(1000 + i)
		docs[i] = vectorstore.Document{ID: id, Embedding: embedding.Vector{1, float32(i / 5)}, Metadata: vectorstore.Metadata{"even": i%2 == 0}}
		if i%2 == 0 {
			want = append(want, id)
		}
	}
	require.NoError(t, s.Add(t.Context(), docs))
	for _, k := range []int{1, 2, 7, 31, 32, 63, 64, 1000} {
		for range 4 {
			hits, err := s.Search(t.Context(), embedding.Vector{1, 0}, vectorstore.SearchOptions{K: k, Filter: vectorstore.Eq("even", true)})
			require.NoError(t, err)
			require.Len(t, hits, min(k, len(want)))
			for i, hit := range hits {
				require.Equal(t, want[i], hit.ID)
			}
		}
	}
}
