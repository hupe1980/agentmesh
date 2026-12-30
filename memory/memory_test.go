package memory

import (
	"context"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/message"
	memorystore "github.com/hupe1980/agentmesh/vectorstore/memory"
	"github.com/stretchr/testify/require"
)

func TestVectorMemory_StoreAndRecall(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	embedder := embedding.NewSimpleEmbedder(64)
	mem := NewVectorMemory(embedder)

	messages := []message.Message{
		message.NewHumanMessageFromText("What is the price of Product A?"),
		message.NewAIMessageFromText("Product A costs $100"),
		message.NewHumanMessageFromText("How about Product B?"),
		message.NewAIMessageFromText("Product B costs $200"),
	}

	// Store messages
	err := mem.Store(ctx, "session-1", messages)
	require.NoError(t, err)

	// Recall all messages
	recalled, err := mem.Recall(ctx, "session-1", RecallFilter{K: 10})
	require.NoError(t, err)
	require.Len(t, recalled, 4)
}

func TestVectorMemory_SemanticSearch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	embedder := embedding.NewSimpleEmbedder(128)
	mem := NewVectorMemory(embedder)

	messages := []message.Message{
		message.NewHumanMessageFromText("What is the price of Product A?"),
		message.NewAIMessageFromText("Product A costs $100"),
		message.NewHumanMessageFromText("Tell me about weather forecast"),
		message.NewAIMessageFromText("It will be sunny tomorrow"),
	}

	err := mem.Store(ctx, "session-1", messages)
	require.NoError(t, err)

	// Search for pricing-related messages
	recalled, err := mem.Recall(ctx, "session-1", RecallFilter{
		Query: "product pricing cost",
		K:     2,
	})
	require.NoError(t, err)
	require.Len(t, recalled, 2)
}

func TestVectorMemory_MinScore(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	embedder := embedding.NewSimpleEmbedder(64)
	mem := NewVectorMemory(embedder)

	messages := []message.Message{
		message.NewHumanMessageFromText("Hello"),
		message.NewAIMessageFromText("Hi there!"),
	}

	err := mem.Store(ctx, "session-1", messages)
	require.NoError(t, err)

	// High threshold should return fewer results
	recalled, err := mem.Recall(ctx, "session-1", RecallFilter{
		Query:    "greeting",
		K:        10,
		MinScore: 0.9, // Very high threshold
	})
	require.NoError(t, err)
	// Should return 0-2 messages depending on embedding similarity
	require.LessOrEqual(t, len(recalled), 2)
}

func TestVectorMemory_TypeFilter(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	embedder := embedding.NewSimpleEmbedder(64)
	mem := NewVectorMemory(embedder)

	messages := []message.Message{
		message.NewHumanMessageFromText("Question 1"),
		message.NewAIMessageFromText("Answer 1"),
		message.NewHumanMessageFromText("Question 2"),
		message.NewAIMessageFromText("Answer 2"),
	}

	err := mem.Store(ctx, "session-1", messages)
	require.NoError(t, err)

	// Recall only AI messages
	recalled, err := mem.Recall(ctx, "session-1", RecallFilter{
		Types: []message.Type{message.TypeAI},
		K:     10,
	})
	require.NoError(t, err)
	require.Len(t, recalled, 2)
	for _, msg := range recalled {
		require.Equal(t, message.TypeAI, msg.Type())
	}
}

func TestVectorMemory_TimeFilter(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	embedder := embedding.NewSimpleEmbedder(64)
	mem := NewVectorMemory(embedder)

	// Store first batch
	messages1 := []message.Message{
		message.NewHumanMessageFromText("Old message"),
	}
	err := mem.Store(ctx, "session-1", messages1)
	require.NoError(t, err)

	time.Sleep(10 * time.Millisecond)
	cutoff := time.Now()
	time.Sleep(10 * time.Millisecond)

	// Store second batch
	messages2 := []message.Message{
		message.NewHumanMessageFromText("New message"),
	}
	err = mem.Store(ctx, "session-1", messages2)
	require.NoError(t, err)

	// Recall only messages after cutoff
	recalled, err := mem.Recall(ctx, "session-1", RecallFilter{
		After: &cutoff,
		K:     10,
	})
	require.NoError(t, err)
	require.Len(t, recalled, 1)
}

