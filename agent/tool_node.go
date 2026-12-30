package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/internal/review"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/tool"
)

const toolNodeName = "tool"

// ToolNodeConfig holds configuration for creating a tool node function.
type ToolNodeConfig struct {
	resultLimit   int
	batch         toolBatchLimits
	beforeExecute func(context.Context, graph.Scope, []tool.Call, map[string]tool.Tool) error
	Executor      tool.Executor     // Static executor (mutually exclusive with Toolset)
	Toolset       tool.Toolset      // Dynamic toolset for runtime tool discovery
	Middleware    []tool.Middleware // Middleware to apply to the executor
	ModelTarget   string            // Target node to route back to (default: "model")
}

// ToolNodeOption configures a ToolNodeConfig.
type ToolNodeOption func(*ToolNodeConfig)

// WithNodeToolResultLimit sets a positive aggregate body limit for a tool node.
// The default is 64 KiB. Agent middleware sees projected strings on success.
func WithNodeToolResultLimit(maxBytes int) ToolNodeOption {
	return func(c *ToolNodeConfig) { c.resultLimit = maxBytes }
}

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
// error or forward the complete, unchanged batch exactly once and return
// its receipts intact. Middleware must wait for the executor to finish.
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
// Direct nodes enforce the default limits in [WithToolBatchLimits] before
// invoking middleware or a sequential or parallel executor.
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
		resultLimit: defaultResultLimit,
		batch:       defaultToolBatchLimits(),
		ModelTarget: "model",
	}

	for _, opt := range opts {
		opt(cfg)
	}

	if cfg.resultLimit <= 0 {
		return nil, errors.New("agent: tool result limit must be positive")
	}
	if (cfg.Executor == nil) == (cfg.Toolset == nil) {
		return nil, fmt.Errorf("agent: exactly one Executor or Toolset must be provided")
	}

	return func(ctx context.Context, scope graph.Scope) (*graph.Command, error) {
		if err := ctx.Err(); err != nil {
			return graph.Fail(err)
		}
		// Check the current deployment's limits on resume and before any
		// dynamic discovery, middleware or parallel executor can run.
		requested := extractToolCalls(scope)
		if err := cfg.batch.check(requested); err != nil {
			return graph.Fail(err)
		}
		calls := convertToolCalls(requested)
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
		results, err := cfg.dispatch(ctx, scope, registry, executor, calls)
		if err != nil {
			return graph.Fail(err)
		}
		toolMessages := resultsToMessages(results)
		if cfg.beforeExecute != nil {
			review.Complete(ctx)
		}

		return graph.ReplyAll(toolMessages...).To(cfg.ModelTarget)
	}, nil
}

// A custom executor may forget to promote an interruption to a batch error.
// Never invite another model turn on an incomplete or uncertain receipt.
func validateReceipts(ctx context.Context, calls []tool.Call, results []tool.ExecutionResult, reviewed bool) error {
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
		if outcome := localOutcome(r.Error); outcome == checkpoint.Unknown || outcome == checkpoint.Skipped || reviewed && outcome == checkpoint.Failed {
			return r.Error
		}
	}
	return nil
}

// dispatch rechecks authority at the last forwarding boundary. The original
// node context owns the checkpoint, including when middleware sets a deadline.
func (cfg *ToolNodeConfig) dispatch(ctx context.Context, scope graph.Scope, registry map[string]tool.Tool, executor tool.Executor, calls []tool.Call) ([]tool.ExecutionResult, error) {
	reviewed := cfg.beforeExecute != nil
	var statuses []checkpoint.Outcome
	forward := func(child context.Context) ([]tool.ExecutionResult, error) {
		if err := child.Err(); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if reviewed {
			if err := cfg.beforeExecute(child, scope, calls, registry); err != nil {
				return nil, err
			}
			if err := child.Err(); err != nil {
				return nil, err
			}
			if err := review.Begin(ctx, len(calls)); err != nil {
				return nil, err
			}
		}
		receipts, err := executor.Execute(child, calls)
		if reviewed {
			// Freeze local outcomes before exposing mutable receipts to middleware.
			statuses = localOutcomes(calls, receipts)
		}
		return prepareResults(child, calls, receipts, err, reviewed, cfg.resultLimit)
	}
	var results []tool.ExecutionResult
	var err error
	if len(cfg.Middleware) == 0 {
		results, err = forward(ctx)
	} else {
		results, err = cfg.withMiddleware(ctx, calls, forward)
	}
	if err == nil {
		err = ctx.Err()
	}
	if statuses != nil && err != nil && ctx.Err() == nil {
		err = errors.Join(err, review.Fail(ctx, statuses))
	}
	return results, err
}

