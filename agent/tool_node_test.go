package agent

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
	toolmw "github.com/hupe1980/agentmesh/tool/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewToolNodeFunc(t *testing.T) {
	t.Run("returns error when no executor or toolset provided", func(t *testing.T) {
		fn, err := NewToolNodeFunc()
		assert.Error(t, err)
		assert.Nil(t, fn)
		assert.Contains(t, err.Error(), "Executor or Toolset")
	})

	t.Run("creates function successfully with executor", func(t *testing.T) {
		registry := make(map[string]tool.Tool)
		executor := tool.NewSequentialExecutor(registry)

		fn, err := NewToolNodeFunc(WithToolExecutor(executor))
		require.NoError(t, err)
		assert.NotNil(t, fn)
	})

	t.Run("creates function successfully with toolset", func(t *testing.T) {
		toolset := tool.NewStaticToolset()

		fn, err := NewToolNodeFunc(WithToolNodeToolset(toolset))
		require.NoError(t, err)
		assert.NotNil(t, fn)
	})

	t.Run("with custom model target", func(t *testing.T) {
		registry := make(map[string]tool.Tool)
		executor := tool.NewSequentialExecutor(registry)

		fn, err := NewToolNodeFunc(WithToolExecutor(executor), WithModelTarget("custom_model"))
		require.NoError(t, err)
		assert.NotNil(t, fn)
	})
}

func TestToolNodeFunc_Execution(t *testing.T) {
	t.Run("routes to model when no message", func(t *testing.T) {
		registry := make(map[string]tool.Tool)
		executor := tool.NewSequentialExecutor(registry)

		fn, err := NewToolNodeFunc(WithToolExecutor(executor))
		require.NoError(t, err)

		scope := createToolNodeTestScope(map[string]any{
			graph.MessagesKeyName: []message.Message{},
		})

		cmd, err := fn(context.Background(), scope)
		require.NoError(t, err)
		require.NotNil(t, cmd)
		assert.Contains(t, cmd.Next, "model")
	})

	t.Run("routes to model when last message is not AI", func(t *testing.T) {
		registry := make(map[string]tool.Tool)
		executor := tool.NewSequentialExecutor(registry)

		fn, err := NewToolNodeFunc(WithToolExecutor(executor))
		require.NoError(t, err)

		scope := createToolNodeTestScope(map[string]any{
			graph.MessagesKeyName: []message.Message{
				message.NewHumanMessageFromText("Hello"),
			},
		})

		cmd, err := fn(context.Background(), scope)
		require.NoError(t, err)
		require.NotNil(t, cmd)
		assert.Contains(t, cmd.Next, "model")
	})

	t.Run("routes to model when AI message has no tool calls", func(t *testing.T) {
		registry := make(map[string]tool.Tool)
		executor := tool.NewSequentialExecutor(registry)

		fn, err := NewToolNodeFunc(WithToolExecutor(executor))
		require.NoError(t, err)

		scope := createToolNodeTestScope(map[string]any{
			graph.MessagesKeyName: []message.Message{
				message.NewAIMessageFromText("No tools needed"),
			},
		})

		cmd, err := fn(context.Background(), scope)
		require.NoError(t, err)
		require.NotNil(t, cmd)
		assert.Contains(t, cmd.Next, "model")
	})

	t.Run("routes to custom target", func(t *testing.T) {
		registry := make(map[string]tool.Tool)
		executor := tool.NewSequentialExecutor(registry)

		fn, err := NewToolNodeFunc(WithToolExecutor(executor), WithModelTarget("custom_node"))
		require.NoError(t, err)

		scope := createToolNodeTestScope(map[string]any{
			graph.MessagesKeyName: []message.Message{
				message.NewHumanMessageFromText("Hello"),
			},
		})

		cmd, err := fn(context.Background(), scope)
		require.NoError(t, err)
		require.NotNil(t, cmd)
		assert.Contains(t, cmd.Next, "custom_node")
	})
}

func TestFormatToolResult(t *testing.T) {
	t.Run("formats nil as 'null'", func(t *testing.T) {
		result := formatToolResult(nil)
		assert.Equal(t, "null", result)
	})

	t.Run("returns string as-is", func(t *testing.T) {
		result := formatToolResult("test string")
		assert.Equal(t, "test string", result)
	})

	t.Run("calls String() on Stringer types", func(t *testing.T) {
		obj := customStringer{value: "test"}
		result := formatToolResult(obj)
		assert.Equal(t, "CustomStringer[test]", result)
	})

	t.Run("formats numbers", func(t *testing.T) {
		result := formatToolResult(42)
		assert.Equal(t, "42", result)

		result = formatToolResult(3.14)
		assert.Equal(t, "3.14", result)
	})

	t.Run("formats booleans", func(t *testing.T) {
		result := formatToolResult(true)
		assert.Equal(t, "true", result)

		result = formatToolResult(false)
		assert.Equal(t, "false", result)
	})

	t.Run("formats maps", func(t *testing.T) {
		data := map[string]any{
			"temperature": 21,
			"condition":   "sunny",
		}
		result := formatToolResult(data)
		assert.Contains(t, result, "temperature")
		assert.Contains(t, result, "sunny")
	})

	t.Run("formats structs", func(t *testing.T) {
		type Response struct {
			Status  string
			Code    int
			Success bool
		}
		data := Response{Status: "ok", Code: 200, Success: true}
		result := formatToolResult(data)
		assert.Contains(t, result, "ok")
		assert.Contains(t, result, "200")
	})

	t.Run("formats slices", func(t *testing.T) {
		data := []string{"apple", "banana", "cherry"}
		result := formatToolResult(data)
		assert.Contains(t, result, "apple")
		assert.Contains(t, result, "banana")
		assert.Contains(t, result, "cherry")
	})

	t.Run("formats empty string", func(t *testing.T) {
		result := formatToolResult("")
		assert.Equal(t, "", result)
	})
}

