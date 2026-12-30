package graph

import (
	"context"
	"time"

	"github.com/hupe1980/agentmesh/checkpoint"
)

// RunPhase describes the latest saved checkpoint, independent of live workers.
type RunPhase string

// Saved phases reported by [Graph.Inspect].
const (
	PhaseWaiting                RunPhase = "waiting"                 // Saved deadline, possibly already due.
	PhaseFrontier               RunPhase = "frontier"                // Successors are saved.
	PhasePrepared               RunPhase = "prepared"                // A completed step awaits settlement.
	PhaseBeforeReview           RunPhase = "before_review"           // A group awaits input or approval.
	PhaseAfterReview            RunPhase = "after_review"            // The reviewed group already executed.
	PhaseDenied                 RunPhase = "denied"                  // A reviewer denied the group.
	PhaseReconciliationRequired RunPhase = "reconciliation_required" // Check external effects with the receiver.
	PhaseClosed                 RunPhase = "closed"                  // The host closed the case.
	PhaseFinished               RunPhase = "finished"                // The turn completed successfully.
)

// RunSummary contains no checkpoint payloads or decision identifiers.
// RemainingSteps is the unused allowance saved for this turn. A review
// or prepared step can still settle at zero. A stopped run stays stopped
// even when it has unused steps.
type RunSummary struct {
	WaitUntil      time.Time `json:"wait_until,omitzero"`
	Phase          RunPhase  `json:"phase"`
	Superstep      int64     `json:"superstep"`
	RemainingSteps int       `json:"remaining_steps"`
}

// Inspect loads the latest checkpoint once and checks its workflow, position
// and registered keys without decoding typed state or invoking workflow code.
// Authorize the job before calling. The result can race a live worker and
// grants no permission to act. Settle the writer before making a decision.
func (g *Graph) Inspect(ctx context.Context, runID string) (RunSummary, error) {
	cp, err := g.loadHead(ctx, runID)
	if err != nil {
		return RunSummary{}, err
	}
	return RunSummary{
		Phase:          savedPhase(cp),
		WaitUntil:      cp.WaitUntil,
		Superstep:      cp.Superstep,
		RemainingSteps: cp.Turn.Limit - int(cp.Superstep-cp.Turn.StartStep),
	}, nil
}

func savedPhase(cp *checkpoint.Checkpoint) RunPhase {
	if cp.Stop != nil {
		switch cp.Stop.Kind {
		case checkpoint.StopDenied:
			return PhaseDenied
		case checkpoint.StopClosed:
			return PhaseClosed
		case checkpoint.StopReconcile:
			return PhaseReconciliationRequired
		}
	}
	switch {
	case !cp.Committed:
		return PhasePrepared
	case !cp.WaitUntil.IsZero():
		return PhaseWaiting
	case cp.PauseAfter:
		return PhaseAfterReview
	case len(cp.PausedNodes) > 0:
		return PhaseBeforeReview
	case cp.Finished:
		return PhaseFinished
	default:
		return PhaseFrontier
	}
}
