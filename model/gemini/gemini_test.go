package gemini

import (
	"context"
	"encoding/json"
	"iter"
	"testing"

	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/stretchr/testify/require"
	"google.golang.org/genai"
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

type repeatedTools struct{ reason genai.FinishReason }

func (r repeatedTools) GenerateContent(context.Context, string, []*genai.Content, *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error) {
	return &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{FinishReason: r.reason, Content: &genai.Content{Parts: []*genai.Part{
		{FunctionCall: &genai.FunctionCall{Name: "ship"}},
		{FunctionCall: &genai.FunctionCall{Name: "ship"}},
		{FunctionCall: &genai.FunctionCall{Name: "ship", ID: "ship"}},
	}}}}}, nil
}

func (r repeatedTools) GenerateContentStream(ctx context.Context, name string, in []*genai.Content, config *genai.GenerateContentConfig) iter.Seq2[*genai.GenerateContentResponse, error] {
	return func(yield func(*genai.GenerateContentResponse, error) bool) {
		yield(r.GenerateContent(ctx, name, in, config))
	}
}

func TestRepeatedToolNames(t *testing.T) {
	mdl, err := NewModelFromClient(repeatedTools{reason: genai.FinishReasonStop})
	require.NoError(t, err)
	for _, stream := range []bool{false, true} {
		reply, err := model.Last(mdl.Generate(t.Context(), &model.Request{Messages: []message.Message{message.NewHumanMessageFromText("test")}, Stream: stream}))
		require.NoError(t, err)
		serialized, err := message.MarshalMessage(reply.Message)
		require.NoError(t, err)
		restored, err := message.UnmarshalMessage(serialized)
		require.NoError(t, err)
		calls := restored.(*message.AIMessage).ToolCalls
		require.Len(t, calls, 3)
		require.NotEmpty(t, calls[0].ID)
		require.NotEmpty(t, calls[1].ID)
		require.NotEqual(t, calls[0].ID, calls[1].ID)
		require.Equal(t, "ship", calls[2].ID)
		history := []message.Message{restored}
		for _, c := range calls {
			history = append(history, message.NewToolMessage(c.ID, "done"))
		}
		posted, _, err := convertMessagesToGemini(history)
		require.NoError(t, err)
		for i, wireID := range []string{"", "", "ship"} {
			require.Equal(t, wireID, posted[0].Parts[i].FunctionCall.ID)
			require.Equal(t, wireID, posted[1].Parts[i].FunctionResponse.ID)
			require.Equal(t, "ship", posted[1].Parts[i].FunctionResponse.Name)
		}
	}
}

func TestIncompleteStreamNeverDispatches(t *testing.T) {
	mdl, err := NewModelFromClient(repeatedTools{})
	require.NoError(t, err)
	messages := []message.Message{message.NewHumanMessageFromText("test")}
	var count int
	for response, err := range mdl.Generate(t.Context(), &model.Request{Messages: messages, Stream: true}) {
		count++
		require.Nil(t, response)
		require.ErrorIs(t, err, model.ErrNoResponse)
	}
	require.Equal(t, 1, count)
}
