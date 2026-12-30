package tool

import (
	"context"
	"fmt"
	"strings"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/internal/answer"
	"github.com/hupe1980/agentmesh/message"
)

// HandoffArgs is the only input passed to the worker.
type HandoffArgs struct {
	Task string `json:"task" jsonschema:"required,description=The specific task to delegate to the agent"`
}

// HandoffToAgent builds a tool named handoff_to_<agentName>. Each valid call
// runs the worker once. Failures and interruptions retain their causes. On
// normal completion, only the last committed text answer is returned.
//
// A parent may request another handoff. Bind writes to stable business keys
// and reconcile uncertain effects before authorizing a repeat.
func HandoffToAgent(agentName, description string, worker *graph.Graph) (*FuncTool[HandoffArgs, string], error) {
	if worker == nil {
		return nil, fmt.Errorf("tool/handoff %q: agent graph cannot be nil", agentName)
	}
	return NewFuncTool("handoff_to_"+agentName, fmt.Sprintf("Delegate work to %s. %s", agentName, description),
		func(ctx context.Context, args HandoffArgs) (string, error) {
			if strings.TrimSpace(args.Task) == "" {
				return "", fmt.Errorf("tool/handoff %q: task is required", agentName)
			}
			input := []message.Message{message.NewHumanMessageFromText(args.Task)}
			var last message.Message
			for msg, err := range worker.Run(ctx, input, graph.WithCommittedOnly()) {
				if err != nil {
					return "", fmt.Errorf("tool/handoff %q: %w", agentName, err)
				}
				last = msg
			}
			if err := ctx.Err(); err != nil {
				return "", err
			}
			text, ok := answer.Text(last)
			if !ok {
				return "", ErrInvalidAgentResult
			}
			return text, nil
		})
}
