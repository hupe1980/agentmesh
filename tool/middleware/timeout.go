package middleware

import (
	"context"
	"errors"
	"time"

	"github.com/hupe1980/agentmesh/tool"
)

// TimeoutMiddleware gives the whole batch one deadline.
type TimeoutMiddleware struct {
	timeout time.Duration
}

// NewTimeoutMiddleware creates a cooperative timeout. Tools must observe
// cancellation. A function ignoring its context can delay return indefinitely.
func NewTimeoutMiddleware(timeout time.Duration) *TimeoutMiddleware {
	return &TimeoutMiddleware{timeout: timeout}
}

// Wrap waits for the executor to finish cleanup. A timeout is a terminal batch
// error even when the wrapped executor ignores the cancellation.
func (m *TimeoutMiddleware) Wrap(next tool.Executor) tool.Executor {
	return tool.WrapFunc(func(ctx context.Context, calls []tool.Call) ([]tool.ExecutionResult, error) {
		ctx, cancel := context.WithTimeout(ctx, m.timeout)
		defer cancel()
		if err := ctx.Err(); err != nil {
			return skippedResults(calls, err), err
		}
		results, err := next.Execute(ctx, calls)
		if cause := ctx.Err(); cause != nil {
			if !errors.Is(err, cause) {
				err = errors.Join(cause, err)
			}
			// A custom executor may return partial results on cancellation.
			// Keep confirmed receipts. The rest might have reached the service.
			settled := make([]tool.ExecutionResult, len(calls))
			for i, call := range calls {
				if i < len(results) && results[i].ToolCallID == call.ID && results[i].ToolName == call.Name {
					settled[i] = results[i]
				} else {
					settled[i] = tool.ExecutionResult{ToolCallID: call.ID, ToolName: call.Name, Error: errors.Join(tool.ErrOutcomeUnknown, cause)}
				}
			}
			return settled, err
		}
		return results, err
	})
}

func skippedResults(calls []tool.Call, reason error) []tool.ExecutionResult {
	results := make([]tool.ExecutionResult, len(calls))
	for i, call := range calls {
		results[i] = tool.ExecutionResult{ToolCallID: call.ID, ToolName: call.Name, Error: errors.Join(tool.ErrSkipped, reason)}
	}
	return results
}
