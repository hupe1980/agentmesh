package graph

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/internal/validate"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/pregel"
)

// WithInputKey lets a before-interrupt accept an answer for one registered
// state key. The messages channel and after-interrupts cannot accept answers.
func WithInputKey(key StateKey) InterruptOption {
	return func(c *interruptConfig) {
		c.input = true
		if key != nil {
			c.inputKey = key.Name()
		}
	}
}

// WorkflowMismatchError identifies the saved and configured workflow revisions.
// Use errors.Is(err, ErrIncompatibleCheckpoint) to handle all identity failures.
type WorkflowMismatchError struct {
	Saved    checkpoint.Workflow
	Expected checkpoint.Workflow
}

func (e *WorkflowMismatchError) Error() string {
	return fmt.Sprintf("%v: saved %q revision %d, expected %q revision %d", ErrIncompatibleCheckpoint, e.Saved.Name, e.Saved.Revision, e.Expected.Name, e.Expected.Revision)
}

func (e *WorkflowMismatchError) Unwrap() error { return ErrIncompatibleCheckpoint }

func validWorkflow(w checkpoint.Workflow) bool {
	return w.Revision > 0 && strings.TrimSpace(w.Name) != "" && utf8.ValidString(w.Name)
}

func (b *Builder) validateRecovery() error {
	if b.checkpointer != nil {
		if err := validate.NotNil(b.checkpointer, "graph: checkpoint store"); err != nil {
			return err
		}
	}
	if (b.checkpointer != nil || b.workflow != (checkpoint.Workflow{})) && !validWorkflow(b.workflow) {
		return fmt.Errorf("%w: set WithWorkflow(name, revision) before saving runs", ErrIncompatibleCheckpoint)
	}
	return b.validateInterrupts()
}

func (b *Builder) validateInterrupts() error {
	before, after := make(map[string]bool), make(map[string]bool)
	inputs := make(map[string]bool)
	for _, ip := range b.interrupts {
		seen := before
		if !ip.before {
			seen = after
		}
		if seen[ip.nodeName] {
			return fmt.Errorf("graph: duplicate interrupt for the same phase on %q", ip.nodeName)
		}
		seen[ip.nodeName] = true
		if !ip.config.input {
			continue
		}
		name := ip.config.inputKey
		if !ip.before || name == "" || name == MessagesKeyName || name == ApprovalsKey || inputs[name] || !b.hasInputKey(name) {
			return fmt.Errorf("%w: node %q, key %q", ErrInvalidAnswer, ip.nodeName, name)
		}
		inputs[name] = true
	}
	return nil
}

func (b *Builder) hasInputKey(name string) bool {
	return slices.ContainsFunc(b.keys, func(k StateKey) bool { return k != nil && k.Name() == name })
}

// Continue starts a new turn on a completed run. Pass the step read from
// the terminal checkpoint. The host still serializes writers for each run.
func (g *Graph) Continue(ctx context.Context, runID string, step int64, updates map[string]any, opts ...ResumeOption) iter.Seq2[message.Message, error] {
	start := resumeOnlyOption{fn: func(c *runConfig) {
		if len(updates) == 0 || len(c.approvals) > 0 {
			c.optionErr = ErrInvalidContinuation
			return
		}
		c.continuation = &step
		c.stateUpdates = maps.Clone(updates)
	}}
	return g.Resume(ctx, runID, append(slices.Clone(opts), start)...)
}

// ErrInvalidTurn reports a snapshot whose step cannot belong to its saved turn.
var ErrInvalidTurn = errors.New("graph: invalid checkpoint turn")

func validateTurn(cp *checkpoint.Checkpoint) error {
	t := cp.Turn
	if t.Limit < 1 || t.StartStep < 0 || t.StartStep > cp.Superstep || cp.Superstep-t.StartStep > int64(t.Limit) {
		return ErrInvalidTurn
	}
	if cp.Superstep == t.StartStep && (!cp.Committed || cp.PauseAfter || cp.Finished) {
		return ErrInvalidTurn
	}
	return nil
}

// An invocation can tighten the saved ceiling. Keep already completed
// steps valid when a stricter deployment needs to settle an after-review.
func (run *runConfig) restoreTurn(cp *checkpoint.Checkpoint) {
	if run.continuation != nil {
		run.turn.StartStep = cp.Superstep
		return
	}
	used := int(cp.Superstep - cp.Turn.StartStep)
	run.turn.StartStep = cp.Turn.StartStep
	run.turn.Limit = max(used, min(cp.Turn.Limit, run.turn.Limit))
}

func (run *runConfig) remaining(step int64) int {
	return run.turn.Limit - int(step-run.turn.StartStep)
}

