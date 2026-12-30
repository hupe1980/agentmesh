package agent

import (
	"context"
	"fmt"
	"slices"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
)

// ToolBatchLimitError reports a rejected batch without exposing any payload.
// Use errors.As to distinguish this from a graph step limit.
type ToolBatchLimitError struct {
	Dimension string // "calls" or "bytes"
	Limit     int
}

func (e *ToolBatchLimitError) Error() string {
	return fmt.Sprintf("agent: tool batch exceeds %d %s", e.Limit, e.Dimension)
}

type toolBatchLimits struct{ calls, bytes int }

func defaultToolBatchLimits() toolBatchLimits {
	return toolBatchLimits{calls: 32, bytes: 64 << 10}
}

func (l toolBatchLimits) check(calls []message.ToolCall) error {
	if len(calls) > l.calls {
		return &ToolBatchLimitError{Dimension: "calls", Limit: l.calls}
	}
	// Count the original strings before allocating converted calls or
	// parsing arguments. Subtract each length to avoid integer overflow.
	left := l.bytes
	for _, c := range calls {
		for _, field := range [...]string{c.ID, c.Name, c.Arguments} {
			if len(field) > left {
				return &ToolBatchLimitError{Dimension: "bytes", Limit: l.bytes}
			}
			left -= len(field)
		}
	}
	return nil
}

// Node middleware can replace a model command after it was checked. Inspect
// the actual outgoing batch before the graph can persist a review for it.
func (cfg reActOptions) checkProposal(next graph.NodeFunc) graph.NodeFunc {
	return func(ctx context.Context, s graph.Scope) (*graph.Command, error) {
		cmd, err := next(ctx, s)
		if err != nil || cmd == nil || !slices.Contains(cmd.Next, toolNodeName) {
			return cmd, err
		}
		msgs, _ := cmd.Updates[graph.MessagesKeyName].([]message.Message)
		if len(msgs) > 0 {
			if ai, ok := msgs[len(msgs)-1].(*message.AIMessage); ok && ai != nil {
				if err := cfg.batch.check(ai.ToolCalls); err != nil {
					return graph.Fail(err)
				}
			}
		}
		if cfg.review != nil {
			raw, _ := cmd.Updates[proposalKey.Name()].(string)
			if _, err := proposalCalls(msgs, raw); err != nil {
				return graph.Fail(err)
			}
		}
		return cmd, nil
	}
}
