package ollama

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/stretchr/testify/require"
)

func TestChat(t *testing.T) {
	received := make(chan map[string]any, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/chat" {
			http.NotFound(w, r)
			return
		}
		var raw map[string]any
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		received <- raw
		_, _ = fmt.Fprintln(w, `{"message":{"content":"hi"},"done":false}`)
		_, _ = fmt.Fprintln(w, `{"message":{"tool_calls":[{"id":"c2","function":{"name":"deliver","arguments":{"id":9007199254740993}}}]},"done":true,"done_reason":"stop","eval_count":2,"prompt_eval_count":5}`)
	}))
	defer server.Close()
	m := NewModel(WithHTTPClient(server.Client()), WithBaseURL(server.URL), WithSeed(3), WithModel("test"))
	call := message.NewAIMessageFromText("")
	call.ToolCalls = []message.ToolCall{{ID: "c1", Name: "count", Arguments: "{}"}}
	req := &model.Request{Instructions: "reply", Stream: true, Messages: []message.Message{message.NewHumanMessageFromText("test"), call, message.NewToolMessage("c1", "42")}}
	var replies []*model.Response
	for reply, err := range m.Generate(t.Context(), req) {
		require.NoError(t, err)
		replies = append(replies, reply)
	}
	require.Len(t, replies, 2)
	require.True(t, replies[0].Partial)
	require.Equal(t, 7, replies[1].Usage.TotalTokens)
	got := replies[1].Message.(*message.AIMessage)
	require.Equal(t, "c2", got.ToolCalls[0].ID)
	require.Equal(t, `{"id":9007199254740993}`, got.ToolCalls[0].Arguments)
	raw := <-received
	require.Equal(t, "test", raw["model"])
	require.Equal(t, map[string]any{"role": "tool", "tool_call_id": "c1", "tool_name": "count", "content": "42"}, raw["messages"].([]any)[3])
}

func TestStreamBoundaries(t *testing.T) {
	for _, input := range []string{`{"message":{"content":"partial"}}`, `{"error":"unavailable"}`, `{"message":{"tool_calls":[{}]},"done":true}`} {
		require.Error(t, decodeReply(strings.NewReader(input), func(*model.Response, error) bool { return true }))
	}
	require.NoError(t, decodeReply(strings.NewReader(`{"message":{"content":"partial"}}`), func(*model.Response, error) bool { return false }))
	_, err := messages(&model.Request{Messages: []message.Message{message.NewHumanMessage(message.Parts{message.FilePart{}})}})
	require.Error(t, err)
}

func TestStreamMissingDone(t *testing.T) {
	for _, raw := range []string{`{"message":{"content":"preview"}}`, `{"done":`} {
		err := decodeReply(strings.NewReader(raw), func(resp *model.Response, err error) bool {
			require.NoError(t, err)
			require.True(t, resp.Partial)
			return true
		})
		require.ErrorIs(t, err, model.ErrNoResponse)
	}
}
