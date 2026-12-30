package integration_test

import (
	"context"
	"os"
	"os/exec"
	"testing"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
	"github.com/stretchr/testify/require"
)

// Kill the proposing process, then kill the first reviewer just after acceptance.
// Neither the model nor an in-memory cache can tell us whether the shipment exists.
func TestReviewedShipment(t *testing.T) {
	ctx := t.Context()
	phase := os.Getenv("AGENTMESH_REVIEW_PROCESS")
	dir := "."
	if phase == "" {
		dir = t.TempDir()
		exe, err := os.Executable()
		require.NoError(t, err)
		for _, step := range []string{"propose", "accept"} {
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestReviewedShipment$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "AGENTMESH_REVIEW_PROCESS="+step)
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			require.ErrorAs(t, err, &exit, string(output))
			require.Equal(t, crashExit, exit.ExitCode(), string(output))
		}
	}
	store, provider := shipmentStores(t, dir)
	ship, err := tool.NewFuncTool("ship", "Ship an order", func(ctx context.Context, req shipment) (int64, error) {
		receipt, err := dispatch(ctx, provider, req, false)
		if err == nil && phase == "accept" {
			os.Exit(crashExit)
		}
		return receipt, err
	})
	require.NoError(t, err)
	const args = `{"Action":"order-7/shipment-1","Destination":"Berlin","Quantity":2}`
	call := message.ToolCall{ID: "first", Name: "ship", Arguments: args}
	mdl := testutil.NewModelBuilder().WithResponse("done").Build()
	if phase == "propose" {
		mdl = testutil.NewModelBuilder().WithToolCalls(call).Build()
	}
	g, err := agent.NewReAct(mdl, agent.WithTools(ship), agent.WithToolReview(agent.ToolReview{
		Store: store, Workflow: checkpoint.Workflow{Name: "shipping", Revision: 1},
		Authorize: func(context.Context, tool.Call) (string, error) { return "store-a/ship-v1", nil },
	}))
	require.NoError(t, err)
	if phase == "propose" {
		_, err = graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("ship")}, graph.WithRunID("order")))
		var pause *graph.InterruptError
		require.ErrorAs(t, err, &pause)
	}
	cp, err := store.Load(ctx, "order")
	require.NoError(t, err)
	calls, err := agent.PendingToolCalls(cp)
	require.NoError(t, err)
	require.Equal(t, []tool.Call{{ID: "first", Name: "ship", Arguments: args}}, calls)
	if phase == "propose" {
		os.Exit(crashExit)
	}
	_, err = graph.Collect(g.Resume(ctx, "order", graph.WithApproval(cp.PauseID, "tool", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})))
	require.NoError(t, err)
	var attempts, receipts int
	var request shipment
	err = provider.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM attempts), (SELECT count(*) FROM receipts), action, destination, quantity FROM receipts`).
		Scan(&attempts, &receipts, &request.Action, &request.Destination, &request.Quantity)
	require.NoError(t, err)
	require.Equal(t, 2, attempts)
	require.Equal(t, 1, receipts)
	require.Equal(t, shipment{Action: "order-7/shipment-1", Destination: "Berlin", Quantity: 2}, request)
}
