package memory

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/vectorstore"
	memorystore "github.com/hupe1980/agentmesh/vectorstore/memory"
	"github.com/stretchr/testify/require"
)

// Use the same records through a non-native backend to exercise the exhaustive path.
type exhaustiveStore struct{ *memorystore.Store }

func TestRecentWindow(t *testing.T) {
	ctx := t.Context()
	store := memorystore.New()
	e := embedding.NewSimpleEmbedder(8)
	vm := NewVectorMemory(e, WithStore(store))
	oracle := NewVectorMemory(e, WithStore(exhaustiveStore{store}))
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	input := make([]message.Message, 75)
	for i := range input {
		input[i] = message.NewHumanMessageFromText(fmt.Sprint(i))
	}
	input[1] = message.NewAIMessageFromText("old", message.WithMetadata(map[string]any{"topic": "rare"}))
	require.NoError(t, vm.Store(ctx, "A", input))
	docs, err := store.ScanNamespace(ctx, "A")
	require.NoError(t, err)
	require.NoError(t, store.ClearNamespace(ctx, "A"))
	slices.SortFunc(docs, func(a, b vectorstore.Document) int { return a.Timestamp.Compare(b.Timestamp) })
	for i := range docs {
		// Choose deterministic IDs and ties, deliberately reverse the
		// provider timestamp relative to the stored message timestamp.
		docs[i].ID = fmt.Sprintf("%02d", i)
		docs[i].Timestamp = start.Add(-time.Duration(i) * time.Minute)
		docs[i].Metadata[metaKeyTimestamp] = start.Add(time.Duration(i/3) * time.Nanosecond).Format(time.RFC3339Nano)
		docs[i].Embedding = []float32{1, 1}
	}
	add := func(o *vectorstore.AddOptions) { o.Namespace = "A" }
	require.NoError(t, store.Add(ctx, docs, add))
	for _, k := range []int{1, 2, 3, 5, 10, 37, 74, 75, 100} {
		filter := RecallFilter{K: k}
		want, err := oracle.Recall(ctx, "A", filter)
		require.NoError(t, err)
		got, err := vm.Recall(ctx, "A", filter)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	hits, err := store.RecentMessages(ctx, "A", 2)
	require.NoError(t, err)
	require.Len(t, hits, 2)
	require.Equal(t, "74", hits[0].ID)
	require.Equal(t, "73", hits[1].ID)
	require.Nil(t, hits[0].Embedding)
	hits[0].Metadata[metaKeySession] = "changed"
	before := start.Add(time.Nanosecond)
	after := start.Add(20 * time.Nanosecond)
	for _, filter := range []RecallFilter{
		{K: 1, Types: []message.Type{message.TypeAI}},
		{K: 1, Metadata: map[string]string{"topic": "rare"}},
		{K: 1, Before: &before},
		{K: 30, After: &after},
	} {
		got, err := vm.Recall(ctx, "A", filter)
		require.NoError(t, err)
		require.NotEmpty(t, got)
		want, err := oracle.Recall(ctx, "A", filter)
		require.NoError(t, err)
		require.Equal(t, want, got)
		if len(filter.Types) > 0 || len(filter.Metadata) > 0 {
			require.Equal(t, "old", got[0].String())
		}
	}
	for _, tc := range []struct {
		field string
		bad   any
	}{
		{metaKeySession, "secret"}, {metaKeySession, nil}, {metaKeySession, []string{"secret"}},
		{metaKeyTimestamp, "secret"}, {metaKeyTimestamp, nil},
	} {
		old := docs[0].Metadata[tc.field]
		docs[0].Metadata[tc.field] = tc.bad
		require.NoError(t, store.Add(ctx, docs[:1], add))
		got, err := vm.Recall(ctx, "A", RecallFilter{K: 5})
		require.Error(t, err)
		require.Nil(t, got)
		require.NotContains(t, err.Error(), "secret")
		if tc.field == metaKeySession {
			require.ErrorIs(t, err, ErrSessionMismatch)
		}
		docs[0].Metadata[tc.field] = old
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = store.RecentMessages(cancelled, "A", 5)
	require.ErrorIs(t, err, context.Canceled)
}

func TestRecentWindowConcurrent(t *testing.T) {
	vm := NewVectorMemory(embedding.NewSimpleEmbedder(8))
	ctx := t.Context()
	require.NoError(t, vm.Store(ctx, "A", []message.Message{message.NewAIMessageFromText("private")}))
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 25 {
				msgs, err := vm.Recall(ctx, "A", RecallFilter{K: 1})
				if err != nil || len(msgs) != 1 || msgs[0].String() != "private" {
					t.Errorf("recent: %v, %v", msgs, err)
					return
				}
				msgs[0].(*message.AIMessage).Name = "changed"
			}
		})
	}
	for range 20 {
		require.NoError(t, vm.Store(ctx, "A", []message.Message{message.NewAIMessageFromText("private")}))
	}
	wg.Wait()
}

func TestEmptyVectorMemory(t *testing.T) {
	vm := NewVectorMemory(embedding.NewSimpleEmbedder(8))
	ctx := t.Context()
	err := vm.Store(ctx, "A", []message.Message{message.NewHumanMessageFromText("valid"), message.NewHumanMessageFromText("")})
	require.ErrorIs(t, err, memorystore.ErrInvalidInput)
	got, err := vm.Recall(ctx, "A", RecallFilter{})
	require.NoError(t, err)
	require.Empty(t, got)
	sessions, err := vm.Sessions(ctx)
	require.NoError(t, err)
	require.Empty(t, sessions)
}

func BenchmarkRecentFive(b *testing.B) {
	for _, n := range []int{100, 1000, 10000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			ctx := b.Context()
			vm := NewVectorMemory(embedding.NewSimpleEmbedder(32))
			defer vm.Close()
			m := make([]message.Message, n)
			for i := range m {
				m[i] = message.NewHumanMessageFromText(fmt.Sprintf("test-message-%d", i))
			}
			if err := vm.Store(ctx, "alpha", m); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				got, err := vm.Recall(ctx, "alpha", RecallFilter{K: 5})
				if err != nil || len(got) != 5 || got[0].String() != m[n-1].String() {
					b.Fatal(err)
				}
			}
		})
	}
}
