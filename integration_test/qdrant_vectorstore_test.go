package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/vectorstore"
	vsqdrant "github.com/hupe1980/agentmesh/vectorstore/qdrant"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go/modules/qdrant"
)

// setupQdrantContainer starts a Qdrant container for testing.
func setupQdrantContainer(t *testing.T, ctx context.Context) (string, func()) {
	t.Helper()

	container, err := qdrant.Run(ctx, "qdrant/qdrant:latest")
	require.NoError(t, err)

	grpcEndpoint, err := container.GRPCEndpoint(ctx)
	require.NoError(t, err)

	cleanup := func() {
		if err := container.Terminate(ctx); err != nil {
			t.Logf("failed to terminate container: %v", err)
		}
	}

	return grpcEndpoint, cleanup
}

func TestQdrantVectorStore_BasicOperations(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	endpoint, cleanup := setupQdrantContainer(t, ctx)
	defer cleanup()

	// Create embedder
	embedder := embedding.NewSimpleEmbedder(4)

	// Create store with auto-create enabled
	store, err := vsqdrant.NewFromAddr(
		endpoint,
		vsqdrant.WithCollectionName("test_collection"),
		vsqdrant.WithDimensions(4),
		vsqdrant.WithAutoCreateCollection(true),
	)
	require.NoError(t, err)
	defer store.Close()

	// Embed documents before adding
	docs := []vectorstore.Document{
		{
			ID:       "doc1",
			Content:  "The quick brown fox jumps over the lazy dog",
			Metadata: map[string]any{"category": "animals", "priority": 1},
		},
		{
			ID:       "doc2",
			Content:  "A journey of a thousand miles begins with a single step",
			Metadata: map[string]any{"category": "wisdom", "priority": 2},
		},
		{
			ID:       "doc3",
			Content:  "To be or not to be, that is the question",
			Metadata: map[string]any{"category": "literature", "priority": 3},
		},
	}

	// Embed each document
	for i := range docs {
		emb, err := embedder.Embed(ctx, docs[i].Content)
		require.NoError(t, err)
		docs[i].Embedding = emb
	}

	err = store.Add(ctx, docs)
	require.NoError(t, err)

	// Search for similar documents
	queryEmb, err := embedder.Embed(ctx, "fox and dog")
	require.NoError(t, err)

	results, err := store.Search(ctx, queryEmb, vectorstore.SearchOptions{
		K: 2,
	})
	require.NoError(t, err)
	assert.Len(t, results, 2)

	// Search with metadata filter
	queryEmb2, err := embedder.Embed(ctx, "wisdom")
	require.NoError(t, err)

	results, err = store.Search(ctx, queryEmb2, vectorstore.SearchOptions{
		K: 10,
		Filter: map[string]any{
			"category": "wisdom",
		},
	})
	require.NoError(t, err)
	assert.Len(t, results, 1)
	assert.Equal(t, "doc2", results[0].ID)
}

func TestQdrantVectorStore_Namespaces(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	endpoint, cleanup := setupQdrantContainer(t, ctx)
	defer cleanup()

	store, err := vsqdrant.NewFromAddr(
		endpoint,
		vsqdrant.WithCollectionName("namespace_test"),
		vsqdrant.WithDimensions(4),
		vsqdrant.WithAutoCreateCollection(true),
	)
	require.NoError(t, err)
	defer store.Close()

	v := embedding.Vector{1, 0, 0, 0}
	names := []string{"a-b", "ab", "", "a/B"}
	for _, ns := range names {
		docs := []vectorstore.Document{{ID: "same", Content: "in:" + ns, Embedding: v, Metadata: vectorstore.Metadata{"n": 7, "x.y": true, "_id": "forged", "content": "fake", "agentmeshScope": "wrong"}}}
		require.NoError(t, store.Add(ctx, docs, func(o *vectorstore.AddOptions) { o.Namespace = ns }))
	}
	check := func(ns string, filter vectorstore.Filter, want bool) {
		t.Helper()
		hits, err := store.Search(ctx, v, vectorstore.SearchOptions{Namespace: ns, Filter: filter, IncludeEmbeddings: true})
		require.NoError(t, err)
		if !want {
			require.Empty(t, hits)
			return
		}
		require.Len(t, hits, 1)
		require.Equal(t, "in:"+ns, hits[0].Content)
		require.Equal(t, "same", hits[0].ID)
		require.Equal(t, "forged", hits[0].Metadata["_id"])
		require.Equal(t, []float32(v), []float32(hits[0].Embedding))
	}
	for _, ns := range names {
		check(ns, nil, true)
	}
	require.NoError(t, store.Delete(ctx, []string{"same"}, names[0]))
	for i, ns := range names {
		check(ns, nil, i != 0)
		check(ns, vectorstore.And(vectorstore.In("n", 6, 7), vectorstore.Eq("x.y", true)), i != 0)
		check(ns, vectorstore.Eq("n", "7"), false)
	}
}

