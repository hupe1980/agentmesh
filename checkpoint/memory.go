package checkpoint

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	snap "github.com/hupe1980/agentmesh/internal/snapshot"
	"github.com/hupe1980/agentmesh/message"
	"slices"
	"sync"
)

// InMemoryCheckpointer implements Checkpointer using an in-memory store.
// This is useful for testing and development. Data is lost when the process exits.
//
// Thread-safe for concurrent access.
type InMemoryCheckpointer struct {
	mu          sync.RWMutex
	checkpoints map[string][]*Checkpoint // runID -> checkpoints (sorted by superstep)
	signingKey  []byte                   // Optional HMAC signing key for checkpoint integrity
}

// InMemoryCheckpointerOption is a functional option for configuring InMemoryCheckpointer.
type InMemoryCheckpointerOption func(*InMemoryCheckpointer)

// WithSigning configures the checkpointer to sign checkpoints on save and verify signatures on load.
// The signing key should be a secure random value (at least 32 bytes recommended).
//
// Example:
//
//	signingKey := []byte("your-secure-signing-key-at-least-32-bytes-long")
//	checkpointer := checkpoint.NewInMemoryCheckpointer(checkpoint.WithSigning(signingKey))
func WithSigning(key []byte) InMemoryCheckpointerOption {
	return func(c *InMemoryCheckpointer) {
		c.signingKey = append([]byte(nil), key...)
	}
}

// NewInMemoryCheckpointer creates a new in-memory checkpointer.
//
// Example:
//
//	checkpointer := checkpoint.NewInMemoryCheckpointer()
//	builder.WithWorkflow("test", 1).WithCheckpointer(checkpointer, "test-run")
//
// With signing enabled:
//
//	signingKey := []byte("your-secure-signing-key")
//	checkpointer := checkpoint.NewInMemoryCheckpointer(checkpoint.WithSigning(signingKey))
func NewInMemoryCheckpointer(opts ...InMemoryCheckpointerOption) *InMemoryCheckpointer {
	c := &InMemoryCheckpointer{
		checkpoints: make(map[string][]*Checkpoint),
	}

	for _, opt := range opts {
		opt(c)
	}

	return c
}

// Save persists a checkpoint to memory
func (m *InMemoryCheckpointer) Save(ctx context.Context, checkpoint *Checkpoint) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := checkpoint.ValidateIdentity(); err != nil {
		return err
	}

	// Enforce the same serializability contract as persistent stores, including cycle checks.
	if _, err := json.Marshal(checkpoint); err != nil {
		return fmt.Errorf("encode snapshot: %w", err)
	}
	cp := copyCheckpoint(checkpoint)

	// Sign the checkpoint if signing key is configured
	if len(m.signingKey) > 0 {
		signature, err := SignCheckpoint(cp, m.signingKey)
		if err != nil {
			return fmt.Errorf("failed to sign checkpoint: %w", err)
		}
		cp.Signature = signature
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	// Keep ascending order so normal saves append without shifting history.
	history := m.checkpoints[cp.RunID]
	if len(history) == 0 || history[len(history)-1].Superstep < cp.Superstep {
		m.checkpoints[cp.RunID] = append(history, cp)
	} else if i, found := findStep(history, cp.Superstep); found {
		history[i] = cp
	} else {
		m.checkpoints[cp.RunID] = slices.Insert(history, i, cp)
	}
	return nil
}

func findStep(history []*Checkpoint, step int64) (int, bool) {
	return slices.BinarySearchFunc(history, step, func(cp *Checkpoint, n int64) int { return cmp.Compare(cp.Superstep, n) })
}

// Load retrieves the most recent checkpoint for a run ID
func (m *InMemoryCheckpointer) Load(ctx context.Context, runID string) (*Checkpoint, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := ValidateRunID(runID); err != nil {
		return nil, err
	}

	m.mu.RLock()
	history := m.checkpoints[runID]
	var latest *Checkpoint
	if len(history) > 0 {
		latest = history[len(history)-1]
	}
	m.mu.RUnlock()
	return m.read(latest)
}

