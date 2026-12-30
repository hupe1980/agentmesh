package retrieval

import (
	"context"
	"math"
	"testing"

	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/vectorstore"
	vsmemory "github.com/hupe1980/agentmesh/vectorstore/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVectorStoreRetriever(t *testing.T) {
	ctx := context.Background()

	// Create embedder and store
	embedder := embedding.NewSimpleEmbedder(64)
	store := vsmemory.New()

	// Add some documents
	texts := []string{
		"The quick brown fox jumps over the lazy dog",
		"Machine learning is a subset of artificial intelligence",
		"Go is a statically typed programming language",
	}

	embeddings, err := embedder.EmbedBatch(ctx, texts)
	require.NoError(t, err)

	docs := make([]vectorstore.Document, len(texts))
	for i, text := range texts {
		docs[i] = vectorstore.Document{
			ID:        string(rune('a' + i)),
			Content:   text,
			Embedding: embeddings[i],
			Metadata:  map[string]any{"index": i},
		}
	}

	err = store.Add(ctx, docs)
	require.NoError(t, err)

	// Create retriever - use K=3 to get all documents and verify ML doc is included
	retriever := NewVectorStoreRetriever(store, embedder, WithK(3))

	// Retrieve
	results, err := retriever.Retrieve(ctx, "artificial intelligence and machine learning")
	require.NoError(t, err)
	require.NotEmpty(t, results)

	// Should find the ML document somewhere in the results
	found := false
	for _, r := range results {
		if r.PageContent == texts[1] {
			found = true
			break
		}
	}
	assert.True(t, found, "Should find the machine learning document")
}

func TestVectorStoreRetrieverWithFilter(t *testing.T) {
	ctx := context.Background()

	embedder := embedding.NewSimpleEmbedder(64)
	store := vsmemory.New()

	docs := []vectorstore.Document{
		{ID: "1", Content: "doc about cats", Embedding: mustEmbed(embedder, "cats"), Metadata: map[string]any{"category": "animals"}},
		{ID: "2", Content: "doc about dogs", Embedding: mustEmbed(embedder, "dogs"), Metadata: map[string]any{"category": "animals"}},
		{ID: "3", Content: "doc about cars", Embedding: mustEmbed(embedder, "cars"), Metadata: map[string]any{"category": "vehicles"}},
	}

	err := store.Add(ctx, docs)
	require.NoError(t, err)

	retriever := NewVectorStoreRetriever(store, embedder,
		WithK(10),
		WithFilter(vectorstore.Eq("category", "animals")),
	)

	results, err := retriever.Retrieve(ctx, "pets")
	require.NoError(t, err)
	require.Len(t, results, 2)

	for _, r := range results {
		assert.Equal(t, "animals", r.Metadata["category"])
	}
}

func mustEmbed(e embedding.Embedder, text string) embedding.Vector {
	vec, err := e.Embed(context.Background(), text)
	if err != nil {
		panic(err)
	}
	return vec
}

type sourceStore struct {
	vectorstore.VectorStore
	docs []vectorstore.Document
}

func (s sourceStore) Search(context.Context, embedding.Vector, vectorstore.SearchOptions) ([]vectorstore.Document, error) {
	return s.docs, nil
}

func (s sourceStore) SearchHybrid(context.Context, string, embedding.Vector, vectorstore.HybridSearchOptions) ([]vectorstore.Document, error) {
	return s.docs, nil
}

func TestSourceIdentity(t *testing.T) {
	store := sourceStore{docs: []vectorstore.Document{
		{ID: "b", Content: "same", Score: -1},
		{ID: "a", Content: "same", Score: -1},
		{ID: "b", Content: "same", Score: -1},
		{Content: "same", Score: -1, Metadata: map[string]any{"id": "untrusted"}},
	}}
	embedder := &mockHybridEmbedder{}
	paths := []Retriever{NewVectorStoreRetriever(store, embedder), NewHybridVectorStoreRetriever(store, embedder)}
	merged := NewMergerRetriever(paths)
	ranked := NewRerankedRetriever(merged, NewBoostReranker("unknown", nil, 1), 0)
	docs, err := ranked.Retrieve(t.Context(), "query")
	require.NoError(t, err)
	require.Len(t, docs, 2*len(store.docs))
	for i, doc := range docs {
		want := store.docs[i%len(store.docs)]
		require.Equal(t, Document{ID: want.ID, PageContent: want.Content, Score: want.Score, Metadata: want.Metadata}, doc)
	}
	store.docs[1].Score = math.NaN()
	for _, path := range paths {
		docs, err := path.Retrieve(t.Context(), "query")
		require.ErrorContains(t, err, "non-finite")
		require.Nil(t, docs)
	}
}
