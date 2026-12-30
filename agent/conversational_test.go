package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/memory"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/stretchr/testify/require"
)

func TestNewConversationalValidation(t *testing.T) {
	wrapped, err := NewReAct(testutil.NewModelBuilder().Build())
	require.NoError(t, err)
	m := memory.NewSimpleMemory(4)
	_, err = NewConversational(nil, m)
	require.Error(t, err)
	_, err = NewConversational(wrapped, nil)
	require.Error(t, err)
	for _, option := range []ConversationalOption{WithShortTermMessages(-1), WithLongTermMessages(-1), WithMinSimilarityScore(2), WithLongTermMessages(1)} {
		_, err = NewConversational(wrapped, m, option)
		require.Error(t, err)
	}
	g, err := NewConversational(wrapped, m)
	require.NoError(t, err)
	_, err = graph.Last(g.Run(t.Context(), nil))
	require.ErrorIs(t, err, ErrNoMessages)
	_, err = graph.Last(g.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("test")}))
	require.ErrorIs(t, err, ErrSessionIDRequired)
	_, err = graph.Last(g.Run(t.Context(), []message.Message{message.NewAIMessageFromText("earlier reply"), message.NewHumanMessageFromText("test")}, graph.WithInitialValue(SessionIDKey, "id")))
	require.Error(t, err)
}

func TestConversationalTurns(t *testing.T) {
	rec := testutil.NewConversationRecorder()
	wrapped, err := NewReAct(testutil.NewModelBuilder().WithResponses("yes", "other", "yes", "done").WithRecorder(rec).Build())
	require.NoError(t, err)
	mem := testutil.NewMockMemory()
	g, err := NewConversational(wrapped, mem, WithShortTermMessages(10))
	require.NoError(t, err)
	turn := func(id string, expected string, inputs ...string) {
		t.Helper()
		var msgs []message.Message
		for _, text := range inputs {
			msgs = append(msgs, message.NewHumanMessageFromText(text))
		}
		out, err := graph.Collect(g.Run(t.Context(), msgs, graph.WithInitialValue(SessionIDKey, id)))
		require.NoError(t, err)
		require.Len(t, out, 1)
		require.Equal(t, expected, out[0].String())
		out[0].(*message.AIMessage).Name = "modified"
	}
	turn("a", "yes", "one", "yes")
	turn("b", "other", "private")
	turn("a", "yes", "yes")
	turn("a", "done", "last")
	require.Equal(t, 4, rec.RequestCount())
	for i, want := range [][]string{{"one", "yes"}, {"private"}, {"one", "yes", "yes", "yes"}, {"one", "yes", "yes", "yes", "yes", "last"}} {
		checkHistory(t, rec.Requests()[i].Messages, want)
	}
	checkHistory(t, mem.GetStoredMessages("a"), []string{"one", "yes", "yes", "yes", "yes", "last", "done"})
	checkHistory(t, mem.GetStoredMessages("b"), []string{"private", "other"})
}

func checkHistory(t *testing.T, msgs []message.Message, want []string) {
	t.Helper()
	require.Len(t, msgs, len(want))
	for i, msg := range msgs {
		require.Equal(t, want[i], msg.String())
		if a, ok := msg.(*message.AIMessage); ok {
			require.NotEqual(t, "modified", a.Name)
		}
	}
}

func TestConversationalSemanticHistory(t *testing.T) {
	rec := testutil.NewConversationRecorder()
	wrapped, err := NewReAct(testutil.NewModelBuilder().WithResponse("final").WithRecorder(rec).Build())
	require.NoError(t, err)
	ctx := t.Context()
	m := memory.NewVectorMemory(embedding.NewSimpleEmbedder(8))
	defer m.Close()
	h := message.NewHumanMessageFromText("yes")
	require.NoError(t, m.Store(ctx, "id", []message.Message{h, message.NewAIMessageFromText("yes"), h}))
	g, err := NewConversational(wrapped, m, WithShortTermMessages(1), WithLongTermMessages(3))
	require.NoError(t, err)
	out, err := graph.Collect(g.Run(ctx, []message.Message{h}, graph.WithInitialValue(SessionIDKey, "id")))
	require.NoError(t, err)
	checkHistory(t, out, []string{"final"})
	prompt := rec.LastRequest().Messages
	checkHistory(t, prompt, []string{"yes", "yes", "yes", "yes"})
	require.Equal(t, message.TypeHuman, prompt[0].Type())
	require.Equal(t, message.TypeAI, prompt[1].Type())
	stored, err := m.Recall(ctx, "id", memory.RecallFilter{})
	require.NoError(t, err)
	checkHistory(t, stored, []string{"final", "yes", "yes", "yes", "yes"})
}