func validatePosition(cp *checkpoint.Checkpoint, cfg *ExecutorConfig) error {
	if !validWorkflow(cp.Workflow) || cp.Workflow != cfg.Checkpoint.Workflow {
		return &WorkflowMismatchError{Saved: cp.Workflow, Expected: cfg.Checkpoint.Workflow}
	}
	if cp.Superstep == math.MaxInt64 && len(cp.NextNodes) > 0 {
		return pregel.ErrSuperstepExhausted
	}
	if err := validateTurn(cp); err != nil {
		return err
	}
	if err := validatePhase(cp); err != nil {
		return err
	}
	if err := validateSavedNodes(cp, cfg); err != nil {
		return err
	}
	if !cp.WaitUntil.IsZero() && (cfg.Checkpoint.Checkpointer == nil || (!cp.Committed && cfg.Interrupt.After[cp.CompletedNodes[0]] != nil)) {
		return errors.New("graph: invalid wait configuration")
	}
	if err := validatePause(cp); err != nil {
		return err
	}
	return validateReviewPosition(cp, cfg.Interrupt)
}

func validateSavedNodes(cp *checkpoint.Checkpoint, cfg *ExecutorConfig) error {
	for _, group := range [][]string{cp.PausedNodes, cp.NextNodes, cp.CompletedNodes, cp.AnsweredNodes} {
		seen := make(map[string]bool, len(group))
		for _, name := range group {
			if _, ok := cfg.Execution.Nodes[name]; !ok {
				return fmt.Errorf("%w: saved vertex %q", ErrNodeNotFound, name)
			}
			if seen[name] {
				return fmt.Errorf("graph: duplicate saved vertex %q", name)
			}
			seen[name] = true
		}
	}
	return nil
}

func validatePhase(cp *checkpoint.Checkpoint) error {
	if cp.PendingDecision && len(cp.PausedNodes) == 0 {
		return errors.New("graph: pending decision without a review")
	}
	if cp.Stop != nil {
		return nil
	}
	if !cp.Committed {
		if cp.Finished || len(cp.CompletedNodes) == 0 {
			return errors.New("graph: invalid prepared checkpoint")
		}
		for _, w := range cp.PendingWrites {
			if !slices.Contains(cp.CompletedNodes, w.NodeName) {
				return errors.New("graph: write has no completed producer")
			}
		}
		return nil
	}
	if len(cp.PendingWrites) > 0 {
		return errors.New("graph: committed checkpoint has pending writes")
	}
	terminal := len(cp.NextNodes) == 0 && len(cp.PausedNodes) == 0
	if cp.Finished != terminal {
		return errors.New("graph: inconsistent terminal checkpoint")
	}
	return nil
}

func validateStoppedPosition(cp *checkpoint.Checkpoint, guards InterruptConfig) error {
	stop := cp.Stop
	if cp.Superstep == cp.Turn.StartStep && (stop.Kind != checkpoint.StopDenied || stop.Phase != phaseBefore) {
		return ErrInvalidTurn
	}
	for _, name := range stop.Nodes {
		if stop.Phase == phaseBefore && guards.Before[name] == nil {
			return fmt.Errorf("graph: missing stopped before guard %q", name)
		}
		if stop.Phase == phaseAfter && (guards.After[name] == nil || !slices.Contains(cp.CompletedNodes, name)) {
			return fmt.Errorf("graph: invalid stopped after review %q", name)
		}
	}
	return nil
}

func validateReviewPosition(cp *checkpoint.Checkpoint, guards InterruptConfig) error {
	if cp.Stop != nil {
		return validateStoppedPosition(cp, guards)
	}
	for _, name := range cp.AnsweredNodes {
		guard := guards.Before[name]
		if cp.PauseAfter || len(cp.PausedNodes) == 0 || guard == nil || !guard.input || !slices.Contains(cp.NextNodes, name) || slices.Contains(cp.PausedNodes, name) {
			return fmt.Errorf("graph: invalid answered input %q", name)
		}
		if _, ok := cp.State[guard.inputKey]; !ok {
			return fmt.Errorf("graph: missing answered input %q", name)
		}
	}
	for _, name := range cp.PausedNodes {
		if cp.PauseAfter {
			if guards.After[name] == nil || !slices.Contains(cp.CompletedNodes, name) {
				return fmt.Errorf("graph: invalid after review %q", name)
			}
		} else if guards.Before[name] == nil {
			return fmt.Errorf("graph: missing before review %q", name)
		}
	}
	return nil
}

func (run *runConfig) validateAnswers(cp *checkpoint.Checkpoint, cfg *ExecutorConfig) error {
	if run.continuation != nil {
		return validateContinuation(cp, *run.continuation)
	}

	for name, key := range run.answers {
		guard := cfg.Interrupt.Before[name]
		if cp.PauseAfter || guard == nil || !guard.input || guard.inputKey != key || !slices.Contains(cp.PausedNodes, name) {
			return fmt.Errorf("%w: node %q, key %q", ErrInvalidAnswer, name, key)
		}
	}
	if !cp.PauseAfter {
		for name, approval := range run.approvals {
			guard := cfg.Interrupt.Before[name]
			if guard != nil && guard.input && approval.Decision == ApprovalApproved && run.answers[name] == "" {
				return ErrInvalidAnswer
			}
		}
	}
	run.answered = slices.Clone(cp.AnsweredNodes)
	return nil
}

func validateContinuation(cp *checkpoint.Checkpoint, step int64) error {
	if !cp.Finished || step != cp.Superstep {
		return ErrInvalidContinuation
	}
	if cp.Superstep == math.MaxInt64 {
		return pregel.ErrSuperstepExhausted
	}
	return nil
}
