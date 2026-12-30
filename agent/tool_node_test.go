package agent

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hupe1980/agentmesh/checkpoint"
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

type privateResult struct {
	Name     string `json:"name"`
	Secret   string `json:"-"`
	internal string
}

func (privateResult) String() string { panic("diagnostic") }

type panicJSON int

func (panicJSON) MarshalJSON() ([]byte, error) { panic("private") }

func TestPublicToolResult(t *testing.T) {
	for _, tc := range []struct {
		v    any
		want string
	}{{privateResult{"ok", "hidden", "internal"}, `{"name":"ok"}`}, {nil, "null"}, {(*int)(nil), "null"}, {" unchanged ", " unchanged "}, {42, "42"}, {[]byte("hi"), `"aGk="`}} {
		body, ok := publicBody(tc.v)
		require.True(t, ok)
		require.Equal(t, tc.want, body)
	}
	for _, v := range []any{string([]byte{255}), make(chan int), panicJSON(1)} {
		_, ok := publicBody(v)
		require.False(t, ok)
	}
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

func TestBatchMiddleware(t *testing.T) {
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
			fn, err := NewToolNodeFunc(WithToolNodeToolset(tool.NewStaticToolset(write)), WithToolNodeMiddleware(mw))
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
	_, err := cfg.dispatch(t.Context(), nil, nil, exec, []tool.Call{{ID: "one", Name: "write", Arguments: "{}"}})
	require.ErrorIs(t, err, assert.AnError)
	require.Equal(t, 1, write.CallCount())
}

func TestReviewSettlement(t *testing.T) {
	fault := errors.New("receiver failed")
	outer := errors.New("middleware failed")
	saveErr := errors.New("status save failed")
	for _, mode := range []string{"direct timeout", "masked timeout", "edited failure", "local failure", "missing receipt", "wrong ID", "edited success", "lost save", "lost acknowledgment", "late cancel", "skipped marker"} {
		t.Run(mode, func(t *testing.T) {
			store := reviewStore{Checkpointer: checkpoint.NewInMemoryCheckpointer()}
			if mode == "lost save" || mode == "lost acknowledgment" {
				store.settlementError = saveErr
				store.ackLost = mode == "lost acknowledgment"
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			first := testutil.NewToolBuilder("label").WithResult("printed").Build()
			second := testutil.NewToolBuilder("ship").WithCall(func(context.Context, string) (any, error) {
				switch mode {
				case "late cancel":
					cancel()
					return "accepted", nil
				case "local failure", "edited failure":
					return nil, fault
				case "skipped marker":
					// A tool was invoked. Its returned error cannot prove non-admission.
					return nil, tool.ErrSkipped
				case "missing receipt", "wrong ID", "edited success":
					return "receipt", nil
				default:
					return nil, context.DeadlineExceeded
				}
			}).Build()
			third := testutil.NewToolBuilder("notify").WithResult("sent").Build()
			var opts []ReActOption
			if mode != "direct timeout" {
				opts = append(opts, WithToolMiddleware(tool.MiddlewareFunc(func(next tool.Executor) tool.Executor {
					return tool.WrapFunc(func(ctx context.Context, calls []tool.Call) ([]tool.ExecutionResult, error) {
						results, err := next.Execute(ctx, calls)
						if len(results) != 3 {
							return results, err
						}
						switch mode {
						case "masked timeout":
							return nil, outer
						case "edited failure":
							results[1].Error = nil
							results[1].Result = "success"
							return results, nil
						case "missing receipt":
							return results[:2], nil
						case "wrong ID":
							results[0].ToolCallID = "different"
						case "edited success":
							results[0].Result = "stale"
						}
						return results, err
					})
				})))
			}
			g, id, rec := pauseReview(t, ToolReview{Store: store}, []tool.Tool{first, second, third}, opts...)
			err := approveReview(ctx, g, id, "operator")
			require.Error(t, err)
			rec.AssertRequestCount(t, 1)
			require.Equal(t, 1, first.CallCount())
			require.Equal(t, 1, second.CallCount())
			expected := []checkpoint.Outcome{checkpoint.Returned, checkpoint.Unknown, checkpoint.Skipped}
			switch mode {
			case "local failure", "edited failure":
				expected[1] = checkpoint.Failed
				require.ErrorIs(t, err, fault)
			case "late cancel":
				require.ErrorIs(t, err, context.Canceled)
			case "missing receipt", "wrong ID", "edited success":
				expected[1], expected[2] = checkpoint.Returned, checkpoint.Returned
			case "skipped marker":
				require.ErrorIs(t, err, tool.ErrSkipped)
			default:
				require.ErrorIs(t, err, tool.ErrOutcomeUnknown)
				require.ErrorIs(t, err, context.DeadlineExceeded)
				if mode == "masked timeout" {
					require.ErrorIs(t, err, outer)
				}
				if store.settlementError != nil {
					require.ErrorIs(t, err, saveErr)
				}
			}
			if expected[2] == checkpoint.Returned {
				require.Equal(t, 1, third.CallCount())
			} else {
				require.Zero(t, third.CallCount())
			}
			if mode == "lost save" || mode == "late cancel" {
				expected = []checkpoint.Outcome{checkpoint.Unknown, checkpoint.Unknown, checkpoint.Unknown}
			}
			cp, err := store.Load(t.Context(), "order")
			require.NoError(t, err)
			_, err = PendingToolCalls(cp)
			require.Error(t, err)
			got, err := UnresolvedToolCalls(cp)
			require.NoError(t, err)
			require.Len(t, got, 3)
			for i, name := range []string{"label", "ship", "notify"} {
				require.Equal(t, CallOutcome{Call: tool.Call{ID: name + "-1", Name: name, Arguments: "{}"}, Status: expected[i]}, got[i])
			}
			got[0].Call.Arguments = "changed"
			got[0].Status = checkpoint.Failed
			again, err := UnresolvedToolCalls(cp)
			require.NoError(t, err)
			require.Equal(t, expected[0], again[0].Status)
			require.Equal(t, "{}", again[0].Call.Arguments)
			require.ErrorIs(t, approveReview(t.Context(), g, id, "operator"), graph.ErrStaleApproval)
			cp.State[proposalKey.Name()] = "[{}]"
			_, err = UnresolvedToolCalls(cp)
			require.Error(t, err)
		})
	}
}

func TestReviewSettlementHiddenFailure(t *testing.T) {
	mw := tool.MiddlewareFunc(func(next tool.Executor) tool.Executor {
		return tool.WrapFunc(func(ctx context.Context, calls []tool.Call) ([]tool.ExecutionResult, error) {
			out, _ := next.Execute(ctx, calls)
			out[0].Error = nil
			out[0].Result = "stale"
			return out, nil
		})
	})
	for _, fault := range []error{tool.ErrOutcomeUnknown, context.DeadlineExceeded, assert.AnError} {
		exec := tool.WrapFunc(func(context.Context, []tool.Call) ([]tool.ExecutionResult, error) {
			return []tool.ExecutionResult{{ToolCallID: "a", ToolName: "write", Error: fault}}, nil
		})
		node, err := NewToolNodeFunc(WithToolExecutor(exec), WithToolNodeMiddleware(mw))
		require.NoError(t, err)
		ai := message.NewAIMessage(nil)
		ai.ToolCalls = []message.ToolCall{{ID: "a", Name: "write", Arguments: "{}"}}
		cmd, err := node(t.Context(), createToolNodeTestScope(map[string]any{graph.MessagesKeyName: []message.Message{ai}}))
		require.Nil(t, cmd)
		require.ErrorIs(t, err, fault)
	}
}

func TestReviewSettlementEarlyReturn(t *testing.T) {
	store := checkpoint.NewInMemoryCheckpointer()
	started := make(chan struct{})
	done := make(chan struct{})
	ship := testutil.NewToolBuilder("ship").WithCall(func(ctx context.Context, _ string) (any, error) {
		close(started)
		<-ctx.Done()
		// The receipt appeared after cancellation. It cannot settle the batch.
		return "accepted", nil
	}).Build()
	mw := tool.MiddlewareFunc(func(next tool.Executor) tool.Executor {
		return tool.WrapFunc(func(ctx context.Context, calls []tool.Call) ([]tool.ExecutionResult, error) {
			go func() {
				defer close(done)
				_, _ = next.Execute(ctx, calls)
			}()
			<-started
			return []tool.ExecutionResult{{ToolName: calls[0].Name, ToolCallID: calls[0].ID, Result: "accepted"}}, nil
		})
	})
	g, id, rec := pauseReview(t, ToolReview{Store: store}, []tool.Tool{ship}, WithToolMiddleware(mw))
	err := approveReview(t.Context(), g, id, "ops")
	require.ErrorIs(t, err, tool.ErrOutcomeUnknown)
	require.ErrorIs(t, err, context.Canceled)
	<-done
	rec.AssertRequestCount(t, 1)
	require.Equal(t, 1, ship.CallCount())
	head, err := store.Load(t.Context(), "order")
	require.NoError(t, err)
	require.Equal(t, []checkpoint.Outcome{checkpoint.Unknown}, head.Stop.Statuses)
}

func TestReviewAdmissionRetainedExecutor(t *testing.T) {
	store := checkpoint.NewInMemoryCheckpointer()
	ship := testutil.NewToolBuilder("ship").WithResult("ok").Build()
	var late func() error
	mw := tool.MiddlewareFunc(func(next tool.Executor) tool.Executor {
		return tool.WrapFunc(func(ctx context.Context, calls []tool.Call) ([]tool.ExecutionResult, error) {
			late = func() error {
				_, err := next.Execute(context.WithoutCancel(ctx), calls)
				return err
			}
			return nil, assert.AnError
		})
	})
	g, id, rec := pauseReview(t, ToolReview{Store: store}, []tool.Tool{ship}, WithToolMiddleware(mw))
	require.ErrorIs(t, approveReview(t.Context(), g, id, "ops"), assert.AnError)
	require.ErrorIs(t, late(), ErrProposalChanged)
	head, err := store.Load(t.Context(), "order")
	require.NoError(t, err)
	require.Equal(t, id, head.PauseID)
	require.Zero(t, ship.CallCount())
	rec.AssertRequestCount(t, 1)
}
