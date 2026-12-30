package agent

import (
	"github.com/hupe1980/agentmesh/message"
)

// ConversationStoreError means memory.Store returned an error after a completed
// answer. The write may have succeeded. Check the store before any repair.
// Rerunning the workflow can repeat external effects.
type ConversationStoreError struct {
	cause error
	turn  []message.Message
}

func (e ConversationStoreError) Error() string { return "agent: conversation write unconfirmed" }

// GoString hides the private turn when using detailed Go formatting.
func (e ConversationStoreError) GoString() string { return e.Error() }

// Unwrap exposes the original, potentially sensitive storage failure.
func (e *ConversationStoreError) Unwrap() error { return e.cause }

// Turn returns a fresh copy of the attempted new inputs and completed reply.
// The caller must protect it as application data. No prior history is included.
func (e *ConversationStoreError) Turn() []message.Message {
	out := make([]message.Message, len(e.turn))
	for i, m := range e.turn {
		out[i] = m.Clone()
	}
	return out
}
