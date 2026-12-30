package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/tool"
)

// ToolNodeConfig holds configuration for creating a tool node function.
type ToolNodeConfig struct {
	beforeExecute func(context.Context, graph.Scope, []tool.Call, map[string]tool.Tool) error
	Executor      tool.Executor     // Static executor (mutually exclusive with Toolset)
	Toolset       tool.Toolset      // Dynamic toolset for runtime tool discovery
	Middleware    []tool.Middleware // Middleware to apply to the executor
	ModelTarget   string            // Target node to route back to (default: "model")
}

// ToolNodeOption configures a ToolNodeConfig.
type ToolNodeOption func(*ToolNodeConfig)

// WithToolExecutor sets a static tool executor.
// For dynamic tool discovery, use WithToolNodeToolset instead.
func WithToolExecutor(executor tool.Executor) ToolNodeOption {
	return func(c *ToolNodeConfig) {
		c.Executor = executor
	}
}

// WithToolNodeToolset sets a dynamic toolset for runtime tool discovery.
// Tools are discovered on each invocation with access to the current graph state.
func WithToolNodeToolset(ts tool.Toolset) ToolNodeOption {
	return func(c *ToolNodeConfig) {
		c.Toolset = ts
	}
}

// WithToolNodeMiddleware adds trusted middleware. It must either return an
// error or forward the complete, unchanged batch exactly once.
func WithToolNodeMiddleware(middleware ...tool.Middleware) ToolNodeOption {
	return func(c *ToolNodeConfig) {
		c.Middleware = append(c.Middleware, middleware...)
	}
}

// WithModelTarget sets the target node to route back to after tool execution.
// Default is "model".
func WithModelTarget(target string) ToolNodeOption {
	return func(c *ToolNodeConfig) {
		c.ModelTarget = target
	}
}

// NewToolNodeFunc creates a graph.NodeFunc that executes tools.
//
// The function:
//   - Extracts tool calls from the last AI message
//   - Discovers tools from the configured Toolset (or uses static Executor)
//   - Converts tool calls to executor format
//   - Delegates execution to the Executor
//   - Formats results as ToolMessages
//   - Routes back to model
//
// The Executor handles all execution concerns including:
//   - Sequential vs parallel execution
//   - Error handling (continueOnError, errorPrefix)
//   - Observability (tracing, metrics, logging)
//   - Concurrency control (maxConcurrency for parallel execution)
//
// Example with static executor:
//
//	executor := tool.NewSequentialExecutor(toolRegistry)
//	toolFn, err := agent.NewToolNodeFunc(agent.WithToolExecutor(executor))
//
// Example with dynamic toolset:
//
//	toolFn, err := agent.NewToolNodeFunc(agent.WithToolNodeToolset(mcpToolset))
func NewToolNodeFunc(opts ...ToolNodeOption) (graph.NodeFunc, error) {
	cfg := &ToolNodeConfig{
		ModelTarget: "model",
	}

	for _, opt := range opts {
		opt(cfg)
	}

	// Validate: must have either Executor or Toolset
	if (cfg.Executor == nil) == (cfg.Toolset == nil) {
		return nil, fmt.Errorf("agent: exactly one Executor or Toolset must be provided")
	}

	return func(ctx context.Context, scope graph.Scope) (*graph.Command, error) {
		if err := ctx.Err(); err != nil {
			return graph.Fail(err)
		}
		calls := convertToolCalls(extractToolCalls(scope))
		if len(calls) == 0 && cfg.beforeExecute == nil {
			return graph.To(cfg.ModelTarget)
		}
		executor := cfg.Executor
		var registry map[string]tool.Tool
		if cfg.Toolset != nil {
			tools, err := cfg.Toolset.ListTools(ctx, scope)
			if err != nil {
				return graph.Fail(fmt.Errorf("failed to list tools: %w", err))
			}
			registry, err = tool.Registry(tools)
			if err != nil {
				return graph.Fail(err)
			}
			executor = tool.NewSequentialExecutor(registry, tool.WithErrorPrefix("react agent"))
		}
		if cfg.beforeExecute != nil {
			if err := cfg.beforeExecute(ctx, scope, calls, registry); err != nil {
				return graph.Fail(err)
			}
		}
		if len(calls) == 0 {
			return graph.To(cfg.ModelTarget)
		}
		if err := ctx.Err(); err != nil {
			return graph.Fail(err)
		}
		results, err := cfg.dispatch(ctx, executor, calls)
		if err != nil {
			return graph.Fail(err)
		}
		if err := validateReceipts(ctx, calls, results); err != nil {
			return graph.Fail(err)
		}
		toolMessages := resultsToMessages(results)

		return graph.ReplyAll(toolMessages...).To(cfg.ModelTarget)
	}, nil
}

