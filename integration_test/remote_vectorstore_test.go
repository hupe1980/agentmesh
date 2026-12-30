package integration

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Keep cloud probes independent of existing data, including on shared test indexes.
func checkRemoteNamespaces(t *testing.T, ctx context.Context, store vectorstore.VectorStore, dims int) {
	t.Helper()
	id := uuid.NewString()
	query := make([]float32, dims)
	query[0] = 1
	namespaces := []string{"", "tenant-a", "tenant/b"}
	for _, ns := range namespaces {
		doc := vectorstore.Document{ID: id, Content: "record " + ns, Embedding: query, Metadata: vectorstore.Metadata{"fixture": id}}
		require.NoError(t, store.Add(ctx, []vectorstore.Document{doc}, func(o *vectorstore.AddOptions) { o.Namespace = ns }))
		defer func() { assert.NoError(t, store.Delete(ctx, []string{id}, ns)) }()
	}
	check := func(ns string, deleted bool) {
		t.Helper()
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			hits, err := store.Search(ctx, query, vectorstore.SearchOptions{K: 4, Namespace: ns, Filter: vectorstore.Eq("fixture", id)})
			require.NoError(c, err)
			if deleted {
				require.Empty(c, hits)
				return
			}
			require.Len(c, hits, 1)
			require.Equal(c, id, hits[0].ID)
			require.Equal(c, "record "+ns, hits[0].Content)
		}, 15*time.Second, 500*time.Millisecond)
	}
	for _, ns := range namespaces {
		check(ns, false)
	}
	require.NoError(t, store.Delete(ctx, []string{id}, "tenant-a"))
	for _, ns := range namespaces {
		check(ns, ns == "tenant-a")
	}
}
