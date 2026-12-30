package event

import (
	"context"
	"sync/atomic"
	"time"
)

type eventBusKey struct{}

// WithBus attaches an event bus to the context.
func WithBus(ctx context.Context, bus *Bus) context.Context {
	return context.WithValue(ctx, eventBusKey{}, bus)
}

// BusFromContext retrieves the event bus from context.
// Returns nil if no event bus is attached.
func BusFromContext(ctx context.Context) *Bus {
	if bus, ok := ctx.Value(eventBusKey{}).(*Bus); ok {
		return bus
	}
	return nil
}

type attemptKey struct{}
type attempt struct {
	runID    string
	sequence uint64
}

var sequence atomic.Uint64

// WithAttempt attaches a process-local invocation number to published events.
// Checkpoint identity and approval tokens are independent of this number.
func WithAttempt(ctx context.Context, runID string) context.Context {
	if BusFromContext(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, attemptKey{}, attempt{runID, sequence.Add(1)})
}

// Publish publishes an event using the event bus from context.
// If no event bus is attached, this is a no-op.
// This is the recommended way to publish events.
func Publish(ctx context.Context, event Event) {
	bus := BusFromContext(ctx)
	if bus == nil {
		return
	}
	if a, ok := ctx.Value(attemptKey{}).(attempt); ok {
		if event.RunID == "" {
			event.RunID = a.runID
		}
		event.Attempt = a.sequence
	}
	// Set timestamp if not already set
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	bus.Publish(ctx, event)
}
