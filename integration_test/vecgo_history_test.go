package integration_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/memory"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/hupe1980/agentmesh/vectorstore/vecgo"
	"github.com/stretchr/testify/require"
)

// Force equal record IDs across sessions and repeated writes to the same keys.
type sessionIDs struct{ *vecgo.Store }

func (s sessionIDs) Add(ctx context.Context, docs []vectorstore.Document, opts ...func(*vectorstore.AddOptions)) error {
	for i := range docs {
		docs[i].ID = strconv.Itoa(i + 1)
	}
	return s.Store.Add(ctx, docs, opts...)
}

func TestVecgoHistory(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	e := embedding.NewSimpleEmbedder(32)
	open := func() *vecgo.Store {
		t.Helper()
		s, err := vecgo.Open(ctx, dir, 32)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, s.Close()) })
		return s
	}
	s := open()
	vm := memory.NewVectorMemory(e, memory.WithStore(sessionIDs{s}))
	for _, id := range []string{"A", "B"} {
		require.NoError(t, vm.Store(ctx, id, []message.Message{message.NewHumanMessageFromText("obsolete")}))
		require.NoError(t, vm.Store(ctx, id, []message.Message{
			message.NewHumanMessageFromText(id + " first"),
			message.NewAIMessageFromText(id + " reply"),
			message.NewHumanMessageFromText(id + " last"),
		}))
	}
	require.NoError(t, s.Close())
	s = open()
	vm = memory.NewVectorMemory(e, memory.WithStore(s))
	verify := func(id string) {
		t.Helper()
		got, err := vm.Recall(ctx, id, memory.RecallFilter{K: 2})
		require.NoError(t, err)
		require.Len(t, got, 2)
		require.Equal(t, id+" last", got[0].String())
		require.Equal(t, id+" reply", got[1].String())
		history, err := vm.History(ctx, id, 2, memory.RecallFilter{Query: id + " first", K: 3})
		require.NoError(t, err)
		require.Len(t, history, 3)
		require.Equal(t, id+" first", history[0].String())
		require.Equal(t, id+" reply", history[1].String())
		require.Equal(t, id+" last", history[2].String())
	}
	verify("A")
	verify("B")
	require.NoError(t, vm.Clear(ctx, "A"))
	require.NoError(t, vm.Clear(ctx, "A"))
	verify("B")
	require.NoError(t, s.Close())
	s = open()
	vm = memory.NewVectorMemory(e, memory.WithStore(s))
	verify("B")
	for _, query := range []string{"", "A first"} {
		got, err := vm.Recall(ctx, "A", memory.RecallFilter{Query: query})
		require.NoError(t, err)
		require.Empty(t, got)
	}

	// A foreign marker must fail a short recent read even on an older row.
	bad := vectorstore.Document{ID: "old", Embedding: make([]float32, 32), Metadata: vectorstore.Metadata{
		"_session": "A", "_timestamp": "2020-01-01T00:00:00Z",
	}}
	bad.Embedding[0] = 1
	require.NoError(t, s.Add(ctx, []vectorstore.Document{bad}, func(o *vectorstore.AddOptions) { o.Namespace = "B" }))
	got, err := vm.Recall(ctx, "B", memory.RecallFilter{K: 1})
	require.ErrorIs(t, err, memory.ErrSessionMismatch)
	require.Nil(t, got)
}
