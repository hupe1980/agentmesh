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

func TestVectorAdmission(t *testing.T) {
	ctx := t.Context()
	original := vectorstore.Document{ID: "private-id", Content: "private-body", Embedding: []float32{1, 0}}
	for name, v := range map[string][]float32{
		"missing": nil, "empty": {}, "wrong width": {1}, "signed zero": {0, float32(math.Copysign(0, -1))},
		"nan": {float32(math.NaN()), 1}, "inf": {42, float32(math.Inf(1))}, "negative inf": {1, float32(math.Inf(-1))},
	} {
		t.Run(name, func(t *testing.T) {
			s := New()
			require.NoError(t, s.Add(ctx, []vectorstore.Document{original}))
			bad := original
			bad.Embedding = v
			for _, upsert := range []bool{false, true} {
				err := s.Add(ctx, []vectorstore.Document{
					{ID: "new", Embedding: []float32{1, 1}},
					{ID: original.ID, Content: "changed", Embedding: []float32{0, 1}},
					bad,
				}, func(o *vectorstore.AddOptions) { o.Upsert = upsert })
				require.ErrorIs(t, err, ErrInvalidInput)
				require.NotContains(t, err.Error(), "private")
				require.NotContains(t, err.Error(), "42")
				docs, err := s.ScanNamespace(ctx, "")
				require.NoError(t, err)
				require.Len(t, docs, 1)
				require.Equal(t, original.Content, docs[0].Content)
			}
		})
	}
	t.Run("width lifetime", func(t *testing.T) {
		s := New()
		wide := vectorstore.Document{ID: original.ID, Embedding: []float32{1, 2, 3}}
		require.ErrorIs(t, s.Add(ctx, []vectorstore.Document{original, wide}), ErrInvalidInput)
		require.NoError(t, s.Add(ctx, nil))
		_, err := s.Search(ctx, []float32{1}, vectorstore.SearchOptions{})
		require.NoError(t, err)
		require.NoError(t, s.Add(ctx, []vectorstore.Document{wide}))
		require.NoError(t, s.Add(ctx, []vectorstore.Document{original}, func(o *vectorstore.AddOptions) { o.Namespace = "other" }))
		stats, err := s.Stats(ctx, "")
		require.NoError(t, err)
		require.Equal(t, 3, stats.Dimensions)
		require.NoError(t, s.Delete(ctx, []string{wide.ID}, ""))
		require.NoError(t, s.Add(ctx, []vectorstore.Document{original}))
		require.NoError(t, s.ClearNamespace(ctx, ""))
		require.NoError(t, s.Add(ctx, []vectorstore.Document{wide}))
		require.NoError(t, s.Close()) // no-op in memory
		require.ErrorIs(t, s.Add(ctx, []vectorstore.Document{original}), ErrInvalidInput)
		s.Clear()
		require.NoError(t, s.Add(ctx, []vectorstore.Document{original}))
	})
	t.Run("concurrent first writers", func(t *testing.T) {
		s := New()
		start := make(chan struct{})
		out := make(chan error, 2)
		for _, width := range []int{2, 3} {
			go func() {
				v := make([]float32, width)
				v[0] = 1
				<-start
				out <- s.Add(ctx, []vectorstore.Document{{ID: strconv.Itoa(width), Embedding: v}, {ID: "second", Embedding: v}})
			}()
		}
		close(start)
		a, b := <-out, <-out
		if b == nil {
			a, b = b, a
		}
		require.NoError(t, a)
		require.ErrorIs(t, b, ErrInvalidInput)
		stats, err := s.Stats(ctx, "")
		require.NoError(t, err)
		require.EqualValues(t, 2, stats.DocumentCount)
	})
}

