package tool

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/stretchr/testify/require"
)

func TestHandoffOnce(t *testing.T) {
	_, err := HandoffToAgent("worker", "ship", nil)
	require.Error(t, err)
	for _, tc := range []struct {
		name  string
		cause error
	}{
		{"ordinary", errors.New("shipping failed")},
		{"uncertain", ErrOutcomeUnknown},
		{"reconcile", graph.ErrReconciliationRequired},
		{"closed", graph.ErrReviewClosed},
		{"denied", graph.ErrApprovalRejected},
		{"interrupted", &graph.InterruptError{PauseID: "confirmation"}},
		{"canceled", context.Canceled},
		{"deadline", context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			starts := 0
			var input []message.Message
			worker, err := graph.New().Node("ship", func(_ context.Context, s graph.Scope) (*graph.Command, error) {
				starts++
				input = s.Messages()
				return graph.Fail(fmt.Errorf("ship: %w", tc.cause))
			}, graph.END).Start("ship").Build()
			require.NoError(t, err)
			h, err := HandoffToAgent("worker", "ship", worker)
			require.NoError(t, err)
			require.Equal(t, "handoff_to_worker", h.Name())
			require.Contains(t, h.Description(), "ship")
			for _, input := range []string{`{}`, `{"task":""}`, `{"task":" \t "}`} {
				_, err = h.Call(t.Context(), input)
				require.Error(t, err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			_, err = h.Call(ctx, `{"task":"send"}`)
			require.ErrorIs(t, err, context.Canceled)
			require.Zero(t, starts)
			value, err := h.Call(t.Context(), `{"task":"  send  "}`)
			require.ErrorIs(t, err, tc.cause)
			require.Empty(t, value)
			require.Equal(t, 1, starts)
			require.Len(t, input, 1)
			require.IsType(t, (*message.HumanMessage)(nil), input[0])
			require.Equal(t, "  send  ", input[0].String())
		})
	}
}

func TestHandoffAnswer(t *testing.T) {
	pending := message.NewAIMessageFromText("not done")
	pending.ToolCalls = []message.ToolCall{{ID: "one", Name: "ship", Arguments: "{}"}}
	const exact = "  Café\n"
	for _, tc := range []struct {
		name  string
		final message.Message
		want  string
	}{
		{"empty", nil, ""},
		{"preview only", nil, ""},
		{"preview then answer", message.NewAIMessageFromText("final"), "final"},
		{"pending", pending, ""},
		{"chunk", message.NewAIMessageChunk("partial"), ""},
		{"blank", message.NewAIMessageFromText(" \t "), ""},
		{"invalid encoding", message.NewAIMessageFromText("\xff"), ""},
		{"mixed", message.NewAIMessage(message.Parts{message.NewTextPart("a"), message.DataPart{Data: map[string]any{"key": "b"}}}), ""},
		{"human", message.NewHumanMessageFromText("human"), ""},
		{"system", message.NewSystemMessageFromText("system"), ""},
		{"tool", message.NewToolMessage("id", "receipt"), ""},
		{"literal failed", message.NewAIMessageFromText("failed"), "failed"},
		{"literal error", message.NewAIMessageFromText("error"), "error"},
		{"multiple text parts", message.NewAIMessage(message.Parts{message.NewTextPart("  Ca"), &message.TextPart{Text: "fé\n"}}), exact},
	} {
		t.Run(tc.name, func(t *testing.T) {
			starts := 0
			worker, err := graph.New().Node("ship", func(_ context.Context, s graph.Scope) (*graph.Command, error) {
				starts++
				if tc.name != "empty" {
					s.Stream(message.NewAIMessageChunk("uncommitted"))
				}
				if tc.final == nil {
					return graph.To(graph.END)
				}
				return graph.Reply(tc.final).End()
			}, graph.END).Start("ship").Build()
			require.NoError(t, err)
			h, err := HandoffToAgent("worker", "ship", worker)
			require.NoError(t, err)
			out, err := h.Call(t.Context(), `{"task":"send"}`)
			if tc.want == "" {
				require.ErrorIs(t, err, ErrInvalidAgentResult)
				require.Empty(t, out)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.want, out)
			}
			require.Equal(t, 1, starts)
		})
	}
}

func TestHandoffAnswerExhaustion(t *testing.T) {
	fault := errors.New("finalization failed")
	for _, tc := range []string{"last committed", "late failure", "cancel during preview"} {
		t.Run(tc, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			starts := 0
			worker, err := graph.New().Node("draft", func(context.Context, graph.Scope) (*graph.Command, error) {
				starts++
				return graph.Reply(message.NewAIMessageFromText("draft")).To("finish")
			}, "finish").Node("finish", func(_ context.Context, s graph.Scope) (*graph.Command, error) {
				switch tc {
				case "late failure":
					return graph.Fail(fault)
				case "cancel during preview":
					s.Stream(message.NewAIMessageChunk("preview"))
					cancel()
				}
				return graph.Reply(message.NewAIMessageFromText("done")).End()
			}, graph.END).Start("draft").Build()
			require.NoError(t, err)
			h, err := HandoffToAgent("worker", "ship", worker)
			require.NoError(t, err)
			out, err := h.Call(ctx, `{"task":"send"}`)
			require.Equal(t, 1, starts)
			switch tc {
			case "last committed":
				require.NoError(t, err)
				require.Equal(t, "done", out)
			case "late failure":
				require.ErrorIs(t, err, fault)
				require.Empty(t, out)
			default:
				require.ErrorIs(t, err, context.Canceled)
				require.Empty(t, out)
			}
		})
	}
}
