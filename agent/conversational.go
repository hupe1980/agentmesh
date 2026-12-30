package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/internal/validate"
	"github.com/hupe1980/agentmesh/memory"
	"github.com/hupe1980/agentmesh/message"
)

// SessionIDKey identifies the conversation authorized by the host.
var SessionIDKey = graph.NewKey[string]("session_id")

// MemoryContextKey lets custom graphs signal prior history to IsConversationalContext.
var MemoryContextKey = graph.NewListKey[message.Message]("memory_context")

type conversationalOptions struct {
	recent   int
	relevant int
	minScore float64
}

// ConversationalOption configures NewConversational.
type ConversationalOption func(*conversationalOptions)

// WithShortTermMessages selects the newest n messages. The default is five.
// Zero disables recent history.
func WithShortTermMessages(n int) ConversationalOption {
	return func(c *conversationalOptions) { c.recent = n }
}

// WithLongTermMessages selects up to n semantic matches. Positive values
// require a memory.HistoryReader. The default is five when supported, zero otherwise.
func WithLongTermMessages(n int) ConversationalOption {
	return func(c *conversationalOptions) { c.relevant = n }
}

// WithMinSimilarityScore sets the semantic score threshold in [0,1]. Default 0.5.
func WithMinSimilarityScore(score float64) ConversationalOption {
	return func(c *conversationalOptions) { c.minScore = score }
}

// NewConversational wraps a graph that ends with a complete AI reply.
// Supply only new human messages on each Run and an authorized session ID
// via graph.WithInitialValue(SessionIDKey, id). Serialize turns per session.
//
// The wrapped graph receives chronological history followed by the new inputs.
// The wrapper stores just those inputs and the final reply before yielding
// it once. Recall, execution and storage failures end the turn with an error.
func NewConversational(wrapped *graph.Graph, mem memory.Memory, opts ...ConversationalOption) (*graph.Graph, error) {
	if err := validate.All(validate.NotNil(wrapped, "wrapped agent"), validate.NotNil(mem, "memory")); err != nil {
		return nil, err
	}
	history, ok := mem.(memory.HistoryReader)
	c := conversationalOptions{recent: 5, minScore: .5}
	if ok {
		c.relevant = 5
	}
	for _, opt := range opts {
		opt(&c)
	}
	if c.recent < 0 || c.relevant < 0 || !(c.minScore >= 0 && c.minScore <= 1) {
		return nil, errors.New("agent/conversational: invalid recall limits or similarity score")
	}
	if c.relevant > 0 && !ok {
		return nil, errors.New("agent/conversational: semantic history requires memory.HistoryReader")
	}
	const node = "conversation"
	return graph.New(SessionIDKey).Node(node, c.answer(wrapped, mem, history), graph.END).Start(node).Build()
}

func (c conversationalOptions) answer(wrapped *graph.Graph, mem memory.Memory, history memory.HistoryReader) graph.NodeFunc {
	return func(ctx context.Context, s graph.Scope) (*graph.Command, error) {
		input := s.Messages()
		if len(input) == 0 {
			return graph.Fail(ErrNoMessages)
		}
		id := graph.Get(s, SessionIDKey)
		if id == "" || !utf8.ValidString(id) {
			return graph.Fail(ErrSessionIDRequired)
		}
		for _, m := range input {
			if h, ok := m.(*message.HumanMessage); !ok || h == nil {
				return graph.Fail(errors.New("agent/conversational: supply only new human messages"))
			}
		}
		prior, err := c.recall(ctx, mem, history, id, input[len(input)-1].String())
		if err != nil {
			return graph.Fail(fmt.Errorf("agent/conversational: recall: %w", err))
		}
		return completeTurn(ctx, wrapped, mem, id, prior, input)
	}
}

func (c conversationalOptions) recall(ctx context.Context, mem memory.Memory, history memory.HistoryReader, id, query string) ([]message.Message, error) {
	if c.relevant > 0 && query != "" {
		return history.History(ctx, id, c.recent, memory.RecallFilter{Query: query, K: c.relevant, MinScore: c.minScore})
	}
	if c.recent == 0 {
		return nil, nil
	}
	recent, err := mem.Recall(ctx, id, memory.RecallFilter{K: c.recent})
	if err != nil {
		return nil, err
	}
	slices.Reverse(recent)
	return recent, nil
}

func completeTurn(ctx context.Context, wrapped *graph.Graph, mem memory.Memory, id string, prior, input []message.Message) (*graph.Command, error) {
	if err := ctx.Err(); err != nil {
		return graph.Fail(err)
	}
	// Keep the original inputs out of the wrapped graph's mutable state.
	prompt := make([]message.Message, 0, len(prior)+len(input))
	for _, m := range prior {
		if !conversationMessage(m) {
			return graph.Fail(errors.New("agent/conversational: expected human or completed AI history"))
		}
		prompt = append(prompt, m.Clone())
	}
	for _, m := range input {
		prompt = append(prompt, m.Clone())
	}
	reply, err := graph.Last(wrapped.Run(ctx, prompt, graph.WithCommittedOnly()))
	if err != nil {
		return graph.Fail(fmt.Errorf("agent/conversational: wrapped graph: %w", err))
	}
	if !conversationMessage(reply) || reply.Type() != message.TypeAI {
		return graph.Fail(errors.New("agent/conversational: expected a complete AI reply"))
	}
	if err := ctx.Err(); err != nil {
		return graph.Fail(err)
	}
	turn := make([]message.Message, 0, len(input)+1)
	for _, m := range input {
		turn = append(turn, m.Clone())
	}
	turn = append(turn, reply.Clone())
	if err := mem.Store(ctx, id, turn); err != nil {
		// The writer owns turn and may have mutated it before failing.
		failed := &ConversationStoreError{cause: err, turn: make([]message.Message, 0, len(input)+1)}
		for _, m := range input {
			failed.turn = append(failed.turn, m.Clone())
		}
		failed.turn = append(failed.turn, reply.Clone())
		return graph.Fail(failed)
	}
	return graph.Reply(reply).End()
}

func conversationMessage(m message.Message) bool {
	switch msg := m.(type) {
	case *message.HumanMessage:
		return msg != nil
	case *message.AIMessage:
		if msg == nil || len(msg.ToolCalls) != 0 {
			return false
		}
		for _, part := range msg.Parts() {
			switch part.(type) {
			case message.FunctionCallPart, *message.FunctionCallPart:
				return false
			}
		}
		return true
	}
	return false
}
