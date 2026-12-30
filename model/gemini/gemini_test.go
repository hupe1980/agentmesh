package gemini

import (
	"encoding/json"
	"testing"

	"github.com/hupe1980/agentmesh/message"
	"github.com/stretchr/testify/require"
)

func TestReplayToolIdentity(t *testing.T) {
	ai := message.NewAIMessageFromText("")
	ai.ToolCalls = []message.ToolCall{{Name: "ship", ID: "c1", Arguments: `{"id":9007199254740993}`}}
	history, _, err := convertMessagesToGemini([]message.Message{ai, message.NewToolMessage("c1", "done")})
	require.NoError(t, err)
	require.Equal(t, json.Number("9007199254740993"), history[0].Parts[0].FunctionCall.Args["id"])
	reply := history[1].Parts[0].FunctionResponse
	require.Equal(t, "ship", reply.Name)
	require.Equal(t, "c1", reply.ID)
	ai.ToolCalls[0].Arguments = "{"
	_, _, err = convertMessagesToGemini([]message.Message{ai})
	require.Error(t, err)
}

func TestTextOnly(t *testing.T) {
	require.False(t, new(Model).Capabilities().Vision)
	_, _, err := convertMessagesToGemini([]message.Message{message.NewHumanMessage(message.Parts{message.FilePart{}})})
	require.Error(t, err)
}
