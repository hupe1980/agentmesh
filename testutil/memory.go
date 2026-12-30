package testutil

import (
	"context"
	"math"
	"slices"
	"sync"

	"github.com/hupe1980/agentmesh/memory"
	"github.com/hupe1980/agentmesh/message"
)

// MockMemory delegates to SimpleMemory unless overridden by a callback.
type MockMemory struct {
	mu    sync.Mutex
	store *memory.SimpleMemory

	StoreFunc    func(ctx context.Context, sessionID string, messages []message.Message) error
	RecallFunc   func(ctx context.Context, sessionID string, filter memory.RecallFilter) ([]message.Message, error)
	ClearFunc    func(ctx context.Context, sessionID string) error
	SessionsFunc func(ctx context.Context) ([]string, error)
}

// NewMockMemory creates an empty conversation store.
func NewMockMemory() *MockMemory { return &MockMemory{} }

func (m *MockMemory) backend() *memory.SimpleMemory {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.store == nil {
		m.store = memory.NewSimpleMemory(0)
	}
	return m.store
}

// Store persists messages for a session.
func (m *MockMemory) Store(ctx context.Context, sessionID string, messages []message.Message) error {
	if m.StoreFunc != nil {
		return m.StoreFunc(ctx, sessionID, messages)
	}
	return m.backend().Store(ctx, sessionID, messages)
}

// Recall returns copies of matching messages, newest first.
func (m *MockMemory) Recall(ctx context.Context, sessionID string, filter memory.RecallFilter) ([]message.Message, error) {
	if m.RecallFunc != nil {
		return m.RecallFunc(ctx, sessionID, filter)
	}
	return m.backend().Recall(ctx, sessionID, filter)
}

// Clear removes all messages for a session.
func (m *MockMemory) Clear(ctx context.Context, sessionID string) error {
	if m.ClearFunc != nil {
		return m.ClearFunc(ctx, sessionID)
	}
	return m.backend().Clear(ctx, sessionID)
}

// Sessions lists all session IDs.
func (m *MockMemory) Sessions(ctx context.Context) ([]string, error) {
	if m.SessionsFunc != nil {
		return m.SessionsFunc(ctx)
	}
	return m.backend().Sessions(ctx)
}

// GetStoredMessages returns owned copies in insertion order for assertions.
func (m *MockMemory) GetStoredMessages(sessionID string) []message.Message {
	msgs, _ := m.backend().Recall(context.Background(), sessionID, memory.RecallFilter{K: math.MaxInt})
	slices.Reverse(msgs)
	return msgs
}

// MessageCount returns the total number of messages stored for a session.
func (m *MockMemory) MessageCount(sessionID string) int { return len(m.GetStoredMessages(sessionID)) }

// Reset clears all stored messages.
func (m *MockMemory) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.store = nil
}

var _ memory.Memory = (*MockMemory)(nil)