func TestVectorMemory_Clear(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	embedder := embedding.NewSimpleEmbedder(64)
	mem := NewVectorMemory(embedder)

	messages := []message.Message{
		message.NewHumanMessageFromText("Test message"),
	}

	err := mem.Store(ctx, "session-1", messages)
	require.NoError(t, err)

	// Clear session
	err = mem.Clear(ctx, "session-1")
	require.NoError(t, err)

	// Should return no messages
	recalled, err := mem.Recall(ctx, "session-1", RecallFilter{K: 10})
	require.NoError(t, err)
	require.Empty(t, recalled)
}

func TestVectorMemory_MultipleSessions(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	embedder := embedding.NewSimpleEmbedder(64)
	mem := NewVectorMemory(embedder)

	// Store in session 1
	err := mem.Store(ctx, "session-1", []message.Message{
		message.NewHumanMessageFromText("Session 1 message"),
	})
	require.NoError(t, err)

	// Store in session 2
	err = mem.Store(ctx, "session-2", []message.Message{
		message.NewHumanMessageFromText("Session 2 message"),
	})
	require.NoError(t, err)

	// Recall from session 1
	recalled1, err := mem.Recall(ctx, "session-1", RecallFilter{K: 10})
	require.NoError(t, err)
	require.Len(t, recalled1, 1)

	// Recall from session 2
	recalled2, err := mem.Recall(ctx, "session-2", RecallFilter{K: 10})
	require.NoError(t, err)
	require.Len(t, recalled2, 1)

	// Get all sessions
	sessions, err := mem.Sessions(ctx)
	require.NoError(t, err)
	require.Len(t, sessions, 2)
}

func TestSimpleMemory_StoreAndRecall(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	mem := NewSimpleMemory(100)

	messages := []message.Message{
		message.NewHumanMessageFromText("Message 1"),
		message.NewAIMessageFromText("Response 1"),
	}

	err := mem.Store(ctx, "session-1", messages)
	require.NoError(t, err)

	recalled, err := mem.Recall(ctx, "session-1", RecallFilter{K: 10})
	require.NoError(t, err)
	require.Len(t, recalled, 2)
}

func TestSimpleMemory_MaxSize(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	mem := NewSimpleMemory(2) // Limit to 2 messages

	// Store 4 messages
	messages := []message.Message{
		message.NewHumanMessageFromText("Message 1"),
		message.NewAIMessageFromText("Message 2"),
		message.NewHumanMessageFromText("Message 3"),
		message.NewAIMessageFromText("Message 4"),
	}

	err := mem.Store(ctx, "session-1", messages)
	require.NoError(t, err)

	// Should only retain last 2
	recalled, err := mem.Recall(ctx, "session-1", RecallFilter{K: 10})
	require.NoError(t, err)
	require.Len(t, recalled, 2)
}

func TestSimpleMemory_MostRecentFirst(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	mem := NewSimpleMemory(0) // Unlimited

	messages := []message.Message{
		message.NewHumanMessageFromText("First"),
		message.NewHumanMessageFromText("Second"),
		message.NewHumanMessageFromText("Third"),
	}

	err := mem.Store(ctx, "session-1", messages)
	require.NoError(t, err)

	recalled, err := mem.Recall(ctx, "session-1", RecallFilter{K: 2})
	require.NoError(t, err)
	require.Len(t, recalled, 2)

	// Should get most recent first
	parts := recalled[0].Parts()
	require.Len(t, parts, 1)
	textPart := parts[0].(message.TextPart)
	require.Equal(t, "Third", textPart.Text)
}

func TestSimpleEmbedder_Dimensions(t *testing.T) {
	t.Parallel()

	embedder := embedding.NewSimpleEmbedder(256)
	require.Equal(t, 256, embedder.Dimensions())
}

