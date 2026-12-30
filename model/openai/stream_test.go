package openai

import (
	"errors"
	"testing"

	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/openai/openai-go/v2"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type scriptedStream struct {
	chunks []openai.ChatCompletionChunk
	err    error
	closed bool
}

func (s *scriptedStream) Next() bool { return len(s.chunks) > 0 }
func (s *scriptedStream) Current() openai.ChatCompletionChunk {
	c := s.chunks[0]
	s.chunks = s.chunks[1:]
	return c
}
func (s *scriptedStream) Close() error { s.closed = true; return nil }
func (s *scriptedStream) Err() error   { return s.err }

func TestStreamTermination(t *testing.T) {
	streamError := errors.New("stream initialization failed")
	for _, tc := range []struct {
		label, finish string
		tool          bool
		err, want     error
	}{
		{label: "text", finish: "stop"},
		{label: "tool", finish: "tool_calls", tool: true},
		{label: "incomplete text", want: model.ErrNoResponse},
		{label: "incomplete proposal", tool: true, want: model.ErrNoResponse},
		{label: "truncated proposal", tool: true, finish: "length", want: model.ErrNoResponse},
		{label: "initial error", err: streamError, want: streamError},
	} {
		t.Run(tc.label, func(t *testing.T) {
			delta := openai.ChatCompletionChunkChoiceDelta{Content: "preview"}
			if tc.tool {
				delta.ToolCalls = []openai.ChatCompletionChunkChoiceDeltaToolCall{{ID: "one", Type: "function", Function: openai.ChatCompletionChunkChoiceDeltaToolCallFunction{Name: "send", Arguments: "{}"}}}
			}
			stream := &scriptedStream{err: tc.err}
			if tc.err == nil {
				stream.chunks = []openai.ChatCompletionChunk{{Choices: []openai.ChatCompletionChunkChoice{{Delta: delta, FinishReason: tc.finish}}}}
			}
			client := new(mockClient)
			client.On("ChatCompletionsStreaming", mock.Anything, mock.Anything).Return(stream).Once()
			client.On("ChatCompletions", mock.Anything, mock.Anything).Return(nil, errors.New("unexpected fallback")).Maybe()
			mdl := &Model{client: client, model: openai.ChatModelGPT4oMini}
			req := &model.Request{Stream: true, Messages: []message.Message{message.NewHumanMessageFromText("test")}}
			var out []*model.Response
			var errs []error
			for r, err := range mdl.Generate(t.Context(), req) {
				if err != nil {
					errs = append(errs, err)
				} else {
					out = append(out, r)
				}
			}
			client.AssertNumberOfCalls(t, "ChatCompletions", 0)
			require.True(t, stream.closed)
			if tc.want != nil {
				require.Len(t, errs, 1)
				require.ErrorIs(t, errs[0], tc.want)
				for _, r := range out {
					require.True(t, r.Partial)
				}
			} else {
				require.Empty(t, errs)
				require.Len(t, out, 2)
				require.True(t, out[0].Partial)
				require.False(t, out[1].Partial)
				require.Equal(t, tc.tool, message.HasToolCalls(out[1].Message))
			}
		})
	}
}

func TestRejectedEndings(t *testing.T) {
	good := openai.ChatCompletionChunk{Choices: []openai.ChatCompletionChunkChoice{{Delta: openai.ChatCompletionChunkChoiceDelta{Content: "ok"}, FinishReason: "stop"}}}
	refusal := openai.ChatCompletionChunk{Choices: []openai.ChatCompletionChunkChoice{{Delta: openai.ChatCompletionChunkChoiceDelta{Refusal: "private"}, FinishReason: "stop"}}}
	gap := openai.ChatCompletionChunk{Choices: []openai.ChatCompletionChunkChoice{{Delta: openai.ChatCompletionChunkChoiceDelta{ToolCalls: []openai.ChatCompletionChunkChoiceDeltaToolCall{{Index: 1, ID: "two", Type: "function", Function: openai.ChatCompletionChunkChoiceDeltaToolCallFunction{Name: "send", Arguments: "{}"}}}}, FinishReason: "tool_calls"}}}
	missingType := openai.ChatCompletionChunk{Choices: []openai.ChatCompletionChunkChoice{{Delta: openai.ChatCompletionChunkChoiceDelta{ToolCalls: []openai.ChatCompletionChunkChoiceDeltaToolCall{{ID: "one", Function: openai.ChatCompletionChunkChoiceDeltaToolCallFunction{Name: "send", Arguments: "{}"}}}}, FinishReason: "tool_calls"}}}
	for _, frames := range [][]openai.ChatCompletionChunk{{good, good}, {refusal}, {gap}, {missingType}, {good, {}}} {
		stream := &scriptedStream{chunks: frames}
		var final bool
		var failure error
		new(Model).streamGenerate(stream, func(r *model.Response, err error) bool {
			if r != nil && !r.Partial {
				final = true
			}
			failure = err
			return true
		})
		if len(frames) == 2 && len(frames[1].Choices) == 0 {
			require.True(t, final)
			require.NoError(t, failure)
			continue
		}
		require.False(t, final)
		require.ErrorIs(t, failure, model.ErrNoResponse)
		require.NotContains(t, failure.Error(), "private")
	}
}
