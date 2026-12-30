package pregel

import (
	"context"
	"fmt"

	"sync"
	"time"
)

// MessageBus delivers and drains vertex mailboxes. The runtime tracks active
// vertices separately. A backend can report an error after partial delivery.
type MessageBus[M any] interface {
	// Send delivers messages to target vertices with backpressure.
	// NEVER drops messages silently - either succeeds, blocks, or returns error.
	// Blocks when mailbox is full until space is available or context is cancelled.
	// Returns context error if cancelled/timed out during blocking.
	// Implementations must be thread-safe and support concurrent sends.
	Send(ctx context.Context, messages []Message[M]) error

	// Receive retrieves and removes all messages for the given vertex.
	// Returns nil if no messages are pending.
	// Implementations must be thread-safe.
	Receive(ctx context.Context, vertex string) ([]Message[M], error)

	// Clear removes all messages for the given vertex without returning them.
	// Used during cleanup or error recovery.
	Clear(ctx context.Context, vertex string) error

	// Close releases resources held by the message store.
	// After Close is called, Send and Receive operations may fail.
	Close() error
}

// InMemoryMessageBus allocates storage only for active destinations.
// A full queue creates one notification shared by all blocked senders.
type InMemoryMessageBus[M any] struct {
	mu          sync.Mutex
	queues      map[string]*mailbox[M]
	maxSize     int
	sendTimeout time.Duration
	combiner    Combiner[M]
	closed      bool
}
type mailbox[M any] struct {
	messages []Message[M]
	space    chan struct{}
}

// NewInMemoryMessageBus creates bounded mailboxes on demand.
func NewInMemoryMessageBus[M any](maxSize int, sendTimeout time.Duration, combiner Combiner[M]) *InMemoryMessageBus[M] {
	if maxSize <= 0 {
		maxSize = DefaultMaxMailboxSize
	}
	if sendTimeout <= 0 {
		sendTimeout = DefaultSendTimeout
	}
	return &InMemoryMessageBus[M]{queues: make(map[string]*mailbox[M]), maxSize: maxSize, sendTimeout: sendTimeout, combiner: combiner}
}

// Send delivers messages in order and waits for space within the configured timeout.
func (b *InMemoryMessageBus[M]) Send(ctx context.Context, msgs []Message[M]) error {
	for _, m := range msgs {
		if m.To == "" {
			continue
		}
		if err := b.send(ctx, m); err != nil {
			return err
		}
	}
	return ctx.Err()
}
func (b *InMemoryMessageBus[M]) send(ctx context.Context, m Message[M]) error {
	var deadline <-chan time.Time
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		wait, err := b.offer(m)
		if wait == nil {
			return err
		}
		if _, ok := ctx.Deadline(); !ok && deadline == nil {
			timer := time.NewTimer(b.sendTimeout)
			defer timer.Stop()
			deadline = timer.C
		}
		select {
		case <-wait:
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline:
			return fmt.Errorf("failed to send message to %q: timeout after %v: %w", m.To, b.sendTimeout, ErrMailboxFull)
		}
	}
}
func (b *InMemoryMessageBus[M]) offer(m Message[M]) (<-chan struct{}, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.offerLocked(m)
}

// deliverBatch reserves capacity for every local destination before adding
// any mail. The next frontier cannot drain a queue until this call returns.
func (b *InMemoryMessageBus[M]) deliverBatch(ctx context.Context, msgs []Message[M], counts map[string]int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if b.closed {
		return ErrMessageBusClosed
	}
	if b.combiner == nil {
		for dest, count := range counts {
			available := b.maxSize
			if q := b.queues[dest]; q != nil {
				available -= len(q.messages)
			}
			if count > available {
				return fmt.Errorf("%w: %q has room for %d of %d messages", ErrMailboxFull, dest, available, count)
			}
		}
	}
	for _, m := range msgs {
		if m.To != "" {
			if _, err := b.offerLocked(m); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *InMemoryMessageBus[M]) offerLocked(m Message[M]) (<-chan struct{}, error) {
	if b.closed {
		return nil, ErrMessageBusClosed
	}
	q := b.queues[m.To]
	if q == nil {
		q = &mailbox[M]{}
		b.queues[m.To] = q
	}
	n := len(q.messages)
	switch {
	case b.combiner != nil && n > 0 && n >= b.maxSize*3/4:
		q.messages[n-1] = b.combiner(q.messages[n-1], m)
	case n < b.maxSize:
		q.messages = append(q.messages, m)
	default:
		if q.space == nil {
			q.space = make(chan struct{})
		}
		return q.space, nil
	}
	return nil, nil
}

// Receive drains a mailbox and releases waiting senders.
func (b *InMemoryMessageBus[M]) Receive(ctx context.Context, vertex string) ([]Message[M], error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrMessageBusClosed
	}
	q := b.queues[vertex]
	if q == nil {
		return nil, nil
	}
	delete(b.queues, vertex)
	if q.space != nil {
		close(q.space)
	}
	return q.messages, nil
}

// Clear discards all queued messages for a destination.
func (b *InMemoryMessageBus[M]) Clear(ctx context.Context, vertex string) error {
	_, err := b.Receive(ctx, vertex)
	return err
}

// Close releases mailboxes and wakes blocked senders.
func (b *InMemoryMessageBus[M]) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for _, q := range b.queues {
		if q.space != nil {
			close(q.space)
		}
	}
	clear(b.queues)
	return nil
}

// MessageStoreStats describes the currently queued messages.
type MessageStoreStats struct {
	// TotalMessages is the total number of messages currently queued
	TotalMessages int

	// VerticesWithMessages is the number of vertices with pending messages
	VerticesWithMessages int

	// LargestMailbox is the maximum number of messages in any single mailbox
	LargestMailbox int
}

// Stats reads queue sizes under the same lock as delivery.
func (b *InMemoryMessageBus[M]) Stats(ctx context.Context) MessageStoreStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	var stats MessageStoreStats
	for _, q := range b.queues {
		if ctx.Err() != nil {
			break
		}
		n := len(q.messages)
		stats.TotalMessages += n
		stats.VerticesWithMessages++
		stats.LargestMailbox = max(stats.LargestMailbox, n)
	}
	return stats
}
