package middleware

import (
	"context"
	"errors"
	"time"

	"github.com/hupe1980/agentmesh/internal/diagnostic"
	"github.com/hupe1980/agentmesh/logging"
	"github.com/hupe1980/agentmesh/tool"
)

// AuditMiddleware records batch counts and timing without inspecting payloads.
type AuditMiddleware struct{ logger logging.Logger }

// NewAuditMiddleware records operational summaries. A nil logger disables it.
func NewAuditMiddleware(logger logging.Logger) *AuditMiddleware {
	return &AuditMiddleware{logger: logger}
}

// Wrap flags receipt mismatches without altering the executor's response.
func (m *AuditMiddleware) Wrap(next tool.Executor) tool.Executor {
	if m.logger == nil {
		return next
	}
	return tool.WrapFunc(func(ctx context.Context, calls []tool.Call) ([]tool.ExecutionResult, error) {
		m.logger.Info("tool execution started", "count", len(calls))
		start := time.Now()
		results, err := next.Execute(ctx, calls)
		duration := time.Since(start)
		mismatch := len(results) != len(calls)
		cause := err
		failures := 0
		for i, r := range results {
			if i >= len(calls) || r.ToolCallID != calls[i].ID || r.ToolName != calls[i].Name {
				mismatch = true
			}
			if r.Error != nil {
				failures++
				if cause == nil || errors.Is(r.Error, tool.ErrOutcomeUnknown) {
					cause = r.Error
				}
			}
		}
		fields := []any{"count", len(calls), "receipts", len(results), "errors", failures,
			"mismatch", mismatch, "duration", duration, "failure", diagnostic.Class(cause)}
		if err != nil {
			m.logger.Error("tool execution failed", fields...)
		} else {
			m.logger.Info("tool execution completed", fields...)
		}
		return results, err
	})
}
