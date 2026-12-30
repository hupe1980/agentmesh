package checkpoint

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// StopKind identifies why the latest checkpoint cannot be run.
type StopKind string

// Stop kinds distinguish denial from a possible external effect and its closure.
const (
	StopDenied    StopKind = "denied"
	StopReconcile StopKind = "reconcile"
	StopClosed    StopKind = "closed"
)

// Outcome describes a local tool call. Neither a return nor a failure
// proves that the receiving service did or did not perform an effect.
type Outcome string

// Outcomes are recorded in the original proposal order.
const (
	Returned Outcome = "returned"
	Failed   Outcome = "failed"
	Unknown  Outcome = "unknown"
	Skipped  Outcome = "skipped"
)

// Stop records a consumed review. Only the latest head determines whether
// a run needs attention. Older steps may retain superseded dispatch records.
type Stop struct {
	Kind    StopKind `json:"kind"`
	PauseID string   `json:"pauseID"`
	Phase   string   `json:"phase"`
	Nodes   []string `json:"nodes"`
	// Count is the number of proposed tool calls. Absent statuses mean every
	// call is uncertain, including a crash before the first send.
	Count    int       `json:"count,omitempty"`
	Statuses []Outcome `json:"statuses,omitempty"`
	Closure  *Closure  `json:"closure,omitempty"`
}

// Closure links a stopped batch to a case resolved outside the graph.
type Closure struct {
	CaseID    string    `json:"caseID"`
	User      string    `json:"user"`
	Timestamp time.Time `json:"timestamp"`
}

// ValidReviewer checks the representation of a host-authenticated principal.
// The host must authorize the operation independently.
func ValidReviewer(user string) bool {
	return user != "" && len(user) <= 128 && utf8.ValidString(user) &&
		strings.TrimSpace(user) == user && strings.IndexFunc(user, unicode.IsControl) < 0
}

func (c *Closure) valid() bool {
	if c == nil || c.Timestamp.IsZero() || !ValidReviewer(c.User) || c.CaseID == "" || len(c.CaseID) > 128 {
		return false
	}
	for _, r := range c.CaseID {
		if !caseCharacter(r) {
			return false
		}
	}
	return true
}

func caseCharacter(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_'
}

func (cp *Checkpoint) validateStop() error {
	s := cp.Stop
	if s == nil {
		return nil
	}
	if !cp.Committed || cp.Finished || cp.HasPendingApprovals() || cp.PauseID != "" || cp.PauseAfter ||
		len(cp.NextNodes)+len(cp.AnsweredNodes)+len(cp.PendingWrites) > 0 || cp.ApprovalMetadata == nil ||
		len(cp.ApprovalMetadata.GuardReasons) != 0 {
		return errors.New("checkpoint: inconsistent stopped state")
	}
	return s.validateDecision(cp.ApprovalMetadata.ApprovalHistory)
}

func (s *Stop) validateDecision(history []ApprovalRecord) error {
	if s.PauseID == "" || len(s.Nodes) == 0 || s.Nodes[0] == "" || len(history) == 0 {
		return errors.New("checkpoint: missing stop decision")
	}
	for i := 1; i < len(s.Nodes); i++ {
		if s.Nodes[i] <= s.Nodes[i-1] {
			return errors.New("checkpoint: invalid stopped node order")
		}
	}
	rec := &history[len(history)-1]
	if rec.PauseID != s.PauseID || !ValidReviewer(rec.User) || rec.Timestamp.IsZero() {
		return errors.New("checkpoint: stop decision mismatch")
	}
	for i := range history[:len(history)-1] {
		if history[i].PauseID == s.PauseID {
			return errors.New("checkpoint: repeated stop decision")
		}
	}
	if s.Kind == StopDenied {
		return s.validateDenial(rec)
	}
	return s.validateDispatch(rec)
}

func (s *Stop) validateDenial(rec *ApprovalRecord) error {
	if rec.Decision != "denied" || rec.NodeName != "" || rec.Phase != s.Phase || !slices.Equal(s.Nodes, rec.Nodes) ||
		(s.Phase != "before" && s.Phase != "after") || s.Count != 0 || len(s.Statuses) != 0 || s.Closure != nil {
		return errors.New("checkpoint: invalid denial")
	}
	return nil
}

func (s *Stop) validateDispatch(rec *ApprovalRecord) error {
	if s.Phase != "before" || len(s.Nodes) != 1 || rec.Decision != "approved" || rec.NodeName != s.Nodes[0] || len(rec.Nodes) != 0 || rec.Phase != "" {
		return errors.New("checkpoint: invalid stopped dispatch")
	}
	switch s.Kind {
	case StopClosed:
		if !s.Closure.valid() {
			return errors.New("checkpoint: invalid closure")
		}
	case StopReconcile:
		if s.Closure != nil {
			return errors.New("checkpoint: unexpected closure")
		}
	default:
		return errors.New("checkpoint: unknown stop kind")
	}
	return s.validateOutcomes()
}

func (s *Stop) validateOutcomes() error {
	if s.Count <= 0 || (s.Statuses != nil && len(s.Statuses) != s.Count) {
		return errors.New("checkpoint: invalid dispatch count")
	}
	for _, status := range s.Statuses {
		switch status {
		case Returned, Failed, Unknown, Skipped:
		default:
			return errors.New("checkpoint: invalid dispatch status")
		}
	}
	return nil
}