func TestVectorQuery(t *testing.T) {
	ctx := t.Context()
	valid := vectorstore.Document{ID: "secret", Content: "private", Embedding: []float32{1, 0}}
	s := New()
	for _, populated := range []bool{false, true} {
		if populated {
			require.NoError(t, s.Add(ctx, []vectorstore.Document{valid}))
		}
		for _, v := range [][]float32{nil, {}, {0, 0}, {float32(math.NaN()), 1}, {1, float32(math.Inf(1))}} {
			out, err := s.Search(ctx, v, vectorstore.SearchOptions{Filter: vectorstore.Eq("key", "none")})
			require.ErrorIs(t, err, ErrInvalidInput)
			require.Nil(t, out)
		}
		for _, limit := range []float64{math.Inf(-1), math.Inf(1), math.NaN()} {
			out, err := s.Search(ctx, valid.Embedding, vectorstore.SearchOptions{MinScore: limit})
			require.ErrorIs(t, err, ErrInvalidInput)
			require.Nil(t, out)
		}
	}
	out, err := s.Search(ctx, []float32{1}, vectorstore.SearchOptions{Filter: vectorstore.Eq("key", "none")})
	require.ErrorIs(t, err, ErrInvalidInput)
	require.Nil(t, out)
	require.NotContains(t, err.Error(), "secret")
	bad := New(func(o *Options) { o.Metric = embedding.Metric(99) })
	require.ErrorIs(t, bad.Add(ctx, []vectorstore.Document{valid}), ErrInvalidInput)
	_, err = bad.Search(ctx, valid.Embedding, vectorstore.SearchOptions{})
	require.ErrorIs(t, err, ErrInvalidInput)
	for _, metric := range []embedding.Metric{embedding.DotProduct, embedding.Euclidean} {
		zero := []float32{0, 0}
		store := New(func(o *Options) { o.Metric = metric })
		require.NoError(t, store.Add(ctx, []vectorstore.Document{{Embedding: zero}}))
		out, err := store.Search(ctx, zero, vectorstore.SearchOptions{})
		require.NoError(t, err)
		require.Len(t, out, 1)
		require.Equal(t, float64(embedding.Similarity(zero, zero, metric)), out[0].Score)
	}
}

func TestVectorPrecision(t *testing.T) {
	ctx := t.Context()
	large, small := float32(math.MaxFloat32), float32(math.SmallestNonzeroFloat32)
	for _, tc := range []struct {
		name   string
		metric embedding.Metric
		a, b   []float32
		want   float64
	}{
		{"huge cosine", embedding.Cosine, []float32{large, large}, []float32{large, 0}, math.Sqrt(.5)},
		{"tiny cosine", embedding.Cosine, []float32{small, small}, []float32{small, 0}, math.Sqrt(.5)},
		{"orthogonal", embedding.Cosine, []float32{large, large}, []float32{large, -large}, 0},
		{"dot overflow", embedding.DotProduct, []float32{large, large}, []float32{large, large}, 2 * float64(large) * float64(large)},
		{"dot cancellation", embedding.DotProduct, []float32{large, 1, large}, []float32{large, 1, -large}, 1},
		{"l2 overflow", embedding.Euclidean, []float32{large, 0}, []float32{-large, 0}, 1 / (1 + 2*float64(large))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := New(func(o *Options) { o.Metric = tc.metric })
			require.NoError(t, store.Add(ctx, []vectorstore.Document{{ID: "b", Embedding: tc.a}, {ID: "a", Embedding: tc.a}}))
			out, err := store.Search(ctx, tc.b, vectorstore.SearchOptions{})
			require.NoError(t, err)
			require.Len(t, out, 2)
			require.Equal(t, "a", out[0].ID)
			require.InDelta(t, tc.want, out[0].Score, math.Abs(tc.want)*1e-12)
			require.Equal(t, out[0].Score, out[1].Score)
		})
	}
}

func TestVectorSelfMatch(t *testing.T) {
	// Dot product and norm can round differently. Equal nonzero vectors
	// must still qualify at an inclusive threshold of one.
	v := []float32{-0.016193675, 0.9563795, -1.7585858}
	s := New()
	require.NoError(t, s.Add(t.Context(), []vectorstore.Document{{ID: "self", Embedding: v}}))
	out, err := s.Search(t.Context(), v, vectorstore.SearchOptions{MinScore: 1})
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Equal(t, 1.0, out[0].Score)
}
