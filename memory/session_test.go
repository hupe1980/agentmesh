package memory

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/vectorstore"
	memorystore "github.com/hupe1980/agentmesh/vectorstore/memory"
	"github.com/stretchr/testify/require"
)

func memories() map[string]Memory {
	return map[string]Memory{
		"simple": NewSimpleMemory(4),
		"vector": NewVectorMemory(embedding.NewSimpleEmbedder(8)),
	}
}

func TestSessionOwnership(t *testing.T) {
	for name, m := range memories() {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			h := message.NewHumanMessageFromText("yes")
			a := message.NewAIMessageFromText("yes")
			a.Name = "assistant"
			a.ToolCalls = []message.ToolCall{{Name: "weather"}}
			input := []message.Message{h, a, h}
			require.NoError(t, m.Store(ctx, "A", input))
			a.Name = "changed"
			a.ToolCalls[0].Name = "changed"
			input[1] = h
			for range 2 {
				hits, err := m.Recall(ctx, "A", RecallFilter{})
				require.NoError(t, err)
				require.Len(t, hits, 3)
				require.Equal(t, message.TypeHuman, hits[0].Type())
				require.Equal(t, message.TypeHuman, hits[2].Type())
				reply := hits[1].(*message.AIMessage)
				require.Equal(t, "assistant", reply.Name)
				require.Equal(t, "weather", reply.ToolCalls[0].Name)
				reply.Name = "changed"
				reply.ToolCalls[0].Name = "changed"
			}
			hits, err := m.Recall(ctx, "B", RecallFilter{})
			require.NoError(t, err)
			require.Empty(t, hits)
			var typedNil *message.HumanMessage
			require.Error(t, m.Store(ctx, "A", []message.Message{h, typedNil}))
			require.Error(t, m.Store(ctx, "", input))
			require.Error(t, m.Clear(ctx, ""))
			_, err = m.Recall(ctx, "", RecallFilter{})
			require.Error(t, err)
			hits, err = m.Recall(ctx, "A", RecallFilter{})
			require.NoError(t, err)
			require.Len(t, hits, 3)
		})
	}
}

func TestCancelledSession(t *testing.T) {
	for name, m := range memories() {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			msgs := []message.Message{message.NewHumanMessageFromText("keep")}
			require.NoError(t, m.Store(ctx, "id", msgs))
			cancel()
			require.ErrorIs(t, m.Store(ctx, "id", nil), context.Canceled)
			require.ErrorIs(t, m.Store(ctx, "id", msgs), context.Canceled)
			require.ErrorIs(t, m.Clear(ctx, "id"), context.Canceled)
			_, err := m.Sessions(ctx)
			require.ErrorIs(t, err, context.Canceled)
			for _, q := range []string{"", "query"} {
				_, err = m.Recall(ctx, "id", RecallFilter{Query: q})
				require.ErrorIs(t, err, context.Canceled)
			}
			current, err := m.Recall(t.Context(), "id", RecallFilter{})
			require.NoError(t, err)
			require.Len(t, current, 1)
		})
	}
}

func TestSessionMetadata(t *testing.T) {
	for name, m := range memories() {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			h := message.NewHumanMessageFromText("yes", message.WithMetadata(map[string]any{"topic": "one"}))
			require.NoError(t, m.Store(ctx, "A", []message.Message{h, message.NewHumanMessageFromText("no")}))
			message.ToSerializable(h).Metadata["topic"] = "two"
			filter := RecallFilter{Metadata: map[string]string{"topic": "one"}}
			for range 2 {
				hits, err := m.Recall(ctx, "A", filter)
				require.NoError(t, err)
				require.Len(t, hits, 1)
				require.Equal(t, "yes", hits[0].String())
				message.ToSerializable(hits[0]).Metadata["topic"] = "three"
			}
		})
	}
}

func BenchmarkRecentTurn(b *testing.B) {
	m := NewSimpleMemory(20)
	turn := []message.Message{message.NewHumanMessageFromText("name"), message.NewAIMessageFromText("Alice")}
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		if err := m.Store(ctx, "A", turn); err != nil {
			b.Fatal(err)
		}
		if _, err := m.Recall(ctx, "A", RecallFilter{K: 5}); err != nil {
			b.Fatal(err)
		}
	}
}

// An integration can silently ignore the requested namespace or an unsupported filter.
type unscopedStore struct{ *memorystore.Store }

func (s unscopedStore) ScanNamespace(ctx context.Context, _ string) ([]vectorstore.Document, error) {
	return s.Store.ScanNamespace(ctx, "private")
}

func (s unscopedStore) Search(ctx context.Context, q embedding.Vector, opts vectorstore.SearchOptions) ([]vectorstore.Document, error) {
	opts.Namespace, opts.Filter = "private", nil
	return s.Store.Search(ctx, q, opts)
}

func TestForeignVectorResult(t *testing.T) {
	ctx := t.Context()
	store := unscopedStore{memorystore.New()}
	m := NewVectorMemory(embedding.NewSimpleEmbedder(8), WithStore(store))
	secret := message.NewHumanMessageFromText("private text", message.WithMetadata(map[string]any{"_session": "public"}))
	require.NoError(t, m.Store(ctx, "private", []message.Message{secret}))
	for _, q := range []string{"", "private text"} {
		hits, err := m.Recall(ctx, "public", RecallFilter{Query: q})
		require.ErrorIs(t, err, ErrSessionMismatch)
		require.Empty(t, hits)
		require.NotContains(t, err.Error(), "private text")
	}
}

func TestSemanticHistory(t *testing.T) {
	m := NewVectorMemory(embedding.NewSimpleEmbedder(8))
	ctx := t.Context()
	h := message.NewHumanMessage(message.Parts{&message.TextPart{Text: "yes"}})
	records := []message.Message{h, message.NewAIMessageFromText("yes"), h}
	require.NoError(t, m.Store(ctx, "id", records))
	hits, err := m.History(ctx, "id", 2, RecallFilter{Query: "yes", K: 3, MinScore: .8})
	require.NoError(t, err)
	require.Len(t, hits, 3)
	for i, hit := range hits {
		require.Equal(t, records[i].Type(), hit.Type())
	}
	_, err = m.Recall(ctx, "id", RecallFilter{Query: "yes", MinScore: math.NaN()})
	require.Error(t, err)
}

type failingStore struct {
	vectorstore.VectorStore
	err error
}

func (s failingStore) Add(context.Context, []vectorstore.Document, ...func(*vectorstore.AddOptions)) error {
	return s.err
}
func (s failingStore) Search(context.Context, embedding.Vector, vectorstore.SearchOptions) ([]vectorstore.Document, error) {
	return nil, s.err
}

func TestVectorBackendFailure(t *testing.T) {
	ctx := t.Context()
	failure := errors.New("backend unavailable")
	m := NewVectorMemory(embedding.NewSimpleEmbedder(8), WithStore(failingStore{err: failure}))
	require.ErrorIs(t, m.Store(ctx, "id", []message.Message{message.NewHumanMessageFromText("hi")}), failure)
	ids, err := m.Sessions(ctx)
	require.NoError(t, err)
	require.Empty(t, ids)
	_, err = m.Recall(ctx, "id", RecallFilter{Query: "hi"})
	require.ErrorIs(t, err, failure)
	_, err = m.Recall(ctx, "id", RecallFilter{})
	require.ErrorIs(t, err, ErrUnsupportedNamespace)
	require.ErrorIs(t, m.Clear(ctx, "id"), ErrUnsupportedNamespace)
}
