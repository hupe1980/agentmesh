package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/logging"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
	mw "github.com/hupe1980/agentmesh/tool/middleware"
	"github.com/stretchr/testify/require"
)

type result struct {
	Public   string `json:"status"`
	Hidden   string `json:"-"`
	internal string
}
type view struct{ renders int }

func (v *view) String() string { v.renders++; return fmt.Sprintf("render-%d", v.renders) }

func TestReviewedResultFailure(t *testing.T) {
	for _, mode := range []string{"fields", "huge", "changing"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			cp := checkpoint.NewInMemoryCheckpointer()
			rec := testutil.NewConversationRecorder()
			provider := testutil.NewModelBuilder().WithRecorder(rec).WithToolCalls(message.ToolCall{ID: "a", Name: "lookup", Arguments: "{}"}).WithResponse("done").Build()
			effects := 0
			v := new(view)
			lookup, err := tool.NewFuncTool("lookup", "get status", func(context.Context, struct{}) (any, error) {
				effects++
				switch mode {
				case "changing":
					return v, nil
				case "huge":
					return strings.Repeat("x", 1<<20), nil
				}
				return result{"sent", "fixture-hidden", "fixture-internal"}, nil
			})
			require.NoError(t, err)
			g, err := agent.NewReAct(provider, agent.WithTools(lookup), agent.WithToolMiddleware(mw.NewAuditMiddleware(logging.NoopLogger{})), agent.WithToolReview(agent.ToolReview{Store: cp, Workflow: checkpoint.Workflow{Name: "fixture", Revision: 1}, Authorize: func(context.Context, tool.Call) (string, error) { return "local", nil }}))
			require.NoError(t, err)
			_, err = graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("test")}, graph.WithRunID("job")))
			var pause *graph.InterruptError
			require.ErrorAs(t, err, &pause)
			out, opErr := graph.Collect(g.Resume(ctx, "job", graph.WithApproval(pause.PauseID, "tool", &graph.ApprovalResponse{Decision: graph.ApprovalApproved, User: "ops"})))
			require.Equal(t, 1, effects)
			summary, err := g.Inspect(ctx, "job")
			require.NoError(t, err)
			if mode == "huge" {
				var size *agent.ToolResultError
				require.ErrorAs(t, opErr, &size)
				require.Equal(t, "too_large", size.Kind)
				require.Empty(t, out)
				require.Zero(t, v.renders)
				head, e := cp.Load(ctx, "job")
				require.NoError(t, e)
				require.Equal(t, []checkpoint.Outcome{checkpoint.Returned}, head.Stop.Statuses)
				require.NoError(t, g.CloseReview(ctx, "job", pause.PauseID, "ops", "case"))
				require.Equal(t, graph.PhaseReconciliationRequired, summary.Phase)
				require.Zero(t, v.renders)
				rec.AssertRequestCount(t, 1)
				t.Logf("renders=%d effects=%d phase=%v", v.renders, effects, summary.Phase)
				return
			}
			require.NoError(t, opErr)
			rec.AssertRequestCount(t, 2)
			require.NotEmpty(t, out)
			req := rec.LastRequest().Messages
			sent := req[len(req)-1].String()
			head, err := cp.Load(ctx, "job")
			require.NoError(t, err)
			raw, err := json.Marshal(head)
			require.NoError(t, err)
			t.Logf("effects=%d tool_bytes=%d checkpoint_bytes=%d", effects, len(sent), len(raw))
			if mode == "changing" {
				require.Zero(t, v.renders)
				require.Equal(t, "{}", sent)
				return
			}
			for _, marker := range []string{"fixture-hidden", "fixture-internal"} {
				require.NotContains(t, sent, marker)
				require.NotContains(t, string(raw), marker)
				require.NotContains(t, out[0].String(), marker)
			}
		})
	}
}

func TestOrdinaryToolError(t *testing.T) {
	lookup := testutil.NewToolBuilder("lookup").WithCall(func(context.Context, string) (any, error) { return nil, errors.New("fixture-internal") }).Build()
	fn, err := agent.NewToolNodeFunc(agent.WithToolExecutor(tool.NewSequentialExecutor(map[string]tool.Tool{"lookup": lookup}, tool.WithContinueOnError(true))), agent.WithModelTarget(graph.END))
	require.NoError(t, err)
	g, err := graph.New().Node("tool", fn, graph.END).Start("tool").Build()
	require.NoError(t, err)
	ai := message.NewAIMessage(nil)
	ai.ToolCalls = []message.ToolCall{{ID: "a", Name: "lookup", Arguments: "{}"}}
	out, err := graph.Last(g.Run(t.Context(), []message.Message{ai}))
	require.NoError(t, err)
	require.NotContains(t, out.String(), "fixture-internal")
	require.Equal(t, "Tool failed.", out.String())
}
