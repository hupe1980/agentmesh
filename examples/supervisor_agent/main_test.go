package main

import (
	"testing"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/stretchr/testify/require"
)

func TestSupervisorExample(t *testing.T) {
	rec := testutil.NewConversationRecorder()
	mdl := testutil.NewModelBuilder().WithRecorder(rec).
		WithToolCalls(message.ToolCall{ID: "one", Name: "handoff_to_math", Arguments: `{"task":"Find the derivative of x²."}`}).
		WithResponse("2x").WithResponse("The derivative is 2x.").Build()
	workflow, err := createSupervisor(mdl)
	require.NoError(t, err)
	input := []message.Message{message.NewHumanMessageFromText("Find the derivative of x².")}
	replies, err := graph.Collect(workflow.Run(t.Context(), input, graph.WithCommittedOnly()))
	require.NoError(t, err)
	rec.AssertRequestCount(t, 3)
	require.Len(t, replies, 3)
	require.Equal(t, "2x", replies[1].String())
	require.Equal(t, "The derivative is 2x.", replies[2].String())
}
