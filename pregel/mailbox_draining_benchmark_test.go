package pregel

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

// mockSlowMessageBus simulates a distributed message bus with network latency.
// This is used to benchmark the performance improvement of parallel draining.
type mockSlowMessageBus struct {
	latency   time.Duration
	mu        sync.Mutex
	mailboxes map[string][]Message[mockMessage]
}

func newMockSlowMessageBus(latency time.Duration) *mockSlowMessageBus {
	return &mockSlowMessageBus{
		latency:   latency,
		mailboxes: make(map[string][]Message[mockMessage]),
	}
}

func (m *mockSlowMessageBus) Send(ctx context.Context, messages []Message[mockMessage]) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, msg := range messages {
		m.mailboxes[msg.To] = append(m.mailboxes[msg.To], msg)
	}
	return nil
}

func (m *mockSlowMessageBus) Receive(ctx context.Context, vertex string) ([]Message[mockMessage], error) {
	// Simulate network latency (e.g., Redis roundtrip on cloud: ~50ms)
	// This is what parallel draining optimizes!
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(m.latency):
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	msgs := m.mailboxes[vertex]
	delete(m.mailboxes, vertex)
	return msgs, nil
}

func (m *mockSlowMessageBus) Clear(ctx context.Context, vertex string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.mailboxes, vertex)
	return nil
}

func (m *mockSlowMessageBus) Close() error {
	return nil
}

// Each root owns one mailbox in the same round. A chain would only
// exercise one worker at a time regardless of the configured pool size.
func benchmarkDrain(b *testing.B, latency time.Duration) {
	for _, n := range []int{10, 50, 100} {
		for _, workers := range []int{1, 8} {
			b.Run(fmt.Sprintf("nodes=%d/workers=%d", n, workers), func(b *testing.B) {
				graph := &mockGraph{nodes: make(map[string]*mockNode)}
				var calls int
				var sent []Message[mockMessage]
				var callMu, msgMu sync.Mutex
				for i := range n {
					name := fmt.Sprintf("node%d", i)
					graph.rootNodes = append(graph.rootNodes, name)
					graph.nodes[name] = &mockNode{name: name, called: &calls, callMu: &callMu, messages: &sent, messagesMu: &msgMu}
				}
				opts := []RuntimeOption[mockState, mockMessage]{WithMaxWorkers[mockState, mockMessage](workers)}
				if latency > 0 {
					opts = append(opts, WithMessageBus[mockState, mockMessage](newMockSlowMessageBus(latency)))
				}
				b.ReportAllocs()
				for b.Loop() {
					rt, err := NewRuntime(graph, opts...)
					if err != nil {
						b.Fatal(err)
					}
					if err = runToCompletion(b.Context(), rt); err != nil {
						b.Fatal(err)
					}
					if rt.Stats().Vertices != int64(n) || rt.Stats().Supersteps != 1 {
						b.Fatal(rt.Stats())
					}
				}
			})
		}
	}
}
func BenchmarkParallelDraining_WithLatency(b *testing.B) { benchmarkDrain(b, time.Millisecond) }
func BenchmarkParallelDraining_InMemory(b *testing.B)    { benchmarkDrain(b, 0) }
