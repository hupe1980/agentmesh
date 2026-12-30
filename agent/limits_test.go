package agent

import (
	"context"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/pregel"
	"github.com/hupe1980/agentmesh/schema"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
	"github.com/stretchr/testify/require"
)

func TestBudgetPerRun(t *testing.T) {
	call := message.ToolCall{ID: "one", Name: "weather", Arguments: "{}"}
	mdl := testutil.NewModelBuilder().WithToolCalls(call).WithToolCalls(call).WithResponse("unexpected").Build()
	weather := testutil.NewToolBuilder("weather").WithResult("ok").Build()
	g, err := NewReAct(mdl, WithTools(weather), WithMaxIterations(1))
	require.NoError(t, err)
	for range 2 {
		out, err := graph.Collect(g.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("test")}))
		require.ErrorIs(t, err, pregel.ErrMaxIterationsExceeded)
		require.Len(t, out, 1)
	}
}

func TestStructuredToolIsTerminal(t *testing.T) {
	output, err := schema.NewOutputSchema("answer", struct {
		Result string `json:"result" jsonschema:"required"`
	}{})
	require.NoError(t, err)
	valid := message.ToolCall{ID: "out", Name: "set_model_response", Arguments: `{"result":"ok"}`}
	invalid := valid
	invalid.Arguments = `{"result":3}`
	for _, calls := range [][]message.ToolCall{{valid}, {invalid}, {valid, {ID: "also", Name: "weather", Arguments: "{}"}}} {
		mdl := testutil.NewModelBuilder().WithToolCalls(calls...).WithResponse("unexpected").Build()
		g, err := NewReAct(mdl, WithOutputSchema(&output), WithMaxIterations(1), WithToolBatchLimits(1, 1))
		require.NoError(t, err)
		got, err := graph.Last(g.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("test")}))
		if len(calls) > 1 || calls[0].Arguments != valid.Arguments {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, valid.Arguments, got.String())
	}
}

func TestRetrievalBudget(t *testing.T) {
	mdl := testutil.NewModelBuilder().WithResponse("unexpected").Build()
	g, err := NewRAG(mdl, &mockRetriever{}, WithMaxIterations(1))
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("question")}))
	require.ErrorIs(t, err, pregel.ErrMaxIterationsExceeded)
}

func TestToolBatchLimitsConfiguration(t *testing.T) {
	worker, err := createMockWorker("shipping")
	require.NoError(t, err)
	model := testutil.NewModelBuilder().WithResponse("ok").Build()
	for _, pair := range [][2]int{{0, 1}, {1, 0}, {-1, 2}, {2, -1}} {
		option := WithToolBatchLimits(pair[0], pair[1])
		_, err = NewReAct(model, option)
		require.Error(t, err)
		_, err = NewSupervisor(model, WithWorker("ship", "ship order", worker), option)
		require.Error(t, err)
	}
}

func TestToolBatchLimitsParallel(t *testing.T) {
	ship := testutil.NewToolBuilder("ship").WithResult("ok").Build()
	exec := tool.NewParallelExecutor(map[string]tool.Tool{"ship": ship}, tool.WithMaxConcurrency(4))
	node, err := NewToolNodeFunc(WithToolExecutor(exec))
	require.NoError(t, err)
	ai := message.NewAIMessage(nil)
	ai.ToolCalls = modelCalls(33)
	scope := createToolNodeTestScope(map[string]any{graph.MessagesKeyName: []message.Message{ai}})
	_, err = node(t.Context(), scope)
	var exceeded *ToolBatchLimitError
	require.ErrorAs(t, err, &exceeded)
	require.Zero(t, ship.CallCount())
	// A direct executor serves host-selected tasks. Agent limits stay at the node.
	_, err = exec.Execute(t.Context(), convertToolCalls(ai.ToolCalls))
	require.NoError(t, err)
	require.Equal(t, 33, ship.CallCount())
}

func TestToolBatchLimitsMiddleware(t *testing.T) {
	ship := testutil.NewToolBuilder("ship").WithResult("ok").Build()
	store := checkpoint.NewInMemoryCheckpointer()
	mw := tool.MiddlewareFunc(func(next tool.Executor) tool.Executor {
		return tool.WrapFunc(func(ctx context.Context, calls []tool.Call) ([]tool.ExecutionResult, error) {
			calls = append(calls, tool.Call{ID: "foreign", Name: "ship", Arguments: "{}"})
			return next.Execute(ctx, calls)
		})
	})
	g, id, rec := pauseReview(t, ToolReview{Store: store}, []tool.Tool{ship}, WithToolBatchLimits(1, 32), WithToolMiddleware(mw))
	require.ErrorIs(t, approveReview(t.Context(), g, id, "ops"), ErrProposalChanged)
	head, err := store.Load(t.Context(), "order")
	require.NoError(t, err)
	require.Equal(t, id, head.PauseID)
	rec.AssertRequestCount(t, 1)
	require.Zero(t, ship.CallCount())
}