// customStringer implements fmt.Stringer for testing
type customStringer struct {
	value string
}

func (cs customStringer) String() string {
	return fmt.Sprintf("CustomStringer[%s]", cs.value)
}

// createToolNodeTestScope creates a Scope for testing using BSPState
func createToolNodeTestScope(data map[string]any) graph.Scope {
	return testutil.NewTestScopeFromMap(data)
}

func TestToolNodeRejectsAmbiguousRegistration(t *testing.T) {
	first := testutil.NewToolBuilder("write").WithResult("ok").Build()
	other := testutil.NewToolBuilder("write").WithResult("other").Build()
	ai := message.NewAIMessage(nil)
	ai.ToolCalls = []message.ToolCall{{ID: "1", Name: "write", Arguments: "{}"}}
	scope := createToolNodeTestScope(map[string]any{graph.MessagesKeyName: []message.Message{ai}})
	for _, bad := range []tool.Tool{nil, other, (*testutil.MockTool)(nil)} {
		node, err := NewToolNodeFunc(WithToolNodeToolset(tool.NewStaticToolset(first, bad)))
		require.NoError(t, err)
		_, err = node(t.Context(), scope)
		require.Error(t, err)
		require.Zero(t, first.CallCount())
		require.Zero(t, other.CallCount())
	}
}

func TestTimeoutStopsAgent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		recorder := testutil.NewConversationRecorder()
		mdl := testutil.NewModelBuilder().WithRecorder(recorder).WithToolCalls(message.ToolCall{ID: "a", Name: "write", Arguments: "{}"}).WithResponse("unexpected second request").Build()
		write := testutil.NewToolBuilder("write").WithCall(func(ctx context.Context, _ string) (any, error) {
			<-ctx.Done()
			time.Sleep(time.Second)
			return nil, ctx.Err()
		}).Build()
		g, err := NewReAct(mdl, WithTools(write), WithToolMiddleware(toolmw.NewTimeoutMiddleware(time.Second)))
		require.NoError(t, err)
		_, err = graph.Collect(g.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("test")}))
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, 1, write.CallCount())
		recorder.AssertRequestCount(t, 1)
	})
}

func TestReviewedBatchMiddleware(t *testing.T) {
	for _, mode := range []string{"change", "duplicate", "skip", "untouched"} {
		t.Run(mode, func(t *testing.T) {
			write := testutil.NewToolBuilder("write").WithResult("ok").Build()
			ai := message.NewAIMessage(nil)
			ai.ToolCalls = []message.ToolCall{{ID: "1", Name: "write", Arguments: "{}"}}
			scope := createToolNodeTestScope(map[string]any{graph.MessagesKeyName: []message.Message{ai}})
			mw := tool.MiddlewareFunc(func(next tool.Executor) tool.Executor {
				return tool.WrapFunc(func(ctx context.Context, calls []tool.Call) ([]tool.ExecutionResult, error) {
					switch mode {
					case "change":
						calls[0].Arguments = `{"amount":17}`
					case "duplicate":
						_, _ = next.Execute(ctx, calls)
					case "skip":
						return []tool.ExecutionResult{{ToolCallID: "1", ToolName: "write"}}, nil
					}
					return next.Execute(ctx, calls)
				})
			})
			fn, err := NewToolNodeFunc(WithToolNodeToolset(tool.NewStaticToolset(write)), WithToolNodeMiddleware(mw), func(cfg *ToolNodeConfig) {
				cfg.beforeExecute = func(context.Context, graph.Scope, []tool.Call, map[string]tool.Tool) error { return nil }
			})
			require.NoError(t, err)
			_, err = fn(t.Context(), scope)
			if mode == "untouched" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			if mode == "duplicate" || mode == "untouched" {
				require.Equal(t, 1, write.CallCount())
			} else {
				require.Zero(t, write.CallCount())
			}
		})
	}
}

