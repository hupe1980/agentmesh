package integration_test

import (
	"context"
	"math"
	"testing"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/retrieval"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/vectorstore"
	store "github.com/hupe1980/agentmesh/vectorstore/memory"
	"github.com/stretchr/testify/require"
)

type evidenceEmbedding struct {
	embedding.Embedder
	v []float32
}

func (e evidenceEmbedding) Embed(context.Context, string) (embedding.Vector, error) {
	return e.v, nil
}

func TestStrictVectorEvidence(t *testing.T) {
	ctx := t.Context()
	s := store.New()
	require.NoError(t, s.Add(ctx, []vectorstore.Document{{ID: "private-id", Content: "private-text", Embedding: []float32{1, 0}}}))
	for name, e := range map[string]embedding.Embedder{
		"empty question": embedding.NewSimpleEmbedder(2),
		"wrong width":    embedding.NewSimpleEmbedder(3),
		"empty":          evidenceEmbedding{}, "zero": evidenceEmbedding{v: []float32{0, 0}},
		"infinite":   evidenceEmbedding{v: []float32{0, float32(math.Inf(1))}},
		"nan":        evidenceEmbedding{v: []float32{float32(math.NaN()), 1}},
		"orthogonal": evidenceEmbedding{v: []float32{0, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			rec := testutil.NewConversationRecorder()
			mdl := testutil.NewModelBuilder().WithRecorder(rec).WithResponse("result").Build()
			rag, err := agent.NewRAG(mdl, retrieval.NewVectorStoreRetriever(s, e))
			require.NoError(t, err)
			question := "question"
			if name == "empty question" {
				question = ""
			}
			got, err := agent.AnswerWithSources(ctx, rag, []message.Message{message.NewHumanMessageFromText(question)})
			if name == "orthogonal" {
				require.NoError(t, err)
				require.Equal(t, 1, rec.RequestCount())
				require.Equal(t, []agent.Source{{Number: 1, Rank: 1, ID: "private-id"}}, got.Sources)
				return
			}
			require.ErrorIs(t, err, store.ErrInvalidInput)
			require.NotContains(t, err.Error(), "private")
			require.Zero(t, got)
			require.Zero(t, rec.RequestCount())
		})
	}
}
