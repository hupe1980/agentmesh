package memory

import (
	"context"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/hupe1980/agentmesh/internal/validate"
	"github.com/hupe1980/agentmesh/message"
)

// SimpleMemory implements basic FIFO message storage without semantic search.
// It's useful for simple conversation history without embedding overhead.
type SimpleMemory struct {
	store   map[string][]entry
	maxSize int // Maximum messages per session (0 = unlimited)
	mu      sync.RWMutex
}

type entry struct {
	msg       message.Message
	kind      message.Type
	timestamp time.Time
	metadata  map[string]any
}

// NewSimpleMemory creates a new simple memory store.
// maxSize limits the number of messages per session (0 for unlimited).
func NewSimpleMemory(maxSize int) *SimpleMemory {
	return &SimpleMemory{
		store:   make(map[string][]entry),
		maxSize: maxSize,
	}
}

// Store persists messages without embeddings.
func (sm *SimpleMemory) Store(ctx context.Context, sessionID string, messages []message.Message) error {
	if err := checkSession(ctx, sessionID); err != nil {
		return err
	}
	if len(messages) == 0 {
		return nil
	}

	for _, msg := range messages {
		if err := validate.NotNil(msg, "message"); err != nil {
			return err
		}
	}
	if sm.maxSize > 0 && len(messages) > sm.maxSize {
		messages = messages[len(messages)-sm.maxSize:]
	}
	entries := make([]entry, len(messages))
	now := time.Now()
	for i, msg := range messages {
		if err := ctx.Err(); err != nil {
			return err
		}
		owned := msg.Clone()
		entries[i] = entry{
			msg:       owned,
			kind:      owned.Type(),
			timestamp: now,
			metadata:  message.ToSerializable(owned).Metadata,
		}
	}

	sm.mu.Lock()
	defer sm.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if sm.store[sessionID] == nil || len(entries) == sm.maxSize {
		sm.store[sessionID] = entries
		return nil
	}
	sm.store[sessionID] = append(sm.store[sessionID], entries...)

	// Apply size limit (FIFO)
	if sm.maxSize > 0 && len(sm.store[sessionID]) > sm.maxSize {
		excess := len(sm.store[sessionID]) - sm.maxSize
		clear(sm.store[sessionID][:excess])
		sm.store[sessionID] = sm.store[sessionID][excess:]
	}

	return nil
}

// Recall retrieves messages based on filters (without semantic search).
func (sm *SimpleMemory) Recall(ctx context.Context, sessionID string, filter RecallFilter) ([]message.Message, error) {
	if err := checkSession(ctx, sessionID); err != nil {
		return nil, err
	}
	filter.Normalize()

	sm.mu.RLock()
	entries := sm.store[sessionID]

	// Filter entries
	results := make([]message.Message, 0, min(filter.K, len(entries)))
	for i := len(entries) - 1; i >= 0 && len(results) < filter.K; i-- {
		if err := ctx.Err(); err != nil {
			sm.mu.RUnlock()
			return nil, err
		}
		item := &entries[i]
		// Apply type filter
		if len(filter.Types) > 0 && !slices.Contains(filter.Types, item.kind) {
			continue
		}

		// Apply time filters
		if filter.After != nil && item.timestamp.Before(*filter.After) {
			continue
		}
		if filter.Before != nil && item.timestamp.After(*filter.Before) {
			continue
		}

		// Apply metadata filters
		if len(filter.Metadata) > 0 && !matchesMetadata(item.metadata, filter.Metadata) {
			continue
		}

		results = append(results, item.msg)
	}
	sm.mu.RUnlock()
	for i, m := range results {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		results[i] = m.Clone()
	}
	return results, nil
}

// Clear removes all messages for a session.
func (sm *SimpleMemory) Clear(ctx context.Context, sessionID string) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if err := checkSession(ctx, sessionID); err != nil {
		return err
	}
	delete(sm.store, sessionID)
	return nil
}

// Sessions returns all session IDs.
func (sm *SimpleMemory) Sessions(ctx context.Context) ([]string, error) {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	sessions := make([]string, 0, len(sm.store))
	for sessionID := range sm.store {
		sessions = append(sessions, sessionID)
	}
	sort.Strings(sessions)
	return sessions, nil
}

func matchesMetadata(meta map[string]any, filter map[string]string) bool {
	for key, value := range filter {
		if v, ok := meta[key]; !ok || v != value {
			return false
		}
	}
	return true
}
