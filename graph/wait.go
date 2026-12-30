package graph

import (
	"errors"
	"time"
)

// WaitError reports a confirmed scheduled frontier. Arrange a host wake-up
// at Until and call Resume under the usual job guard. Early calls return
// the same wait. The library does not run a background timer.
type WaitError struct{ Until time.Time }

func (e *WaitError) Error() string { return "graph: waiting until " + e.Until.Format(time.RFC3339Nano) }

// WithClock sets the trusted clock used to check scheduled deadlines.
// The default is time.Now. Use a concurrency-safe clock in shared workflows.
func (b *Builder) WithClock(now func() time.Time) *Builder { b.now = now; return b }

func (c CheckpointConfig) wait(at time.Time) error {
	if at.IsZero() {
		return nil
	}
	now := c.now
	if now == nil {
		now = time.Now
	}
	if now().Before(at) {
		return &WaitError{Until: at}
	}
	return nil
}

// The deadline applies to the whole next frontier. A parallel sibling or
// after-review would make the meaning of this transition ambiguous.
func (a *pregelGraphAdapter) schedule(next []string) error {
	for _, name := range a.frontier {
		at := a.slots[name].waitUntil
		if at.IsZero() {
			continue
		}
		if a.cfg.Checkpoint.Checkpointer == nil {
			return errors.New("graph: wait requires checkpoint storage")
		}
		if len(a.frontier) != 1 || len(next) == 0 || a.claimed != nil || a.cfg.Interrupt.After[name] != nil {
			return errors.New("graph: wait requires a single scheduling node without a reviewed dispatch or after-review")
		}
		a.waitUntil = at
	}
	return nil
}
