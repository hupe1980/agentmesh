package retrieval

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
)

// Reranker reorders retrieved documents for improved relevance.
type Reranker interface {
	// Rerank reorders documents based on the query.
	Rerank(ctx context.Context, query string, docs []Document) ([]Document, error)
}

// RerankerFunc is a function adapter for Reranker.
type RerankerFunc func(ctx context.Context, query string, docs []Document) ([]Document, error)

// Rerank implements Reranker.
func (f RerankerFunc) Rerank(ctx context.Context, query string, docs []Document) ([]Document, error) {
	return f(ctx, query, docs)
}

// RerankedRetriever wraps a Retriever with reranking.
type RerankedRetriever struct {
	retriever Retriever
	reranker  Reranker
	topK      int
}

// NewRerankedRetriever creates a retriever that reranks results.
// Set topK to 0 to return all reranked results.
func NewRerankedRetriever(retriever Retriever, reranker Reranker, topK int) Retriever {
	return &RerankedRetriever{
		retriever: retriever,
		reranker:  reranker,
		topK:      topK,
	}
}

// Retrieve fetches documents and reranks them.
func (r *RerankedRetriever) Retrieve(ctx context.Context, query string) ([]Document, error) {
	docs, err := r.retriever.Retrieve(ctx, query)
	if err != nil {
		return nil, err
	}

	if len(docs) == 0 {
		return docs, nil
	}

	reranked, err := r.reranker.Rerank(ctx, query, docs)
	if err != nil {
		return nil, err
	}

	if r.topK > 0 && len(reranked) > r.topK {
		reranked = reranked[:r.topK]
	}

	return reranked, nil
}

// ScoreReranker reranks documents using a custom scoring function.
type ScoreReranker struct {
	scorer func(ctx context.Context, query string, doc Document) (float64, error)
}

// NewScoreReranker creates a reranker that uses a custom scoring function.
// Scores must be finite. Equal scores keep their original order.
// Treat the document metadata as read-only.
func NewScoreReranker(scorer func(ctx context.Context, query string, doc Document) (float64, error)) Reranker {
	return &ScoreReranker{scorer: scorer}
}

// Rerank implements Reranker by re-scoring each document.
func (r *ScoreReranker) Rerank(ctx context.Context, query string, docs []Document) ([]Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.scorer == nil {
		return nil, errors.New("retrieval: missing scorer")
	}
	ranked := slices.Clone(docs)
	for i, doc := range ranked {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !finite(doc.Score) {
			return nil, fmt.Errorf("retrieval: non-finite score at rank %d", i+1)
		}
		score, err := r.scorer(ctx, query, doc)
		if err != nil {
			return nil, fmt.Errorf("retrieval: score rank %d: %w", i+1, err)
		}
		if !finite(score) {
			return nil, fmt.Errorf("retrieval: non-finite result at rank %d", i+1)
		}
		ranked[i].Score = score
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(ranked, func(a, b Document) int {
		return cmp.Compare(b.Score, a.Score)
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return ranked, nil
}

// BoostReranker adjusts scores based on metadata field values.
type BoostReranker struct {
	field        string
	boosts       map[any]float64
	defaultBoost float64
}

// NewBoostReranker creates a reranker that boosts scores based on metadata.
// Documents with metadata[field] matching a key in boosts have their score
// multiplied by the corresponding finite boost factor. Absent, null and
// unmatched fields use defaultBoost (zero means 1). A present value must
// be comparable as a Go map key. Equal scores keep their original order.
func NewBoostReranker(field string, boosts map[any]float64, defaultBoost float64) Reranker {
	return &BoostReranker{
		field:        field,
		boosts:       boosts,
		defaultBoost: defaultBoost,
	}
}

// Rerank implements Reranker by applying boost factors.
func (r *BoostReranker) Rerank(ctx context.Context, query string, docs []Document) ([]Document, error) {
	ranker := ScoreReranker{scorer: r.score}
	return ranker.Rerank(ctx, query, docs)
}

func (r *BoostReranker) score(_ context.Context, _ string, doc Document) (float64, error) {
	boost := r.defaultBoost
	if boost == 0 {
		boost = 1
	}
	if value := doc.Metadata[r.field]; value != nil {
		// Check the value itself. A comparable struct can contain an
		// interface whose dynamic value is a slice or map.
		if !reflect.ValueOf(value).Comparable() {
			return 0, errors.New("boost field must be comparable")
		}
		if factor, ok := r.boosts[value]; ok {
			boost = factor
		}
	}
	if !finite(boost) {
		return 0, errors.New("non-finite boost factor")
	}
	return doc.Score * boost, nil
}

// ChainedReranker applies multiple rerankers in sequence.
type ChainedReranker struct {
	rerankers []Reranker
}

// NewChainedReranker creates a reranker that applies multiple rerankers in order.
func NewChainedReranker(rerankers ...Reranker) Reranker {
	return &ChainedReranker{rerankers: rerankers}
}

// Rerank implements Reranker by applying each reranker in sequence.
func (r *ChainedReranker) Rerank(ctx context.Context, query string, docs []Document) ([]Document, error) {
	result := docs
	for _, reranker := range r.rerankers {
		var err error
		result, err = reranker.Rerank(ctx, query, result)
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}