// Stored snapshots are immutable. Copy and verify outside the registry lock.
func (m *InMemoryCheckpointer) read(src *Checkpoint) (*Checkpoint, error) {
	if src == nil {
		return nil, nil
	}
	cp := copyCheckpoint(src)
	if len(m.signingKey) > 0 {
		if err := VerifyCheckpoint(cp, m.signingKey); err != nil {
			return nil, fmt.Errorf("checkpoint signature verification failed for superstep %d: %w", cp.Superstep, err)
		}
	}
	return cp, nil
}

// LoadAtSuperstep retrieves a checkpoint at a specific superstep
func (m *InMemoryCheckpointer) LoadAtSuperstep(ctx context.Context, runID string, superstep int64) (*Checkpoint, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := ValidatePosition(runID, superstep); err != nil {
		return nil, err
	}

	m.mu.RLock()
	history := m.checkpoints[runID]
	var match *Checkpoint
	if i, found := findStep(history, superstep); found {
		match = history[i]
	}
	m.mu.RUnlock()
	return m.read(match)
}

// List returns all checkpoints for a run ID, ordered by superstep descending
func (m *InMemoryCheckpointer) List(ctx context.Context, runID string) ([]*Checkpoint, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := ValidateRunID(runID); err != nil {
		return nil, err
	}

	m.mu.RLock()
	history := slices.Clone(m.checkpoints[runID])
	m.mu.RUnlock()
	slices.Reverse(history)
	return m.readAll(ctx, history)
}

func (m *InMemoryCheckpointer) readAll(ctx context.Context, records []*Checkpoint) ([]*Checkpoint, error) {
	for i, src := range records {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cp, err := m.read(src)
		if err != nil {
			return nil, err
		}
		records[i] = cp
	}
	return records, nil
}

// Delete removes all checkpoints for a run ID
func (m *InMemoryCheckpointer) Delete(ctx context.Context, runID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := ValidateRunID(runID); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.checkpoints[runID]; !exists {
		return &RunNotFoundError{RunID: runID}
	}

	delete(m.checkpoints, runID)
	return nil
}

// copyCheckpoint creates a deep copy of a checkpoint to prevent external modifications
func copyCheckpoint(src *Checkpoint) *Checkpoint {
	if src == nil {
		return nil
	}

	return snap.Copy(src, func(v any) (any, bool) {
		if msg, ok := v.(message.Message); ok {
			return msg.Clone(), true
		}
		return nil, false
	})
}

// Clear removes all checkpoints from memory (useful for testing)
func (m *InMemoryCheckpointer) Clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checkpoints = make(map[string][]*Checkpoint)
}

// Stats returns statistics about stored checkpoints
func (m *InMemoryCheckpointer) Stats() map[string]int {
	m.mu.RLock()
	defer m.mu.RUnlock()

	stats := make(map[string]int)
	for runID, checkpoints := range m.checkpoints {
		stats[runID] = len(checkpoints)
	}
	return stats
}

// ListPendingApprovals returns all checkpoints with pending approvals.
func (m *InMemoryCheckpointer) ListPendingApprovals(ctx context.Context) ([]*Checkpoint, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var pending []*Checkpoint
	m.mu.RLock()
	for _, history := range m.checkpoints {
		if len(history) > 0 {
			cp := history[len(history)-1]
			if cp.HasPendingApprovals() {
				pending = append(pending, cp)
			}
		}
	}
	m.mu.RUnlock()
	SortPendingApprovals(pending)
	return m.readAll(ctx, pending)
}

// GetApprovalHistory returns recorded decisions in execution order.
func (m *InMemoryCheckpointer) GetApprovalHistory(ctx context.Context, id string) ([]ApprovalRecord, error) {
	return History(m.List(ctx, id))
}
