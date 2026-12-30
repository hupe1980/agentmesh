package memory

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/hupe1980/agentmesh/message"
)

// Memory defines the interface for long-term message storage and retrieval.
// Implementations can provide simple storage or advanced semantic search capabilities.
type Memory interface {
	// Store persists messages for a given session/user identifier.
	Store(ctx context.Context, sessionID string, messages []message.Message) error

	// Recall returns owned messages, newest first without a query.
	// A vector query ranks matching messages by similarity instead.
	Recall(ctx context.Context, sessionID string, filter RecallFilter) ([]message.Message, error)

	// Clear removes all messages for a given session.
	Clear(ctx context.Context, sessionID string) error

	// Sessions returns session IDs observed by this memory instance.
	Sessions(ctx context.Context) ([]string, error)
}

// HistoryReader can select recent and relevant messages in one conversation.
// Return the union in chronological order, counting a stored message only
// once even if both selections found it. Distinct messages may have equal text.
// Use zero recent messages to select by relevance alone.
type HistoryReader interface {
	History(ctx context.Context, sessionID string, recent int, relevant RecallFilter) ([]message.Message, error)
}

func checkSession(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if id == "" || !utf8.ValidString(id) {
		return errors.New("memory: session ID must be nonempty UTF-8")
	}
	return nil
}

// RecallFilter specifies criteria for retrieving messages from memory.
type RecallFilter struct {
	// Query is the semantic search query (for vector-based memories).
	// If empty, returns most recent messages.
	Query string

	// K is the maximum number of messages to return.
	// Default is 10 if not specified.
	K int

	// MinScore is the minimum similarity score (0.0-1.0) for vector search.
	// Messages below this threshold are filtered out.
	MinScore float64

	// After filters messages created after this time.
	After *time.Time

	// Before filters messages created before this time.
	Before *time.Time

	// Types filters messages by type (e.g., only AI or Human messages).
	Types []message.Type

	// Metadata filters messages by custom metadata fields.
	Metadata map[string]string
}

// DefaultK is the default number of messages to recall if K is not specified.
const DefaultK = 10

// Normalize ensures filter has sensible defaults.
func (f *RecallFilter) Normalize() {
	if f.K <= 0 {
		f.K = DefaultK
	}
	if f.MinScore < 0 {
		f.MinScore = 0
	}
	if f.MinScore > 1 {
		f.MinScore = 1
	}
}