func TestConversationalFailure(t *testing.T) {
	for _, where := range []string{"recall", "store", "model", "cancel"} {
		t.Run(where, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			failure := errors.New("unavailable")
			rec := testutil.NewConversationRecorder()
			builder := testutil.NewModelBuilder().WithRecorder(rec)
			m := testutil.NewMockMemory()
			switch where {
			case "recall":
				m.RecallFunc = func(context.Context, string, memory.RecallFilter) ([]message.Message, error) { return nil, failure }
			case "store":
				m.StoreFunc = func(context.Context, string, []message.Message) error { return failure }
			case "model":
				builder.WithError(failure)
			case "cancel":
				failure = context.Canceled
				m.RecallFunc = func(context.Context, string, memory.RecallFilter) ([]message.Message, error) {
					cancel()
					return nil, nil
				}
			}
			wrapped, err := NewReAct(builder.WithResponse("answer").Build())
			require.NoError(t, err)
			g, err := NewConversational(wrapped, m)
			require.NoError(t, err)
			got, err := graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("test")}, graph.WithInitialValue(SessionIDKey, "id")))
			require.ErrorIs(t, err, failure)
			require.Empty(t, got)
			require.Empty(t, m.GetStoredMessages("id"))
			var stored *ConversationStoreError
			require.Equal(t, where == "store", errors.As(err, &stored))
			if where == "recall" || where == "cancel" {
				require.Zero(t, rec.RequestCount())
			}
		})
	}
}

func TestConversationalIncomplete(t *testing.T) {
	for _, kind := range []string{"error", "progress", "chunk", "tool", "success"} {
		t.Run(kind, func(t *testing.T) {
			child, err := graph.New().Node("answer", func(_ context.Context, s graph.Scope) (*graph.Command, error) {
				s.Stream(message.NewAIMessageChunk("partial"))
				s.Stream(message.NewAIMessageFromText("progress"))
				switch kind {
				case "error":
					return graph.Fail(errors.New("stream interrupted"))
				case "chunk":
					return graph.Reply(message.NewAIMessageChunk("partial")).End()
				case "tool":
					msg := message.NewAIMessageFromText("")
					msg.ToolCalls = []message.ToolCall{{Name: "unfinished"}}
					return graph.Reply(msg).End()
				case "success":
					return graph.Reply(message.NewAIMessageFromText("done")).End()
				}
				return graph.To(graph.END)
			}, graph.END).Start("answer").Build()
			require.NoError(t, err)
			mem := testutil.NewMockMemory()
			g, err := NewConversational(child, mem)
			require.NoError(t, err)
			got, err := graph.Collect(g.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("test")}, graph.WithInitialValue(SessionIDKey, "id")))
			if kind == "success" {
				require.NoError(t, err)
				checkHistory(t, got, []string{"done"})
				checkHistory(t, mem.GetStoredMessages("id"), []string{"test", "done"})
				return
			}
			require.Error(t, err)
			require.Empty(t, got)
			require.Empty(t, mem.GetStoredMessages("id"))
		})
	}
}

func TestConversationStoreFailure(t *testing.T) {
	for _, cause := range []error{context.Canceled, errors.New("private writer")} {
		m := testutil.NewMockMemory()
		m.RecallFunc = func(context.Context, string, memory.RecallFilter) ([]message.Message, error) {
			return []message.Message{message.NewAIMessageFromText("prior")}, nil
		}
		m.StoreFunc = func(_ context.Context, _ string, turn []message.Message) error {
			turn[0] = nil
			turn[2] = nil
			return cause
		}
		producer, err := NewReAct(testutil.NewModelBuilder().WithResponse("final").Build())
		require.NoError(t, err)
		g, err := NewConversational(producer, m)
		require.NoError(t, err)
		out, err := graph.Collect(g.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("one"), message.NewHumanMessageFromText("two")}, graph.WithInitialValue(SessionIDKey, "secret")))
		require.Empty(t, out)
		var failure *ConversationStoreError
		require.ErrorAs(t, err, &failure)
		require.ErrorIs(t, err, cause)
		first := failure.Turn()
		checkHistory(t, first, []string{"one", "two", "final"})
		first[0] = nil
		checkHistory(t, failure.Turn(), []string{"one", "two", "final"})
	}
}
