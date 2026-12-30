package middleware

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hupe1980/agentmesh/logging"
	"github.com/hupe1980/agentmesh/tool"
)

// mockLogger captures log entries for testing.
type mockLogger struct {
	entries []logEntry
}

type logEntry struct {
	level   string
	message string
	args    []any
}

func newMockLogger() *mockLogger {
	return &mockLogger{entries: make([]logEntry, 0)}
}

func (l *mockLogger) Debug(msg string, args ...any) {
	l.entries = append(l.entries, logEntry{level: "debug", message: msg, args: args})
}

func (l *mockLogger) Info(msg string, args ...any) {
	l.entries = append(l.entries, logEntry{level: "info", message: msg, args: args})
}

func (l *mockLogger) Warn(msg string, args ...any) {
	l.entries = append(l.entries, logEntry{level: "warn", message: msg, args: args})
}

func (l *mockLogger) Error(msg string, args ...any) {
	l.entries = append(l.entries, logEntry{level: "error", message: msg, args: args})
}

func (l *mockLogger) With(args ...any) logging.Logger {
	return l
}

var _ logging.Logger = (*mockLogger)(nil)

func TestNewAuditMiddleware(t *testing.T) {
	t.Parallel()

	t.Run("creates audit middleware with logger", func(t *testing.T) {
		t.Parallel()

		logger := newMockLogger()
		mw := NewAuditMiddleware(logger)
		require.NotNil(t, mw)
		assert.Equal(t, logger, mw.logger)
	})

	t.Run("creates audit middleware with nil logger", func(t *testing.T) {
		t.Parallel()

		mw := NewAuditMiddleware(nil)
		require.NotNil(t, mw)
		assert.Nil(t, mw.logger)
	})
}

func TestAuditMiddleware_Wrap(t *testing.T) {
	t.Parallel()

	t.Run("logs execution start and completion", func(t *testing.T) {
		t.Parallel()

		logger := newMockLogger()
		mw := NewAuditMiddleware(logger)
		exec := mw.Wrap(mockToolExecutor("success"))

		calls := []tool.Call{
			{ID: "1", Name: "test_tool", Arguments: `{"input": "test"}`},
		}

		results, err := exec.Execute(context.Background(), calls)
		require.NoError(t, err)
		require.Len(t, results, 1)

		// Should have 2 log entries: start and completion
		require.Len(t, logger.entries, 2)
		assert.Equal(t, "info", logger.entries[0].level)
		assert.Equal(t, "tool execution started", logger.entries[0].message)
		assert.Equal(t, "info", logger.entries[1].level)
		assert.Equal(t, "tool execution completed", logger.entries[1].message)
	})

	t.Run("logs error on execution failure", func(t *testing.T) {
		t.Parallel()

		logger := newMockLogger()
		mw := NewAuditMiddleware(logger)
		exec := mw.Wrap(erroringToolExecutor(assert.AnError))

		calls := []tool.Call{
			{ID: "1", Name: "test_tool", Arguments: `{}`},
		}

		_, err := exec.Execute(context.Background(), calls)
		require.Error(t, err)

		// Should have start log and error log
		require.Len(t, logger.entries, 2)
		assert.Equal(t, "info", logger.entries[0].level)
		assert.Equal(t, "error", logger.entries[1].level)
		assert.Equal(t, "tool execution failed", logger.entries[1].message)
	})

	t.Run("handles multiple tool calls", func(t *testing.T) {
		t.Parallel()

		logger := newMockLogger()
		mw := NewAuditMiddleware(logger)
		exec := mw.Wrap(mockToolExecutor("result"))

		calls := []tool.Call{
			{ID: "1", Name: "tool_a", Arguments: `{}`},
			{ID: "2", Name: "tool_b", Arguments: `{}`},
			{ID: "3", Name: "tool_c", Arguments: `{}`},
		}

		results, err := exec.Execute(context.Background(), calls)
		require.NoError(t, err)
		require.Len(t, results, 3)

		// Check start log contains count
		assert.Equal(t, "tool execution started", logger.entries[0].message)
	})

	t.Run("works without logger", func(t *testing.T) {
		t.Parallel()

		mw := NewAuditMiddleware(nil)
		exec := mw.Wrap(mockToolExecutor("success"))

		calls := []tool.Call{
			{ID: "1", Name: "test_tool", Arguments: `{}`},
		}

		results, err := exec.Execute(context.Background(), calls)
		require.NoError(t, err)
		require.Len(t, results, 1)
		assert.Equal(t, "success", results[0].Result)
	})

	t.Run("logs tool result errors in completion", func(t *testing.T) {
		t.Parallel()

		logger := newMockLogger()
		mw := NewAuditMiddleware(logger)
		exec := mw.Wrap(toolExecutorWithResultError(assert.AnError))

		calls := []tool.Call{
			{ID: "1", Name: "test_tool", Arguments: `{}`},
		}

		results, err := exec.Execute(context.Background(), calls)
		require.NoError(t, err)
		require.Len(t, results, 1)
		require.Error(t, results[0].Error)

		// Should still log completion (not error level)
		assert.Equal(t, "info", logger.entries[1].level)
		assert.Equal(t, "tool execution completed", logger.entries[1].message)
	})
}

