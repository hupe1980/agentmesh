package graph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/event"
	"github.com/hupe1980/agentmesh/internal/review"
)

const (
	eventOperation = "operation"
	phaseBefore    = "before"
	phaseAfter     = "after"
)

var (
	// ErrReconciliationRequired means a reviewed batch may have run. Compare
	// the saved request with the receiver's records before closing the case.
	ErrReconciliationRequired = errors.New("graph: reconcile the reviewed batch with the receiver")
	// ErrReviewClosed marks a job closed outside the workflow.
	ErrReviewClosed = errors.New("graph: review closed")
	// ErrReviewSave means the outcome of a review write is uncertain. Wait
	// for the writer to settle and reload the head before acting.
	ErrReviewSave = errors.New("graph: review write unconfirmed")
)

// Reject ends a pending group and prevents continuation of the job. A
// refusal after a step cannot undo that step. To defer, submit nothing.
// The host must authorize the reviewer and serialize writers for this run.
// This operation is eager and runs no nodes or middleware.
func (g *Graph) Reject(ctx context.Context, runID, pauseID, reviewer string) error {
	return g.resolveReview(ctx, runID, pauseID, reviewer, nil)
}

// CloseReview records external resolution of a reviewed batch. The caller
// must first stop the worker and check the receiver. This never repeats
// tools, supplies results to a model or marks the workflow successful.
func (g *Graph) CloseReview(ctx context.Context, runID, pauseID, reviewer, caseID string) error {
	return g.resolveReview(ctx, runID, pauseID, reviewer, &checkpoint.Closure{User: reviewer, CaseID: caseID})
}

