package anthropic

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/packages/ssestream"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/stretchr/testify/require"
)

func TestStreamToolReplay(t *testing.T) {
	input := `event: message_start
data: {"type":"message_start","message":{"role":"assistant","content":[]}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"c1","name":"ship","input":{}}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"id\":"}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"9007199254740993}"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":4}}

event: message_stop
data: {"type":"message_stop"}

`
	decoder := ssestream.NewDecoder(&http.Response{Body: io.NopCloser(strings.NewReader(input))})
	stream := ssestream.NewStream[anthropic.MessageStreamEventUnion](decoder, nil)
	var final *model.Response
	new(Model).streamingGenerate(stream, func(resp *model.Response, err error) bool { require.NoError(t, err); final = resp; return true })
	require.NotNil(t, final)
	require.Equal(t, 4, final.Usage.CompletionTokens)
	ai := final.Message.(*message.AIMessage)
	require.Equal(t, `{"id":9007199254740993}`, ai.ToolCalls[0].Arguments)
	history, _, err := convertMessagesToAnthropic([]message.Message{ai})
	require.NoError(t, err)
	wire, err := json.Marshal(history)
	require.NoError(t, err)
	require.Contains(t, string(wire), `"name":"ship"`)
	require.Contains(t, string(wire), `"input":{"id":9007199254740993}`)
	ai.ToolCalls[0].Arguments = "[]"
	_, _, err = convertMessagesToAnthropic([]message.Message{ai})
	require.Error(t, err)
}

func TestTextOnly(t *testing.T) {
	require.False(t, new(Model).Capabilities().Vision)
	_, _, err := convertMessagesToAnthropic([]message.Message{message.NewHumanMessage(message.Parts{message.FilePart{}})})
	require.Error(t, err)
}

func TestStreamMissingStop(t *testing.T) {
	input := `event: message_start
data: {"type":"message_start","message":{"role":"assistant","content":[]}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"preview"}}

`
	decoder := ssestream.NewDecoder(&http.Response{Body: io.NopCloser(strings.NewReader(input))})
	stream := ssestream.NewStream[anthropic.MessageStreamEventUnion](decoder, nil)
	events := 0
	new(Model).streamingGenerate(stream, func(resp *model.Response, err error) bool {
		events++
		if events == 1 {
			require.NoError(t, err)
			require.True(t, resp.Partial)
		} else {
			require.Nil(t, resp)
			require.ErrorIs(t, err, model.ErrNoResponse)
		}
		return true
	})
	require.Equal(t, 2, events)
}
