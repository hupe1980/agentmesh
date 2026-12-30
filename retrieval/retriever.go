package retrieval

import (
	"context"
	"fmt"
	"math"

	"github.com/hupe1980/agentmesh/vectorstore"
)

// Document represents a single piece of retrieved content and its metadata.
type Document struct {
	// ID is an opaque record identifier within the authorized corpus.
	// Empty means unavailable. Multiple passages can share an ID.
	ID          string `json:"id,omitempty"`
	PageContent string `json:"page_content"`
	// Score is a finite relevance score. Higher values rank first, including
	// when scores are negative.
	Score    float64        `json:"score"`
	Metadata map[string]any `json:"metadata"`
}

func finite(score float64) bool {
	return !math.IsNaN(score) && !math.IsInf(score, 0)
}

func vectorDocuments(ctx context.Context, docs []vectorstore.Document) ([]Document, error) {
	results := make([]Document, len(docs))
	for i, doc := range docs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !finite(doc.Score) {
			return nil, fmt.Errorf("retrieval: non-finite score at rank %d", i+1)
		}
		results[i] = Document{
			ID: doc.ID, PageContent: doc.Content, Score: doc.Score, Metadata: doc.Metadata,
		}
	}
	return results, nil
}

// Retriever defines the contract for retrieving documents for a given query.
type Retriever interface {
	Retrieve(ctx context.Context, query string) ([]Document, error)
}

// RetrieverFunc is a function adapter for Retriever.
type RetrieverFunc func(ctx context.Context, query string) ([]Document, error)

// Retrieve implements Retriever.
func (f RetrieverFunc) Retrieve(ctx context.Context, query string) ([]Document, error) {
	return f(ctx, query)
}