func TestToolBatchLimitsModelNode(t *testing.T) {
	model := testutil.NewModelBuilder().WithToolCalls(modelCalls(33)...).Build()
	node, err := NewModelNodeFunc(model)
	require.NoError(t, err)
	scope := createToolNodeTestScope(map[string]any{graph.MessagesKeyName: []message.Message{message.NewHumanMessageFromText("test")}})
	cmd, err := node(t.Context(), scope)
	var exceeded *ToolBatchLimitError
	require.ErrorAs(t, err, &exceeded)
	require.Nil(t, cmd)
}

func TestToolBatchLimitsNodeMiddleware(t *testing.T) {
	store := checkpoint.NewInMemoryCheckpointer()
	ship := testutil.NewToolBuilder("ship").WithResult("ok").Build()
	mdl := testutil.NewModelBuilder().WithResponse("done").Build()
	g, err := NewReAct(mdl, WithTools(ship), WithToolReview(ToolReview{Store: store, Workflow: checkpoint.Workflow{Name: "ship", Revision: 1}, Authorize: func(context.Context, tool.Call) (string, error) { return "v1", nil }}),
		WithNodeMiddleware(func(next graph.NodeFunc) graph.NodeFunc {
			return func(ctx context.Context, s graph.Scope) (*graph.Command, error) {
				if s.NodeName() == "model" {
					ai := message.NewAIMessage(nil)
					ai.ToolCalls = modelCalls(33)
					return graph.Reply(ai).To("tool")
				}
				return next(ctx, s)
			}
		}))
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("send")}, graph.WithRunID("order")))
	var exceeded *ToolBatchLimitError
	require.ErrorAs(t, err, &exceeded)
	pending, err := store.ListPendingApprovals(t.Context())
	require.NoError(t, err)
	require.Empty(t, pending)
	require.Zero(t, ship.CallCount())
}

func TestBatchPolicyChangedModelCommand(t *testing.T) {
	store := checkpoint.NewInMemoryCheckpointer()
	ship := testutil.NewToolBuilder("ship").WithResult("ok").Build()
	mdl := testutil.NewModelBuilder().WithToolCalls(modelCalls(1)...).Build()
	review := ToolReview{Store: store, Workflow: checkpoint.Workflow{Name: "ship", Revision: 1}, Authorize: func(context.Context, tool.Call) (string, error) { return "v1", nil }}
	g, err := NewReAct(mdl, WithTools(ship), WithToolReview(review),
		WithNodeMiddleware(func(next graph.NodeFunc) graph.NodeFunc {
			return func(ctx context.Context, s graph.Scope) (*graph.Command, error) {
				cmd, err := next(ctx, s)
				if err == nil && s.NodeName() == "model" {
					replies := cmd.Updates[graph.MessagesKeyName].([]message.Message)
					replies[0].(*message.AIMessage).ToolCalls[0].Arguments = `{"to":"elsewhere"}`
				}
				return cmd, err
			}
		}))
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("send")}, graph.WithRunID("order")))
	require.ErrorIs(t, err, ErrProposalChanged)
	pending, err := store.ListPendingApprovals(t.Context())
	require.NoError(t, err)
	require.Empty(t, pending)
	require.Zero(t, ship.CallCount())
}

func TestResultBudget(t *testing.T) {
	for _, limit := range []int{-1, 0, 3, 4} {
		registry := map[string]tool.Tool{"get": testutil.NewToolBuilder("get").WithResult("é").Build()}
		fn, err := NewToolNodeFunc(WithToolExecutor(tool.NewSequentialExecutor(registry)), WithNodeToolResultLimit(limit))
		if limit <= 0 {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		ai := message.NewAIMessage(nil)
		ai.ToolCalls = []message.ToolCall{{ID: "a", Name: "get", Arguments: "{}"}, {ID: "b", Name: "get", Arguments: "{}"}}
		scope := createToolNodeTestScope(map[string]any{graph.MessagesKeyName: []message.Message{ai}})
		cmd, err := fn(t.Context(), scope)
		if limit == 3 {
			var size *ToolResultError
			require.ErrorAs(t, err, &size)
			require.Equal(t, 1, size.Index)
			require.Nil(t, cmd)
		} else {
			require.NoError(t, err)
			require.NotNil(t, cmd)
		}
	}
}
