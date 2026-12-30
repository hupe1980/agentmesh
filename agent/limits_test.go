package agent

import (
	"testing"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/pregel"
	"github.com/hupe1980/agentmesh/schema"
	"github.com/hupe1980/agentmesh/testutil"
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
		g, err := NewReAct(mdl, WithOutputSchema(&output), WithMaxIterations(1))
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
