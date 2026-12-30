package vectorstore_test

import (
	"context"
	"testing"

	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/hupe1980/agentmesh/vectorstore/memory"
	"github.com/stretchr/testify/require"
)

type incompleteBatch struct {
	embedding.Embedder
	size int
}

func (b incompleteBatch) EmbedBatch(context.Context, []string) ([][]float32, error) {
	out := make([][]float32, b.size)
	for i := range out {
		out[i] = []float32{1, 2}
	}
	return out, nil
}

func TestEmbeddingStoreCardinality(t *testing.T) {
	for _, n := range []int{0, 2} {
		s := memory.New()
		dst := vectorstore.NewEmbeddingStore(s, incompleteBatch{embedding.NewSimpleEmbedder(2), n})
		docs := []vectorstore.Document{{Content: "abc"}}
		require.Error(t, dst.AddDocuments(t.Context(), docs))
		require.Empty(t, docs[0].ID)
		require.Error(t, dst.AddTexts(t.Context(), []string{"abc"}, nil))
		got, err := s.ScanNamespace(t.Context(), "")
		require.NoError(t, err)
		require.Empty(t, got)
	}
}