// erroringToolExecutor creates a tool executor that returns an error.
func erroringToolExecutor(err error) tool.Executor {
	return tool.WrapFunc(func(_ context.Context, _ []tool.Call) ([]tool.ExecutionResult, error) {
		return nil, err
	})
}

// toolExecutorWithResultError creates a tool executor that returns results with errors.
func toolExecutorWithResultError(err error) tool.Executor {
	return tool.WrapFunc(func(_ context.Context, calls []tool.Call) ([]tool.ExecutionResult, error) {
		results := make([]tool.ExecutionResult, len(calls))
		for i, call := range calls {
			results[i] = tool.ExecutionResult{
				ToolCallID: call.ID,
				ToolName:   call.Name,
				Error:      err,
			}
		}
		return results, nil
	})
}

type serializationTrap struct {
	attempts int
	payload  string
}

func (s *serializationTrap) MarshalJSON() ([]byte, error) {
	s.attempts++
	return []byte(s.payload), nil
}

func TestAuditPrivacy(t *testing.T) {
	logger := newMockLogger()
	trap := &serializationTrap{payload: `"private-result` + strings.Repeat("x", 1<<20) + `"`}
	calls := []tool.Call{{ID: "private-id", Name: "lookup", Arguments: "private-argument"}}
	exec := NewAuditMiddleware(logger).Wrap(tool.WrapFunc(func(context.Context, []tool.Call) ([]tool.ExecutionResult, error) {
		return []tool.ExecutionResult{{ToolCallID: "private-id", ToolName: "lookup", Result: trap}}, nil
	}))
	out, err := exec.Execute(t.Context(), calls)
	require.NoError(t, err)
	require.Same(t, trap, out[0].Result)
	require.Zero(t, trap.attempts)
	require.NotContains(t, fmt.Sprint(logger.entries), "private")
}

func TestAuditMismatch(t *testing.T) {
	a := tool.ExecutionResult{ToolCallID: "a", ToolName: "lookup"}
	b := tool.ExecutionResult{ToolCallID: "b", ToolName: "lookup"}
	calls := []tool.Call{{ID: "a", Name: "lookup"}, {ID: "b", Name: "lookup"}}
	for _, results := range [][]tool.ExecutionResult{{a, b}, {a}, {b, a}, {a, b, a}, {a, a}, {a, {ToolCallID: "b", ToolName: "other"}}} {
		logger := newMockLogger()
		exec := NewAuditMiddleware(logger).Wrap(tool.WrapFunc(func(context.Context, []tool.Call) ([]tool.ExecutionResult, error) { return results, nil }))
		out, err := exec.Execute(t.Context(), calls)
		require.NoError(t, err)
		require.Same(t, &results[0], &out[0])
		require.Len(t, logger.entries, 2)
		mismatch := len(results) != 2 || results[0].ToolCallID != "a" || results[1].ToolCallID != "b" || results[1].ToolName != "lookup"
		require.Contains(t, fmt.Sprint(logger.entries[1].args), fmt.Sprint("mismatch ", mismatch))
	}
}

func BenchmarkAudit(b *testing.B) {
	for _, n := range []int{1, 1 << 20} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			calls := []tool.Call{{ID: "a", Name: "lookup"}}
			exec := NewAuditMiddleware(logging.NoopLogger{}).Wrap(mockToolExecutor(strings.Repeat("x", n)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := exec.Execute(b.Context(), calls); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
