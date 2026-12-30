package integration_test

import (
	"context"
	"errors"
	"testing"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/memory"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/vectorstore/vecgo"
)

var failure = errors.New("write outcome unknown")

type failOnce struct {
	memory.Memory
	accepted, failed bool
}

func (m *failOnce) Store(ctx context.Context, id string, in []message.Message) error {
	if !m.failed {
		m.failed = true
		if m.accepted {
			if err := m.Memory.Store(ctx, id, in); err != nil {
				return err
			}
		}
		return failure
	}
	return m.Memory.Store(ctx, id, in)
}

func TestTurnWriteRecovery(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		mode := "before"
		if accepted {
			mode = "after"
		}
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			ctx := t.Context()
			open := func() *vecgo.Store {
				s, err := vecgo.Open(ctx, dir, 32)
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			s := open()
			mk := func() memory.Memory {
				return memory.NewVectorMemory(embedding.NewSimpleEmbedder(32), memory.WithStore(s))
			}
			m := &failOnce{Memory: mk(), accepted: accepted}
			fx := testutil.NewToolBuilder("ship").WithResult("ok").Build()
			mdl := testutil.NewModelBuilder().WithToolCalls(message.ToolCall{ID: "first", Name: "ship", Arguments: "{}"}).WithResponse("result-1").WithToolCalls(message.ToolCall{ID: "retry", Name: "ship", Arguments: "{}"}).WithResponse("result-2").Build()
			wrapped, err := agent.NewReAct(mdl, agent.WithTools(fx))
			if err != nil {
				t.Fatal(err)
			}
			g, err := agent.NewConversational(wrapped, m)
			if err != nil {
				t.Fatal(err)
			}
			run := func() ([]message.Message, error) {
				return graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("ship order")}, graph.WithRunID("order-1"), graph.WithInitialValue(agent.SessionIDKey, "session")))
			}
			first, err := run()
			if !errors.Is(err, failure) || len(first) != 0 {
				t.Fatal(first, err)
			}
			var failed *agent.ConversationStoreError
			if !errors.As(err, &failed) {
				t.Fatal("missing turn")
			}
			if err = s.Close(); err != nil {
				t.Fatal(err)
			}
			s = open()
			defer s.Close()
			m.Memory = mk()
			before, err := m.Recall(ctx, "session", memory.RecallFilter{})
			if err != nil {
				t.Fatal(err)
			}
			turn := failed.Turn()
			if len(turn) != 2 || turn[0].String() != "ship order" || turn[1].String() != "result-1" {
				t.Fatal("wrong turn")
			}
			want := 0
			if accepted {
				want = 2
			}
			if len(before) != want || fx.CallCount() != 1 {
				t.Fatal("unexpected effect or append")
			}
		})
	}
}