func (g *Graph) resolveReview(ctx context.Context, runID, pauseID, user string, closure *checkpoint.Closure) error {
	if pauseID == "" {
		return ErrStaleApproval
	}
	if !checkpoint.ValidReviewer(user) {
		return errors.New("graph: invalid reviewer")
	}
	ctx = event.WithAttempt(ctx, runID)
	cp, err := g.loadHead(ctx, runID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	var next *checkpoint.Checkpoint
	kind := event.EventReviewDenied
	if closure == nil {
		if cp.PauseID != pauseID {
			return ErrStaleApproval
		}
		next = consumeReview(cp, checkpoint.StopDenied, 0, checkpoint.ApprovalRecord{
			PauseID: pauseID, User: user, Decision: "denied", Timestamp: now, Phase: reviewPhase(cp), Nodes: slices.Clone(cp.PausedNodes),
		})
	} else {
		if cp.Stop == nil || cp.Stop.Kind != checkpoint.StopReconcile || cp.Stop.PauseID != pauseID {
			return ErrStaleApproval
		}
		closure.Timestamp = now
		next = replaceStop(cp)
		next.Stop.Kind = checkpoint.StopClosed
		next.Stop.Closure = closure
		kind = event.EventReviewClosed
	}
	if err := saveReview(ctx, g.checkpointer, next); err != nil {
		return err
	}
	publishStop(ctx, kind, next)
	return nil
}

func (g *Graph) loadHead(ctx context.Context, runID string) (*checkpoint.Checkpoint, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if g.checkpointer == nil {
		return nil, errors.New("graph: reading a checkpoint requires a configured store")
	}
	if err := checkpoint.ValidateRunID(runID); err != nil {
		return nil, err
	}
	cp, err := g.checkpointer.Load(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("load checkpoint: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	g.compile.Do(func() { g.config = g.buildExecutorConfig() })
	if err := validateHead(cp, runID, g.config); err != nil {
		return nil, err
	}
	// Check key registration without running decoders or managed factories.
	for key := range cp.State {
		if _, ok := g.config.Execution.KeyRegistry[key]; !ok {
			return nil, fmt.Errorf("graph: unknown checkpoint key %q", key)
		}
	}
	for _, w := range cp.PendingWrites {
		if _, ok := g.config.Execution.KeyRegistry[w.Channel]; !ok {
			return nil, fmt.Errorf("graph: unknown pending channel %q", w.Channel)
		}
	}
	return cp, nil
}

func reviewPhase(cp *checkpoint.Checkpoint) string {
	if cp.PauseAfter {
		return phaseAfter
	}
	return phaseBefore
}

// Every replacement keeps the original state immutable, including when a
// custom store returns the same saved object for multiple reads.
func consumeReview(cp *checkpoint.Checkpoint, kind checkpoint.StopKind, count int, record checkpoint.ApprovalRecord) *checkpoint.Checkpoint {
	next := *cp
	next.Signature = nil
	next.Stop = &checkpoint.Stop{Kind: kind, PauseID: cp.PauseID, Phase: reviewPhase(cp), Nodes: slices.Clone(cp.PausedNodes), Count: count}
	next.NextNodes, next.PausedNodes, next.AnsweredNodes = nil, nil, nil
	next.PauseID, next.PauseAfter, next.PendingDecision = "", false, false
	next.ApprovalMetadata = &checkpoint.ApprovalMetadata{ApprovalHistory: append(slices.Clone(cp.ApprovalMetadata.ApprovalHistory), record)}
	return &next
}

func replaceStop(cp *checkpoint.Checkpoint) *checkpoint.Checkpoint {
	next, stop := *cp, *cp.Stop
	next.Signature = nil
	next.Stop = &stop
	return &next
}

func saveReview(ctx context.Context, store checkpoint.Checkpointer, cp *checkpoint.Checkpoint) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cp.Timestamp = time.Now().UTC()
	if err := cp.ValidateIdentity(); err != nil {
		return err
	}
	if err := store.Save(ctx, cp); err != nil {
		event.Publish(ctx, event.Event{Type: event.EventCheckpointError, Superstep: int(cp.Superstep), Data: map[string]any{eventOperation: "save"}})
		if localRefusal(err) {
			return err
		}
		return fmt.Errorf("%w: %w", ErrReviewSave, err)
	}
	event.Publish(ctx, event.Event{Type: event.EventCheckpointSave, Superstep: int(cp.Superstep), Data: map[string]any{"committed": true}})
	return nil
}

func publishStop(ctx context.Context, kind event.Type, cp *checkpoint.Checkpoint) {
	count := cp.Stop.Count
	if count == 0 {
		count = len(cp.Stop.Nodes)
	}
	event.Publish(ctx, event.Event{Type: kind, Superstep: int(cp.Superstep), Data: map[string]any{"phase": cp.Stop.Phase, "count": count}})
}

func validateHead(cp *checkpoint.Checkpoint, runID string, cfg *ExecutorConfig) error {
	if cp == nil {
		return fmt.Errorf("%w: %q", ErrCheckpointNotFound, runID)
	}
	if err := cp.ValidateIdentity(); err != nil {
		return err
	}
	if cp.RunID != runID {
		return fmt.Errorf("invalid checkpoint identity or step for run %q", runID)
	}
	return validatePosition(cp, cfg)
}

func stoppedError(kind checkpoint.StopKind) error {
	switch kind {
	case checkpoint.StopDenied:
		return ErrApprovalRejected
	case checkpoint.StopReconcile:
		return ErrReconciliationRequired
	case checkpoint.StopClosed:
		return ErrReviewClosed
	default:
		return errors.New("graph: invalid stop kind")
	}
}

// Only a single approved vertex can consume the whole frontier. General
// graph approvals retain their normal barrier semantics.
func (a *pregelGraphAdapter) dispatchContext(ctx context.Context) (context.Context, func()) {
	store := a.cfg.Checkpoint.Checkpointer
	return review.WithGate(ctx, func(count int) error {
		rec := a.history[0]
		if !checkpoint.ValidReviewer(rec.User) {
			return errors.New("graph: reviewed dispatch requires an authenticated reviewer")
		}
		rec.Timestamp = time.Now().UTC()
		next := consumeReview(a.approved, checkpoint.StopReconcile, count, rec)
		next.Turn = a.runCfg.turn
		next.Timestamp = reservationTime()
		if err := reserveReview(ctx, store, next); err != nil {
			return err
		}
		if err := saveReview(ctx, store, next); err != nil {
			return err
		}
		a.claimed = next
		// The accepted decision belongs to this step, never its successor.
		a.history = nil
		return nil
	}, func(statuses []checkpoint.Outcome) error {
		next := replaceStop(a.claimed)
		next.Stop.Statuses = slices.Clone(statuses)
		return saveReview(ctx, store, next)
	})
}

// JSON encoding can expand each byte of a valid reviewer to six bytes.
// Use the longest UTC timestamp so a later save cannot add fractional digits.
func reservationTime() time.Time { return time.Date(2000, 1, 1, 0, 0, 0, 123456789, time.UTC) }

func reserveReview(ctx context.Context, store checkpoint.Checkpointer, cp *checkpoint.Checkpoint) error {
	checker := checkpoint.SizeChecker(store)
	if checker == nil {
		return nil
	}
	if err := checker.CheckSize(ctx, cp); err != nil {
		return err
	}
	// A reloaded record may have different JSON representation from the
	// original typed values. Resolve from the same wire shape as the reader.
	raw, err := json.Marshal(cp)
	if err != nil {
		return checkpoint.ErrSizeUnknown
	}
	var saved checkpoint.Checkpoint
	if err = json.Unmarshal(raw, &saved); err != nil {
		return checkpoint.ErrSizeUnknown
	}
	now := reservationTime()
	saved.Timestamp = now
	user := strings.Repeat("<", 128)
	if saved.Stop == nil {
		denial := consumeReview(&saved, checkpoint.StopDenied, 0, checkpoint.ApprovalRecord{
			PauseID: saved.PauseID, User: user, Decision: "denied", Timestamp: now, Phase: reviewPhase(&saved), Nodes: slices.Clone(saved.PausedNodes),
		})
		return checker.CheckSize(ctx, denial)
	}
	// Returned is the widest status. Include all positions even if the worker
	// disappears before it can persist any local outcomes.
	saved.Stop.Statuses = make([]checkpoint.Outcome, saved.Stop.Count)
	for i := range saved.Stop.Statuses {
		saved.Stop.Statuses[i] = checkpoint.Returned
	}
	if err := checker.CheckSize(ctx, &saved); err != nil {
		return err
	}
	closed := replaceStop(&saved)
	closed.Stop.Kind = checkpoint.StopClosed
	closed.Stop.Closure = &checkpoint.Closure{Timestamp: now, User: user, CaseID: strings.Repeat("a", 128)}
	return checker.CheckSize(ctx, closed)
}

func localRefusal(err error) bool {
	return errors.Is(err, checkpoint.ErrTooLarge) || errors.Is(err, checkpoint.ErrSizeUnknown)
}