func TestToolNodeRejectsBrokenReceipts(t *testing.T) {
	ai := message.NewAIMessage(nil)
	ai.ToolCalls = []message.ToolCall{{ID: "a", Name: "write", Arguments: "{}"}}
	scope := createToolNodeTestScope(map[string]any{graph.MessagesKeyName: []message.Message{ai}})
	for name, results := range map[string][]tool.ExecutionResult{
		"missing":    nil,
		"wrong ID":   {{ToolCallID: "b", ToolName: "write"}},
		"wrong name": {{ToolCallID: "a", ToolName: "read"}},
		"timeout":    {{ToolCallID: "a", ToolName: "write", Error: context.DeadlineExceeded}},
		"uncertain":  {{ToolCallID: "a", ToolName: "write", Error: tool.ErrOutcomeUnknown}},
	} {
		t.Run(name, func(t *testing.T) {
			node, err := NewToolNodeFunc(WithToolExecutor(tool.WrapFunc(func(context.Context, []tool.Call) ([]tool.ExecutionResult, error) {
				return results, nil
			})))
			require.NoError(t, err)
			_, err = node(t.Context(), scope)
			require.Error(t, err)
			if len(results) > 0 && results[0].Error != nil {
				require.ErrorIs(t, err, results[0].Error)
			}
		})
	}
}

type scopeKey struct{}

type tenantTools map[string][]tool.Tool

func (ts tenantTools) ListTools(ctx context.Context, _ graph.ReadOnlyScope) ([]tool.Tool, error) {
	return ts[ctx.Value(scopeKey{}).(string)], nil
}

func (tenantTools) Close() error { return nil }

func TestToolDispatchScope(t *testing.T) {
	alpha := testutil.NewToolBuilder("lookup").WithResult("alpha").Build()
	beta := testutil.NewToolBuilder("lookup").WithResult("beta").Build()
	write := testutil.NewToolBuilder("write").WithResult("done").Build()
	node, err := NewToolNodeFunc(WithToolNodeToolset(tenantTools{"alpha": {alpha}, "beta": {beta}, "removed": {write}}), WithToolNodeMiddleware(toolmw.NewTimeoutMiddleware(time.Second), toolmw.NewCircuitBreakerMiddleware(3, time.Minute)))
	require.NoError(t, err)
	ai := message.NewAIMessage(nil)
	ai.ToolCalls = []message.ToolCall{{ID: "one", Name: "lookup", Arguments: "{}"}}
	scope := createToolNodeTestScope(map[string]any{graph.MessagesKeyName: []message.Message{ai}})
	for _, tenant := range []string{"alpha", "beta", "alpha"} {
		cmd, err := node(context.WithValue(t.Context(), scopeKey{}, tenant), scope)
		require.NoError(t, err)
		out := cmd.Updates[graph.MessagesKeyName].([]message.Message)
		require.Equal(t, tenant, out[0].Parts()[0].(message.TextPart).Text)
	}
	require.Equal(t, 2, alpha.CallCount())
	require.Equal(t, 1, beta.CallCount())
	ai.ToolCalls = append([]message.ToolCall{{ID: "two", Name: "write", Arguments: "{}"}}, ai.ToolCalls...)
	_, err = node(context.WithValue(t.Context(), scopeKey{}, "removed"), scope)
	require.Error(t, err)
	require.Zero(t, write.CallCount())
}

func TestToolDispatchRejectsReusedReceipt(t *testing.T) {
	read := testutil.NewToolBuilder("lookup").WithResult("actual").Build()
	cached := tool.MiddlewareFunc(func(tool.Executor) tool.Executor {
		return tool.WrapFunc(func(context.Context, []tool.Call) ([]tool.ExecutionResult, error) {
			return []tool.ExecutionResult{{ToolName: "lookup", ToolCallID: "one", Result: "old"}}, nil
		})
	})
	node, err := NewToolNodeFunc(WithToolNodeToolset(tool.NewStaticToolset(read)), WithToolNodeMiddleware(cached))
	require.NoError(t, err)
	ai := message.NewAIMessage(nil)
	ai.ToolCalls = []message.ToolCall{{ID: "one", Name: "lookup", Arguments: "{}"}}
	scope := createToolNodeTestScope(map[string]any{graph.MessagesKeyName: []message.Message{ai}})
	_, err = node(t.Context(), scope)
	require.Error(t, err)
	require.Zero(t, read.CallCount())
}

func TestToolDispatchRejectsStaleSuccessAfterFailure(t *testing.T) {
	write := testutil.NewToolBuilder("write").WithError(assert.AnError).Build()
	stale := tool.MiddlewareFunc(func(next tool.Executor) tool.Executor {
		return tool.WrapFunc(func(ctx context.Context, calls []tool.Call) ([]tool.ExecutionResult, error) {
			_, _ = next.Execute(ctx, calls)
			return []tool.ExecutionResult{{ToolName: "write", ToolCallID: "one", Result: "old"}}, nil
		})
	})
	cfg := ToolNodeConfig{Middleware: []tool.Middleware{stale}}
	exec := tool.NewExecutor(map[string]tool.Tool{"write": write})
	_, err := cfg.dispatch(t.Context(), exec, []tool.Call{{ID: "one", Name: "write", Arguments: "{}"}})
	require.ErrorIs(t, err, assert.AnError)
	require.Equal(t, 1, write.CallCount())
}
