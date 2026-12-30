package model

// IncompleteKind classifies a terminal provider response without retaining its payload.
type IncompleteKind string

// Terminal failure categories are stable across provider protocols.
const (
	IncompleteLimit       IncompleteKind = "limit"
	IncompleteFiltered    IncompleteKind = "filtered"
	IncompletePartial     IncompleteKind = "incomplete"
	IncompleteUnsupported IncompleteKind = "unsupported"
)

// IncompleteResponseError indicates that no answer or action group can be committed.
// A caller can change the request explicitly. Retrying the same generation is unsafe.
type IncompleteResponseError struct{ Kind IncompleteKind }

func (e *IncompleteResponseError) Error() string {
	switch e.Kind {
	case IncompleteLimit:
		return "model: generation limit reached"
	case IncompleteFiltered:
		return "model: response filtered"
	case IncompleteUnsupported:
		return "model: unsupported finish reason"
	default:
		return "model: incomplete response"
	}
}
func (*IncompleteResponseError) Unwrap() error { return ErrNoResponse }