// withMiddleware returns only receipts observed at the executor. Capture their
// contents before application middleware can edit or replace the returned slice.
func (cfg *ToolNodeConfig) withMiddleware(ctx context.Context, calls []tool.Call, forward func(context.Context) ([]tool.ExecutionResult, error)) ([]tool.ExecutionResult, error) {
	var attempted, invalid atomic.Bool
	var observed []tool.ExecutionResult
	var dispatchErr error
	rejected := errors.New("agent: middleware must dispatch the batch unchanged exactly once and preserve receipts")
	if cfg.beforeExecute != nil {
		rejected = fmt.Errorf("%w: %w", ErrProposalChanged, rejected)
	}
	done := make(chan struct{})
	guard := tool.WrapFunc(func(child context.Context, requested []tool.Call) ([]tool.ExecutionResult, error) {
		if attempted.Swap(true) {
			invalid.Store(true)
			return nil, rejected
		}
		defer close(done)
		if !slices.Equal(calls, requested) {
			invalid.Store(true)
			return nil, rejected
		}
		receipts, err := forward(child)
		dispatchErr = err
		observed = slices.Clone(receipts)
		return receipts, err
	})
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	results, err := tool.Chain(guard, cfg.Middleware...).Execute(child, slices.Clone(calls))
	if !attempted.Swap(true) { // seal the guard against delayed calls
		if err == nil {
			err = rejected
		}
		return nil, err
	}
	select {
	case <-done:
	default:
		// A middleware returned early. Drain any in-flight call before
		// releasing ownership of this job or inspecting its receipts.
		cancel()
		<-done
		invalid.Store(true)
	}
	if invalid.Load() {
		err = errors.Join(err, rejected)
	}
	if err == nil && dispatchErr == nil {
		if pos := changedReceipt(observed, results); pos >= 0 {
			err = errors.Join(rejected, &ToolResultError{pos, "changed", cfg.resultLimit})
		}
	}
	return observed, preserveCauses(err, dispatchErr, observed)
}

func changedReceipt(before, after []tool.ExecutionResult) int {
	for i := range min(len(before), len(after)) {
		if !sameReceipt(before[i], after[i]) {
			return i
		}
	}
	if len(before) != len(after) {
		return min(len(before), len(after))
	}
	return -1
}

func sameReceipt(before, after tool.ExecutionResult) bool {
	if before.ToolCallID != after.ToolCallID || before.ToolName != after.ToolName {
		return false
	}
	body, ok := after.Result.(string)
	return ok && before.Result == body && errors.Is(after.Error, before.Error) && errors.Is(before.Error, after.Error)
}

// Preserve executor faults even if middleware replaced the whole batch error.
// A custom executor may also report an error only on the affected call.
func preserveCauses(err, dispatchErr error, observed []tool.ExecutionResult) error {
	if dispatchErr != nil && !errors.Is(err, dispatchErr) {
		err = errors.Join(dispatchErr, err)
	}
	if err != nil {
		for _, r := range observed {
			if r.Error == nil || errors.Is(err, r.Error) || dispatchErr != nil && errors.Is(r.Error, tool.ErrSkipped) {
				continue
			}
			err = errors.Join(err, r.Error)
		}
	}
	return err
}

func localOutcomes(calls []tool.Call, results []tool.ExecutionResult) []checkpoint.Outcome {
	outcomes := make([]checkpoint.Outcome, len(calls))
	for i, call := range calls {
		if i >= len(results) || results[i].ToolCallID != call.ID || results[i].ToolName != call.Name {
			outcomes[i] = checkpoint.Unknown
			continue
		}
		outcomes[i] = localOutcome(results[i].Error)
	}
	return outcomes
}

func localOutcome(err error) checkpoint.Outcome {
	switch {
	case err == nil:
		return checkpoint.Returned
	case errors.Is(err, tool.ErrOutcomeUnknown):
		return checkpoint.Unknown
	case errors.Is(err, tool.ErrSkipped):
		return checkpoint.Skipped
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return checkpoint.Unknown
	default:
		return checkpoint.Failed
	}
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

// Projection and identity validation finish before publishing any message.
func resultsToMessages(results []tool.ExecutionResult) []message.Message {
	messages := make([]message.Message, len(results))
	for i, r := range results {
		messages[i] = message.NewToolMessage(r.ToolCallID, r.Result.(string))
	}
	return messages
}