func TestSimpleEmbedder_Embed(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	embedder := embedding.NewSimpleEmbedder(128)

	embedding, err := embedder.Embed(ctx, "test text")
	require.NoError(t, err)
	require.Len(t, embedding, 128)

	// Embeddings should be deterministic
	embedding2, err := embedder.Embed(ctx, "test text")
	require.NoError(t, err)
	require.Equal(t, embedding, embedding2)
}

func TestSimpleEmbedder_EmbedBatch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	embedder := embedding.NewSimpleEmbedder(64)

	texts := []string{"text 1", "text 2", "text 3"}
	embeddings, err := embedder.EmbedBatch(ctx, texts)
	require.NoError(t, err)
	require.Len(t, embeddings, 3)
	for _, emb := range embeddings {
		require.Len(t, emb, 64)
	}
}

func TestCosineSimilarity(t *testing.T) {
	t.Parallel()

	// Identical vectors should have similarity of 1.0
	a := []float32{1, 0, 0}
	b := []float32{1, 0, 0}
	sim := embedding.CosineSimilarity(a, b)
	require.InDelta(t, 1.0, sim, 0.001)

	// Orthogonal vectors should have similarity of 0.0
	c := []float32{1, 0, 0}
	d := []float32{0, 1, 0}
	sim2 := embedding.CosineSimilarity(c, d)
	require.InDelta(t, 0.0, sim2, 0.001)

	// Opposite vectors should have similarity of -1.0
	e := []float32{1, 0, 0}
	f := []float32{-1, 0, 0}
	sim3 := embedding.CosineSimilarity(e, f)
	require.InDelta(t, -1.0, sim3, 0.001)
}

func TestRecallFilter_Normalize(t *testing.T) {
	t.Parallel()

	// Test default K
	filter := RecallFilter{}
	filter.Normalize()
	require.Equal(t, DefaultK, filter.K)

	// Test negative min score
	filter2 := RecallFilter{MinScore: -0.5}
	filter2.Normalize()
	require.Equal(t, 0.0, filter2.MinScore)

	// Test min score > 1
	filter3 := RecallFilter{MinScore: 1.5}
	filter3.Normalize()
	require.Equal(t, 1.0, filter3.MinScore)
}

func TestVectorMemory_MessageOrderPreserved(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	embedder := embedding.NewSimpleEmbedder(64)
	mem := NewVectorMemory(embedder)

	// Store a conversation as a single batch
	messages := []message.Message{
		message.NewHumanMessageFromText("Message 1: Hello"),
		message.NewAIMessageFromText("Message 2: Hi there"),
		message.NewHumanMessageFromText("Message 3: How are you?"),
		message.NewAIMessageFromText("Message 4: I'm fine"),
	}

	err := mem.Store(ctx, "session-1", messages)
	require.NoError(t, err)

	// Recall with no query (timestamp-based order, descending)
	recalled, err := mem.Recall(ctx, "session-1", RecallFilter{K: 10})
	require.NoError(t, err)
	require.Len(t, recalled, 4)

	// Should be in reverse chronological order (most recent first)
	// Message 4 (most recent) should be first, Message 1 (oldest) should be last
	require.Contains(t, recalled[0].String(), "Message 4", "most recent message should be first")
	require.Contains(t, recalled[1].String(), "Message 3")
	require.Contains(t, recalled[2].String(), "Message 2")
	require.Contains(t, recalled[3].String(), "Message 1", "oldest message should be last")
}