func TestQdrantVectorStore_IndexOperations(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	endpoint, cleanup := setupQdrantContainer(t, ctx)
	defer cleanup()

	store, err := vsqdrant.NewFromAddr(
		endpoint,
		vsqdrant.WithDimensions(4),
		vsqdrant.WithAutoCreateCollection(false), // Don't auto-create
	)
	require.NoError(t, err)
	defer store.Close()

	// Create multiple indexes
	err = store.CreateIndex(ctx, "index1", 4, embedding.Cosine)
	require.NoError(t, err)

	err = store.CreateIndex(ctx, "index2", 4, embedding.Cosine)
	require.NoError(t, err)

	// List indexes
	indexes, err := store.ListIndexes(ctx)
	require.NoError(t, err)
	assert.Contains(t, indexes, "index1")
	assert.Contains(t, indexes, "index2")

	// Delete an index
	err = store.DeleteIndex(ctx, "index1")
	require.NoError(t, err)

	indexes, err = store.ListIndexes(ctx)
	require.NoError(t, err)
	assert.NotContains(t, indexes, "index1")
	assert.Contains(t, indexes, "index2")
}

func TestQdrantVectorStore_Delete(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	endpoint, cleanup := setupQdrantContainer(t, ctx)
	defer cleanup()

	embedder := embedding.NewSimpleEmbedder(4)

	store, err := vsqdrant.NewFromAddr(
		endpoint,
		vsqdrant.WithCollectionName("delete_test"),
		vsqdrant.WithDimensions(4),
		vsqdrant.WithAutoCreateCollection(true),
	)
	require.NoError(t, err)
	defer store.Close()

	// Add documents
	docs := []vectorstore.Document{
		{ID: "del1", Content: "Document to delete"},
		{ID: "del2", Content: "Document to keep"},
	}
	for i := range docs {
		emb, err := embedder.Embed(ctx, docs[i].Content)
		require.NoError(t, err)
		docs[i].Embedding = emb
	}
	err = store.Add(ctx, docs)
	require.NoError(t, err)

	// Delete one document
	err = store.Delete(ctx, []string{"del1"}, "")
	require.NoError(t, err)

	// Search should only return the remaining document
	queryEmb, err := embedder.Embed(ctx, "document")
	require.NoError(t, err)

	results, err := store.Search(ctx, queryEmb, vectorstore.SearchOptions{
		K: 10,
	})
	require.NoError(t, err)
	assert.Len(t, results, 1)
	assert.Equal(t, "del2", results[0].ID)
}

func TestQdrantVectorStore_Search(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	endpoint, cleanup := setupQdrantContainer(t, ctx)
	defer cleanup()

	embedder := embedding.NewSimpleEmbedder(4)

	store, err := vsqdrant.NewFromAddr(
		endpoint,
		vsqdrant.WithCollectionName("search_test"),
		vsqdrant.WithDimensions(4),
		vsqdrant.WithAutoCreateCollection(true),
	)
	require.NoError(t, err)
	defer store.Close()

	// Add documents
	docs := []vectorstore.Document{
		{ID: "s1", Content: "apple banana cherry"},
		{ID: "s2", Content: "dog cat mouse"},
		{ID: "s3", Content: "red green blue"},
	}
	for i := range docs {
		emb, err := embedder.Embed(ctx, docs[i].Content)
		require.NoError(t, err)
		docs[i].Embedding = emb
	}
	err = store.Add(ctx, docs)
	require.NoError(t, err)

	// Test K parameter
	queryEmb, err := embedder.Embed(ctx, "test")
	require.NoError(t, err)

	results, err := store.Search(ctx, queryEmb, vectorstore.SearchOptions{
		K: 1,
	})
	require.NoError(t, err)
	assert.Len(t, results, 1)

	// Test with embeddings included
	results, err = store.Search(ctx, queryEmb, vectorstore.SearchOptions{
		K:                 1,
		IncludeEmbeddings: true,
	})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.NotNil(t, results[0].Embedding)
	assert.Len(t, results[0].Embedding, 4)
}