// A custom executor may forget to promote an interruption to a batch error.
// Never invite another model turn on an incomplete or uncertain receipt.
func validateReceipts(ctx context.Context, calls []tool.Call, results []tool.ExecutionResult) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(results) != len(calls) {
		return fmt.Errorf("agent: expected %d tool results, got %d", len(calls), len(results))
	}
	for i, r := range results {
		if r.ToolCallID != calls[i].ID || r.ToolName != calls[i].Name {
			return fmt.Errorf("agent: tool result %d does not match the call", i)
		}
		if errors.Is(r.Error, context.DeadlineExceeded) || errors.Is(r.Error, context.Canceled) ||
			errors.Is(r.Error, tool.ErrOutcomeUnknown) || errors.Is(r.Error, tool.ErrSkipped) {
			return r.Error
		}
	}
	return nil
}

// dispatch keeps the batch together through preflight. A successful response
// must involve the current executor, including for unreviewed calls.
func (cfg *ToolNodeConfig) dispatch(ctx context.Context, executor tool.Executor, calls []tool.Call) ([]tool.ExecutionResult, error) {
	if len(cfg.Middleware) == 0 {
		return executor.Execute(ctx, calls)
	}
	var attempted, invalid, completed atomic.Bool
	var dispatchErr error
	rejected := errors.New("agent: middleware must dispatch the batch unchanged exactly once")
	if cfg.beforeExecute != nil {
		rejected = fmt.Errorf("%w: %w", ErrProposalChanged, rejected)
	}
	guard := tool.WrapFunc(func(child context.Context, requested []tool.Call) ([]tool.ExecutionResult, error) {
		if attempted.Swap(true) || !slices.Equal(calls, requested) {
			invalid.Store(true)
			return nil, rejected
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		receipts, err := executor.Execute(child, calls)
		dispatchErr = err
		completed.Store(true)
		return receipts, err
	})
	results, err := tool.Chain(guard, cfg.Middleware...).Execute(ctx, slices.Clone(calls))
	attempted.Store(true) // seal the guard against delayed calls
	if err != nil {
		return results, err
	}
	if invalid.Load() || !completed.Load() {
		return nil, rejected
	}
	// Middleware cannot replace a failed dispatch with a stale success.
	return results, dispatchErr
}

// extractToolCalls retrieves tool calls from the last message if it's an AI message.
func extractToolCalls(scope graph.Scope) []message.ToolCall {
	lastMsg := scope.LastMessage()
	if lastMsg == nil {
		return nil
	}

	ai, ok := lastMsg.(*message.AIMessage)
	if !ok || ai == nil || len(ai.ToolCalls) == 0 {
		return nil
	}

	return ai.ToolCalls
}

// convertToolCalls converts message.ToolCall to tool.Call format.
func convertToolCalls(toolCalls []message.ToolCall) []tool.Call {
	calls := make([]tool.Call, len(toolCalls))
	for i, tc := range toolCalls {
		calls[i] = tool.Call{
			ID:        tc.ID,
			Name:      tc.Name,
			Arguments: tc.Arguments,
		}
	}

	return calls
}

// resultsToMessages converts tool execution results to ToolMessages.
func resultsToMessages(results []tool.ExecutionResult) []message.Message {
	toolMessages := make([]message.Message, 0, len(results))
	for _, result := range results {
		if result.Error != nil {
			toolMessages = append(toolMessages,
				message.NewToolMessage(result.ToolCallID, fmt.Sprintf("Error: %v", result.Error)))
		} else {
			text := formatToolResult(result.Result)
			toolMessages = append(toolMessages,
				message.NewToolMessage(result.ToolCallID, text))
		}
	}

	return toolMessages
}

// formatToolResult converts a tool result to a string representation.
func formatToolResult(result any) string {
	if result == nil {
		return "null"
	}

	switch v := result.(type) {
	case string:
		return v
	case fmt.Stringer:
		return v.String()
	default:
		return fmt.Sprintf("%v", result)
	}
}
