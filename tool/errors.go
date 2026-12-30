package tool

import (
	"errors"

	"github.com/hupe1980/agentmesh/internal/diagnostic"
)

var (
	// ErrSkipped is reserved for calls the executor did not invoke.
	// If a tool returns this marker, ErrOutcomeUnknown takes precedence.
	ErrSkipped = diagnostic.ErrSkipped

	// ErrOutcomeUnknown marks an interrupted invocation. Check the downstream
	// receipt before retrying an operation that might have taken effect.
	ErrOutcomeUnknown = diagnostic.ErrOutcomeUnknown

	// ErrNilOutputSchema is returned when an output schema is nil.
	ErrNilOutputSchema = errors.New("tool/set_model_response: nil output schema")

	// ErrNilOutputSchemaPointer is returned when an output schema pointer is nil.
	ErrNilOutputSchemaPointer = errors.New("tool/set_model_response: nil output schema pointer")

	// ErrEmptyQuery is returned when a query is empty.
	ErrEmptyQuery = errors.New("tool: query cannot be empty")

	// ErrInvalidAgentResult means the worker ended without a committed
	// text-only assistant reply or still had pending tool calls.
	ErrInvalidAgentResult = errors.New("tool/handoff: expected a completed text answer")
)
