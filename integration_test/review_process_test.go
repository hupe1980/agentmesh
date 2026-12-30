package integration_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"testing"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/event"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
	"github.com/stretchr/testify/require"
)

// Kill the proposer and reviewer independently. Reopen using only the two
// persistent stores. Even a receiver accepting every request must see no replay.
func TestReviewedShipment(t *testing.T) {
	if cut := os.Getenv("AGENTMESH_REVIEW_PROCESS"); cut != "" {
		reviewWorker(t, cut, os.Getenv("AGENTMESH_REVIEW_NO_KEY") == "true")
		t.Fatalf("missed exit point %s", cut)
	}
	exe, err := os.Executable()
	require.NoError(t, err)
	for _, noKey := range []bool{false, true} {
		for _, tc := range []struct {
			cut  string
			sent int
		}{
			{"before-confirmation", 0}, {"before-send", 0}, {"after-accept", 1},
			{"between-calls", 1}, {"after-settlement", 2}, {"after-prepare", 3}, {"after-commit", 3},
		} {
			t.Run(fmt.Sprintf("%s/no-key=%t", tc.cut, noKey), func(t *testing.T) {
				ctx := t.Context()
				dir := t.TempDir()
				for _, phase := range []string{"propose", tc.cut} {
					cmd := exec.CommandContext(ctx, exe, "-test.run=^TestReviewedShipment$")
					cmd.Dir = dir
					cmd.Env = append(os.Environ(), "AGENTMESH_REVIEW_PROCESS="+phase, "AGENTMESH_REVIEW_NO_KEY="+strconv.FormatBool(noKey))
					output, err := cmd.CombinedOutput()
					var exit *exec.ExitError
					require.ErrorAs(t, err, &exit, string(output))
					require.Equal(t, crashExit, exit.ExitCode(), string(output))
				}
				g, store, provider := reviewedShipping(t, dir, "", noKey)
				head, err := store.Load(ctx, "order")
				require.NoError(t, err)
				require.NotNil(t, head)
				require.Equal(t, checkpoint.Turn{Limit: 10}, head.Turn)
				pending, err := store.ListPendingApprovals(ctx)
				require.NoError(t, err)
				require.Empty(t, pending)
				history, err := store.GetApprovalHistory(ctx, "order")
				require.NoError(t, err)
				require.Len(t, history, 1)
				require.Equal(t, "approved", history[0].Decision)
				require.Equal(t, "ops", history[0].User)
				pause := history[0].PauseID
				require.NotEmpty(t, pause)
				for range 100 {
					require.ErrorIs(t, approveShipment(ctx, g, pause), graph.ErrStaleApproval)
				}
				out, err := graph.Collect(g.Resume(ctx, "order"))
				turns := 1
				if tc.sent == 3 {
					// The prepared or committed successor contains every result.
					require.NoError(t, err)
					require.Equal(t, "done", out[len(out)-1].String())
					require.Equal(t, int64(2), head.Superstep)
					require.Equal(t, tc.cut == "after-commit", head.Committed)
					finished, err := store.Load(ctx, "order")
					require.NoError(t, err)
					require.True(t, finished.Finished)
					require.Equal(t, int64(3), finished.Superstep)
					turns++
				} else {
					require.ErrorIs(t, err, graph.ErrReconciliationRequired)
					require.Equal(t, int64(1), head.Superstep)
					calls, err := agent.UnresolvedToolCalls(head)
					require.NoError(t, err)
					require.Len(t, calls, 3)
					statuses := []checkpoint.Outcome{checkpoint.Unknown, checkpoint.Unknown, checkpoint.Unknown}
					if tc.cut == "after-settlement" {
						statuses[0], statuses[2] = checkpoint.Returned, checkpoint.Skipped
					}
					for i, call := range calls {
						require.Equal(t, shipmentCall(i+1), call.Call)
						require.Equal(t, statuses[i], call.Status)
					}
					require.NoError(t, g.CloseReview(ctx, "order", pause, "ops", "case-7"))
					require.ErrorIs(t, approveShipment(ctx, g, pause), graph.ErrStaleApproval)
					_, err = graph.Collect(g.Resume(ctx, "order"))
					require.ErrorIs(t, err, graph.ErrReviewClosed)
				}
				var attempts, receipts, requests int
				err = provider.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM attempts),
				 (SELECT count(*) FROM receipts), (SELECT count(*) FROM turns)`).Scan(&attempts, &receipts, &requests)
				require.NoError(t, err)
				t.Logf("job=%s step=%d pending=%d requests=%d receipts=%d model-turns=%d", head.RunID, head.Superstep, len(pending), attempts, receipts, requests)
				require.Equal(t, tc.sent, attempts)
				require.Equal(t, tc.sent, receipts)
				require.Equal(t, turns, requests)
			})
		}
	}
}

func approveShipment(ctx context.Context, g *graph.Graph, pause string) error {
	_, err := graph.Collect(g.Resume(ctx, "order", graph.WithApproval(pause, "tool", &graph.ApprovalResponse{Decision: graph.ApprovalApproved, User: "ops"})))
	return err
}

func reviewWorker(t *testing.T, cut string, noKey bool) {
	t.Helper()
	ctx := t.Context()
	g, store, _ := reviewedShipping(t, ".", cut, noKey)
	if cut == "propose" {
		_, err := graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("ship")}, graph.WithRunID("order")))
		var pause *graph.InterruptError
		require.ErrorAs(t, err, &pause)
		os.Exit(crashExit)
	}
	if cut == "between-calls" {
		bus := event.NewBus()
		bus.Subscribe(event.HandlerFunc(func(context.Context, event.Event) error {
			os.Exit(crashExit)
			return nil
		}), event.EventToolComplete)
		ctx = event.WithBus(ctx, bus)
	}
	cp, err := store.Load(ctx, "order")
	require.NoError(t, err)
	calls, err := agent.PendingToolCalls(cp)
	require.NoError(t, err)
	require.Equal(t, []tool.Call{shipmentCall(1), shipmentCall(2), shipmentCall(3)}, calls)
	// Even when the next scheduled save is far away, a completed dispatch
	// must replace the claim with a recoverable successor.
	if cut == "after-prepare" || cut == "after-commit" {
		_, err = graph.Collect(g.Resume(ctx, "order", graph.WithCheckpointInterval(100), graph.WithApproval(cp.PauseID, "tool", &graph.ApprovalResponse{Decision: graph.ApprovalApproved, User: "ops"})))
		require.NoError(t, err)
		return
	}
	require.NoError(t, approveShipment(ctx, g, cp.PauseID))
}

type reviewCrashStore struct {
	checkpoint.Checkpointer
	cut string
}

func (s reviewCrashStore) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if err := s.Checkpointer.Save(ctx, cp); err != nil {
		return err
	}
	// The admission write can land even if the caller gets no confirmation.
	if cp.Stop != nil && ((s.cut == "before-confirmation" && cp.Stop.Statuses == nil) ||
		(s.cut == "after-settlement" && cp.Stop.Statuses != nil)) {
		os.Exit(crashExit)
	}
	if cp.Superstep == 2 && ((!cp.Committed && s.cut == "after-prepare") || (cp.Committed && s.cut == "after-commit")) {
		os.Exit(crashExit)
	}
	return nil
}

func shipmentCall(n int) tool.Call {
	return tool.Call{ID: strconv.Itoa(n), Name: "ship", Arguments: fmt.Sprintf(`{"Action":"order-7/shipment-%d","Destination":"Berlin","Quantity":2}`, n)}
}

func reviewedShipping(t *testing.T, dir, cut string, noKey bool) (*graph.Graph, checkpoint.Checkpointer, *sql.DB) {
	t.Helper()
	store, provider := shipmentStores(t, dir)
	_, err := provider.ExecContext(t.Context(), "CREATE TABLE IF NOT EXISTS turns (id INTEGER PRIMARY KEY)")
	require.NoError(t, err)
	ship, err := tool.NewFuncTool("ship", "Ship an order", func(ctx context.Context, req shipment) (int64, error) {
		if cut == "before-send" {
			os.Exit(crashExit)
		}
		receipt, err := dispatch(ctx, provider, req, noKey)
		if err == nil && cut == "after-accept" {
			os.Exit(crashExit)
		}
		if err == nil && cut == "after-settlement" && receipt == 2 {
			return 0, tool.ErrOutcomeUnknown
		}
		return receipt, err
	})
	require.NoError(t, err)
	mdl := testutil.NewModelBuilder().WithGenerator(testutil.WrapSimpleGenerate(func(ctx context.Context, _ []message.Message) (message.Message, error) {
		if _, err := provider.ExecContext(ctx, "INSERT INTO turns DEFAULT VALUES"); err != nil {
			return nil, err
		}
		if cut != "propose" {
			return message.NewAIMessageFromText("done"), nil
		}
		ai := message.NewAIMessage(nil)
		for n := 1; n <= 3; n++ {
			call := shipmentCall(n)
			ai.ToolCalls = append(ai.ToolCalls, message.ToolCall{ID: call.ID, Name: call.Name, Arguments: call.Arguments})
		}
		return ai, nil
	})).Build()
	g, err := agent.NewReAct(mdl, agent.WithTools(ship), agent.WithToolReview(agent.ToolReview{
		Store: reviewCrashStore{store, cut}, Workflow: checkpoint.Workflow{Name: "shipping", Revision: 1},
		Authorize: func(context.Context, tool.Call) (string, error) { return "store-a/ship-v1", nil },
	}))
	require.NoError(t, err)
	return g, store, provider
}