func TestVectorMemory_MultipleBatchesOrderPreserved(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	embedder := embedding.NewSimpleEmbedder(64)
	mem := NewVectorMemory(embedder)

	// Store first batch
	batch1 := []message.Message{
		message.NewHumanMessageFromText("Batch1-Msg1: First question"),
		message.NewAIMessageFromText("Batch1-Msg2: First answer"),
	}
	err := mem.Store(ctx, "session-1", batch1)
	require.NoError(t, err)

	// Small delay to ensure different base timestamps
	time.Sleep(time.Millisecond)

	// Store second batch
	batch2 := []message.Message{
		message.NewHumanMessageFromText("Batch2-Msg1: Second question"),
		message.NewAIMessageFromText("Batch2-Msg2: Second answer"),
	}
	err = mem.Store(ctx, "session-1", batch2)
	require.NoError(t, err)

	// Recall all (timestamp descending)
	recalled, err := mem.Recall(ctx, "session-1", RecallFilter{K: 10})
	require.NoError(t, err)
	require.Len(t, recalled, 4)

	// Should be: Batch2-Msg2, Batch2-Msg1, Batch1-Msg2, Batch1-Msg1
	require.Contains(t, recalled[0].String(), "Batch2-Msg2", "batch 2 msg 2 should be first")
	require.Contains(t, recalled[1].String(), "Batch2-Msg1", "batch 2 msg 1 should be second")
	require.Contains(t, recalled[2].String(), "Batch1-Msg2", "batch 1 msg 2 should be third")
	require.Contains(t, recalled[3].String(), "Batch1-Msg1", "batch 1 msg 1 should be last")
}

func TestVectorMemory_WithCustomStore(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	embedder := embedding.NewSimpleEmbedder(64)

	// Create a custom in-memory store
	store := memorystore.New()
	defer store.Close()

	// Create VectorMemory with custom store
	mem := NewVectorMemory(embedder, WithStore(store))

	// Store messages
	messages := []message.Message{
		message.NewHumanMessageFromText("Hello from custom store"),
		message.NewAIMessageFromText("Hi there!"),
	}
	err := mem.Store(ctx, "session-custom", messages)
	require.NoError(t, err)

	// Recall messages
	recalled, err := mem.Recall(ctx, "session-custom", RecallFilter{K: 10})
	require.NoError(t, err)
	require.Len(t, recalled, 2)

	// Sessions should track the session
	sessions, err := mem.Sessions(ctx)
	require.NoError(t, err)
	require.Contains(t, sessions, "session-custom")
}

func TestVectorMemory_Close(t *testing.T) {
	t.Parallel()

	embedder := embedding.NewSimpleEmbedder(64)

	// Test with owned store (should close)
	mem1 := NewVectorMemory(embedder)
	require.NoError(t, mem1.Close())

	// Test with external store (should not close)
	store := memorystore.New()
	mem2 := NewVectorMemory(embedder, WithStore(store))
	require.NoError(t, mem2.Close())
	// Store should still be usable after mem2.Close()
	require.NoError(t, store.Close())
}

func TestRecallCompleteSession(t *testing.T) {
	ctx := t.Context()
	vm := NewVectorMemory(embedding.NewSimpleEmbedder(8))
	history := make([]message.Message, 10001)
	for i := range history {
		history[i] = message.NewHumanMessageFromText("old")
	}
	last := message.NewAIMessageFromText("new", message.WithMetadata(map[string]any{"source": "test"}))
	last.ToolCalls = []message.ToolCall{{ID: "id", Name: "weather", Arguments: "{}"}}
	history[len(history)-1] = last
	require.NoError(t, vm.Store(ctx, "large", history))
	require.NoError(t, vm.Store(ctx, "other", history[:1]))
	for _, filter := range []RecallFilter{{K: 1}, {K: 1, Metadata: map[string]string{"source": "test"}}} {
		got, err := vm.Recall(ctx, "large", filter)
		require.NoError(t, err)
		require.Len(t, got, 1)
		require.Equal(t, last.ToolCalls, got[0].(*message.AIMessage).ToolCalls)
	}
	require.NoError(t, vm.Clear(ctx, "large"))
	got, err := vm.Recall(ctx, "large", RecallFilter{})
	require.NoError(t, err)
	require.Empty(t, got)
	got, err = vm.Recall(ctx, "other", RecallFilter{})
	require.NoError(t, err)
	require.Len(t, got, 1)
}
