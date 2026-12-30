package retrieval

import (
	"context"
	"math"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRerankerFunc(t *testing.T) {
	ctx := context.Background()

	reranker := RerankerFunc(func(ctx context.Context, query string, docs []Document) ([]Document, error) {
		// Reverse the order
		result := make([]Document, len(docs))
		for i, doc := range docs {
			result[len(docs)-1-i] = doc
		}
		return result, nil
	})

	docs := []Document{
		{PageContent: "first", Score: 0.9},
		{PageContent: "second", Score: 0.8},
	}

	reranked, err := reranker.Rerank(ctx, "query", docs)
	require.NoError(t, err)
	assert.Equal(t, "second", reranked[0].PageContent)
	assert.Equal(t, "first", reranked[1].PageContent)
}

func TestScoreReranker(t *testing.T) {
	ctx := context.Background()

	// Scorer that prefers shorter content
	scorer := func(ctx context.Context, query string, doc Document) (float64, error) {
		return 1.0 / float64(len(doc.PageContent)+1), nil
	}

	reranker := NewScoreReranker(scorer)

	docs := []Document{
		{PageContent: "this is a very long document"},
		{PageContent: "short"},
		{PageContent: "medium length"},
	}

	reranked, err := reranker.Rerank(ctx, "query", docs)
	require.NoError(t, err)
	require.Len(t, reranked, 3)

	// Shortest should be first
	assert.Equal(t, "short", reranked[0].PageContent)
}

func TestBoostReranker(t *testing.T) {
	ctx := context.Background()

	reranker := NewBoostReranker("priority", map[any]float64{
		"high":   2.0,
		"medium": 1.0,
		"low":    0.5,
	}, 1.0)

	docs := []Document{
		{PageContent: "doc1", Score: 0.8, Metadata: map[string]any{"priority": "low"}},
		{PageContent: "doc2", Score: 0.7, Metadata: map[string]any{"priority": "high"}},
		{PageContent: "doc3", Score: 0.9, Metadata: map[string]any{"priority": "medium"}},
	}

	reranked, err := reranker.Rerank(ctx, "query", docs)
	require.NoError(t, err)

	// doc2 with high boost should be first (0.7 * 2.0 = 1.4)
	assert.Equal(t, "doc2", reranked[0].PageContent)
	assert.InDelta(t, 1.4, reranked[0].Score, 0.001)
}

func TestRerankedRetriever(t *testing.T) {
	ctx := context.Background()

	// Mock retriever
	baseRetriever := RetrieverFunc(func(ctx context.Context, query string) ([]Document, error) {
		return []Document{
			{PageContent: "doc1", Score: 0.9},
			{PageContent: "doc2", Score: 0.8},
			{PageContent: "doc3", Score: 0.7},
		}, nil
	})

	// Reranker that reverses order
	reranker := RerankerFunc(func(ctx context.Context, query string, docs []Document) ([]Document, error) {
		result := make([]Document, len(docs))
		for i, doc := range docs {
			result[len(docs)-1-i] = doc
		}
		return result, nil
	})

	retriever := NewRerankedRetriever(baseRetriever, reranker, 2)

	results, err := retriever.Retrieve(ctx, "query")
	require.NoError(t, err)
	require.Len(t, results, 2)
	assert.Equal(t, "doc3", results[0].PageContent)
	assert.Equal(t, "doc2", results[1].PageContent)
}

func TestChainedReranker(t *testing.T) {
	ctx := context.Background()

	// First reranker: reverse
	reverse := RerankerFunc(func(ctx context.Context, query string, docs []Document) ([]Document, error) {
		result := make([]Document, len(docs))
		for i, doc := range docs {
			result[len(docs)-1-i] = doc
		}
		return result, nil
	})

	// Second reranker: take first two
	first2 := RerankerFunc(func(ctx context.Context, query string, docs []Document) ([]Document, error) {
		if len(docs) > 2 {
			docs = docs[:2]
		}
		return docs, nil
	})

	chained := NewChainedReranker(reverse, first2)

	docs := []Document{
		{PageContent: "A"},
		{PageContent: "B"},
		{PageContent: "C"},
	}

	result, err := chained.Rerank(ctx, "query", docs)
	require.NoError(t, err)
	require.Len(t, result, 2)
	assert.Equal(t, "C", result[0].PageContent)
	assert.Equal(t, "B", result[1].PageContent)
}

func TestRankingInputs(t *testing.T) {
	boost := NewBoostReranker("tag", map[any]float64{
		"priority": 2, "invalid": math.Inf(1), nil: 10,
	}, 0)
	scorer := func(score float64) Reranker {
		return NewScoreReranker(func(context.Context, string, Document) (float64, error) {
			return score, nil
		})
	}
	doc := func(score float64, tag any) Document {
		return Document{Score: score, Metadata: map[string]any{"tag": tag}}
	}
	for _, tc := range []struct {
		name   string
		ranker Reranker
		doc    Document
		want   string
	}{
		{"map", boost, doc(1, map[string]string{"private": "marker"}), "comparable"},
		{"list", boost, doc(1, []string{"private"}), "comparable"},
		{"nested list", boost, doc(1, struct{ K any }{[]byte("private")}), "comparable"},
		{"overflow", boost, doc(math.MaxFloat64, "priority"), "non-finite"},
		{"factor", boost, doc(1, "invalid"), "non-finite"},
		{"default factor", NewBoostReranker("tag", nil, math.NaN()), doc(1, nil), "non-finite"},
		{"negative infinity", boost, doc(math.Inf(-1), nil), "non-finite"},
		{"invalid input", scorer(1), doc(math.NaN(), nil), "non-finite"},
		{"invalid output", scorer(math.Inf(1)), doc(0, nil), "non-finite"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.ranker.Rerank(t.Context(), "query", []Document{tc.doc})
			require.ErrorContains(t, err, tc.want)
			require.NotContains(t, err.Error(), "private")
			require.Nil(t, got)
		})
	}
	t.Run("null and absent use default", func(t *testing.T) {
		docs := []Document{doc(-2, "priority"), doc(-3, nil), {Score: -1}}
		got, err := boost.Rerank(t.Context(), "", docs)
		require.NoError(t, err)
		require.Equal(t, []Document{{Score: -1}, doc(-3, nil), doc(-4, "priority")}, got)
		require.Equal(t, -2.0, docs[0].Score)
	})
	t.Run("ties retain input order", func(t *testing.T) {
		var docs []Document
		for i := range 50 {
			docs = append(docs, Document{ID: strconv.Itoa(i), Score: float64(i % 2)})
		}
		for _, ranker := range []Reranker{boost, NewScoreReranker(func(_ context.Context, _ string, d Document) (float64, error) {
			return d.Score, nil
		})} {
			got, err := ranker.Rerank(t.Context(), "", docs)
			require.NoError(t, err)
			for i := range 25 {
				require.Equal(t, docs[2*i+1], got[i])
				require.Equal(t, docs[2*i], got[i+25])
			}
		}
	})
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ranker := NewScoreReranker(func(context.Context, string, Document) (float64, error) {
			cancel()
			return 1, nil
		})
		for _, r := range []Reranker{ranker, boost} {
			got, err := r.Rerank(ctx, "", []Document{{}})
			require.ErrorIs(t, err, context.Canceled)
			require.Nil(t, got)
		}
	})
}
