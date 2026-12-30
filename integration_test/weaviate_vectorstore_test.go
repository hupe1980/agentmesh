package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/hupe1980/agentmesh/vectorstore/weaviate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	tc "github.com/testcontainers/testcontainers-go"
	tcweaviate "github.com/testcontainers/testcontainers-go/modules/weaviate"
)

// setupWeaviateContainer creates a Weaviate container for testing.
func setupWeaviateContainer(t *testing.T, ctx context.Context) (*weaviate.Store, func()) {
	t.Helper()

	container, err := tcweaviate.Run(ctx, "semitechnologies/weaviate:1.24.0")
	require.NoError(t, err)

	scheme, host, err := container.HttpHostAddress(ctx)
	require.NoError(t, err)

	store, err := weaviate.New(ctx, host, scheme,
		weaviate.WithClassName("TestDocuments"),
		weaviate.WithMetric(embedding.Cosine),
	)
	require.NoError(t, err)

	// Ensure the class is created with the correct metric
	err = store.EnsureClass(ctx, "TestDocuments", embedding.Cosine)
	require.NoError(t, err)

	cleanup := func() {
		_ = store.Close()
		_ = tc.TerminateContainer(container)
	}

	return store, cleanup
}

func TestWeaviateVectorStore_BasicOperations(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("skipping integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	store, cleanup := setupWeaviateContainer(t, ctx)
	defer cleanup()

	// Test Add
	docs := []vectorstore.Document{
		{
			ID:        "doc1",
			Content:   "Hello world",
			Embedding: []float32{0.1, 0.2, 0.3, 0.4},
			Metadata:  map[string]any{"category": "greeting"},
		},
		{
			ID:        "doc2",
			Content:   "Goodbye world",
			Embedding: []float32{0.4, 0.3, 0.2, 0.1},
			Metadata:  map[string]any{"category": "farewell"},
		},
	}

	err := store.Add(ctx, docs)
	require.NoError(t, err)

	// Wait for indexing
	time.Sleep(1 * time.Second)

	// Test Search
	results, err := store.Search(ctx, []float32{0.1, 0.2, 0.3, 0.4}, vectorstore.SearchOptions{K: 5})
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(results), 1)
	assert.Equal(t, "doc1", results[0].ID)

	// Test Delete
	err = store.Delete(ctx, []string{"doc1"}, "")
	require.NoError(t, err)
}

func TestWeaviateVectorStore_Namespaces(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("skipping integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	store, cleanup := setupWeaviateContainer(t, ctx)
	defer cleanup()

	query := []float32{1, 0, 0, 0}
	namespaces := []string{"", "group-a", "Group A", "group/a"}
	for _, ns := range namespaces {
		docs := []vectorstore.Document{{ID: "same", Content: "shared " + ns, Embedding: query, Metadata: map[string]any{"label": ns}}}
		require.NoError(t, store.Add(ctx, docs, func(o *vectorstore.AddOptions) { o.Namespace = ns }))
	}

	check := func(ns string, removed bool) {
		t.Helper()
		opts := vectorstore.SearchOptions{K: 10, Namespace: ns}
		for _, hybrid := range []bool{false, true} {
			require.EventuallyWithT(t, func(c *assert.CollectT) {
				var docs []vectorstore.Document
				var err error
				if hybrid {
					docs, err = store.SearchHybrid(ctx, "shared", query, vectorstore.HybridSearchOptions{SearchOptions: opts, Alpha: 0.5})
				} else {
					docs, err = store.Search(ctx, query, opts)
				}
				require.NoError(c, err)
				if removed {
					require.Empty(c, docs)
					return
				}
				require.Len(c, docs, 1)
				require.Equal(c, "same", docs[0].ID)
				require.Equal(c, "shared "+ns, docs[0].Content)
				require.Equal(c, ns, docs[0].Metadata["label"])
			}, 10*time.Second, 100*time.Millisecond)
		}
	}
	for _, ns := range namespaces {
		check(ns, false)
	}
	require.NoError(t, store.Delete(ctx, []string{"same"}, "group-a"))
	for _, ns := range namespaces {
		check(ns, ns == "group-a")
	}

}

func TestWeaviateVectorStore_IndexOperations(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("skipping integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	store, cleanup := setupWeaviateContainer(t, ctx)
	defer cleanup()

	// Create a new index (class)
	err := store.CreateIndex(ctx, "NewClass", 4, embedding.Cosine)
	require.NoError(t, err)

	// List indexes
	indexes, err := store.ListIndexes(ctx)
	require.NoError(t, err)
	assert.Contains(t, indexes, "NewClass")

	// Delete the new index
	err = store.DeleteIndex(ctx, "NewClass")
	require.NoError(t, err)

	// Verify deletion
	indexes, err = store.ListIndexes(ctx)
	require.NoError(t, err)
	assert.NotContains(t, indexes, "NewClass")
}

func TestWeaviateVectorStore_Search(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("skipping integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	store, cleanup := setupWeaviateContainer(t, ctx)
	defer cleanup()

	// Add documents
	docs := []vectorstore.Document{
		{ID: "d1", Content: "First document", Embedding: []float32{1.0, 0.0, 0.0, 0.0}},
		{ID: "d2", Content: "Second document", Embedding: []float32{0.9, 0.1, 0.0, 0.0}},
		{ID: "d3", Content: "Third document", Embedding: []float32{0.0, 1.0, 0.0, 0.0}},
	}

	err := store.Add(ctx, docs)
	require.NoError(t, err)

	// Wait for indexing
	time.Sleep(1 * time.Second)

	// Search with K limit
	results, err := store.Search(ctx, []float32{1.0, 0.0, 0.0, 0.0}, vectorstore.SearchOptions{
		K: 2,
	})
	require.NoError(t, err)
	assert.Len(t, results, 2)

	// Search with MinScore
	results, err = store.Search(ctx, []float32{1.0, 0.0, 0.0, 0.0}, vectorstore.SearchOptions{
		K:        5,
		MinScore: 0.9,
	})
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(results), 1)
	for _, r := range results {
		assert.GreaterOrEqual(t, r.Score, 0.9)
	}
}

func TestWeaviateVectorStore_Delete(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("skipping integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	store, cleanup := setupWeaviateContainer(t, ctx)
	defer cleanup()

	// Add documents
	docs := []vectorstore.Document{
		{ID: "del1", Content: "Delete me 1", Embedding: []float32{0.1, 0.2, 0.3, 0.4}},
		{ID: "del2", Content: "Delete me 2", Embedding: []float32{0.2, 0.3, 0.4, 0.5}},
		{ID: "del3", Content: "Keep me", Embedding: []float32{0.3, 0.4, 0.5, 0.6}},
	}

	err := store.Add(ctx, docs)
	require.NoError(t, err)

	// Wait for indexing
	time.Sleep(1 * time.Second)

	// Delete some documents
	err = store.Delete(ctx, []string{"del1", "del2"}, "")
	require.NoError(t, err)

	// Wait for deletion
	time.Sleep(500 * time.Millisecond)

	// Verify remaining documents
	results, err := store.Search(ctx, []float32{0.3, 0.4, 0.5, 0.6}, vectorstore.SearchOptions{K: 10})
	require.NoError(t, err)

	// Should only find del3/Keep me
	found := false
	for _, r := range results {
		if r.ID == "del3" {
			found = true
		}
		assert.NotEqual(t, "del1", r.ID)
		assert.NotEqual(t, "del2", r.ID)
	}
	assert.True(t, found, "Should find 'del3' document")
}
