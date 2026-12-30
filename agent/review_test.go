package agent

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	store "github.com/hupe1980/agentmesh/checkpoint/sql"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/pregel"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
)

func TestReviewedBatch(t *testing.T) {
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "review.db")
	ship := testutil.NewToolBuilder("ship").WithResult("ok").Build()
	lookup := testutil.NewToolBuilder("lookup").WithResult("ok").Build()
	args := `{"id":9007199254740993, "to":"Paris"}`
	revision := "shop-A/v1"
	var deny bool
	policy := func(_ context.Context, c tool.Call) (string, error) {
		if deny && c.Name == "ship" {
			return "", errors.New("access revoked")
		}
		return revision, nil
	}
	build := func() (*graph.Graph, checkpoint.Checkpointer, *sql.DB) {
		db, err := sql.Open("sqlite3", file)
		require.NoError(t, err)
		cp, err := store.NewSQLiteCheckpointer(ctx, db)
		require.NoError(t, err)
		mdl := testutil.NewModelBuilder().WithResponse("done").Build()

		state, err := cp.Load(ctx, "job")
		require.NoError(t, err)
		if state == nil {
			mdl = testutil.NewModelBuilder().WithToolCalls(message.ToolCall{ID: "read", Name: "lookup", Arguments: "{}"}, message.ToolCall{ID: "write", Name: "ship", Arguments: args}).Build()
		}
		g, err := NewReAct(mdl, WithTools(lookup, ship), WithToolReview(ToolReview{Store: cp, Workflow: checkpoint.Workflow{Name: "orders", Revision: 1}, Authorize: policy}))
		require.NoError(t, err)
		return g, cp, db
	}
	g, _, db := build()
	var pause *graph.InterruptError
	for msg, err := range g.Run(ctx, []message.Message{message.NewHumanMessageFromText("ship")}, graph.WithRunID("job")) {
		if err != nil {
			require.ErrorAs(t, err, &pause)
			break
		}
		if ai, ok := msg.(*message.AIMessage); ok {
			ai.ToolCalls[1].Arguments = "{}"
		}
	}
	require.NotNil(t, pause)
	require.NoError(t, db.Close())
	g, cp, db := build()
	defer db.Close()
	state, err := cp.Load(ctx, "job")
	require.NoError(t, err)
	calls, err := PendingToolCalls(state)
	require.NoError(t, err)
	require.Len(t, calls, 2)
	require.Equal(t, args, calls[1].Arguments)
	calls[1].Arguments = "{}"
	approve := func(id string) error {
		_, err := graph.Collect(g.Resume(ctx, "job", graph.WithApproval(id, "tool", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})))
		return err
	}
	require.ErrorIs(t, approve("old"), graph.ErrStaleApproval)
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithResumeValue(pause.PauseID, "tool", graph.MessagesKeyName, nil)))
	require.ErrorIs(t, err, graph.ErrInvalidAnswer)
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithApproval(pause.PauseID, "tool", &graph.ApprovalResponse{Decision: graph.ApprovalRejected})))
	require.ErrorIs(t, err, graph.ErrApprovalRejected)
	deny = true
	require.ErrorContains(t, approve(pause.PauseID), "access revoked")
	deny = false
	revision = "shop-B/v1"
	require.ErrorIs(t, approve(pause.PauseID), ErrProposalChanged)
	revision = "shop-A/v1"
	old := ship.DescriptionValue
	ship.DescriptionValue = "changed"
	require.ErrorIs(t, approve(pause.PauseID), ErrProposalChanged)
	ship.DescriptionValue = old
	require.Zero(t, ship.CallCount())
	require.Zero(t, lookup.CallCount())
	require.NoError(t, approve(pause.PauseID))
	require.Equal(t, 1, lookup.CallCount())
	require.Equal(t, 1, ship.CallCount())
	require.Equal(t, args, ship.LastInput())
	require.ErrorIs(t, approve(pause.PauseID), graph.ErrStaleApproval)
	state, err = cp.Load(ctx, "job")
	require.NoError(t, err)
	_, err = PendingToolCalls(state)
	require.Error(t, err)
}

type unavailableReviewStore struct{ checkpoint.Checkpointer }

func (s unavailableReviewStore) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if cp.PauseID != "" {
		return errors.New("review store unavailable")
	}
	return s.Checkpointer.Save(ctx, cp)
}

func TestReviewSaveFailure(t *testing.T) {
	ctx := t.Context()
	action := testutil.NewToolBuilder("ship").WithResult("ok").Build()
	mdl := testutil.NewModelBuilder().WithToolCalls(message.ToolCall{ID: "first", Name: "ship", Arguments: "{}"}).Build()
	store := unavailableReviewStore{checkpoint.NewInMemoryCheckpointer()}
	g, err := NewReAct(mdl, WithTools(action), WithToolReview(ToolReview{
		Store: store, Workflow: checkpoint.Workflow{Name: "orders", Revision: 1}, Authorize: func(context.Context, tool.Call) (string, error) { return "account/v1", nil },
	}))
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("ship")}, graph.WithRunID("job")))
	require.ErrorContains(t, err, "review store unavailable")
	_, err = graph.Collect(g.Resume(ctx, "job"))
	require.ErrorContains(t, err, "review store unavailable")
	require.Zero(t, action.CallCount())
}

func TestReviewedTurnBudget(t *testing.T) {
	ctx := t.Context()
	lookup := testutil.NewToolBuilder("lookup").WithResult("ok").Build()
	mdl := testutil.NewModelBuilder().WithToolCalls(message.ToolCall{ID: "read", Name: "lookup", Arguments: "{}"}).WithResponse("unexpected").Build()
	review := ToolReview{Store: checkpoint.NewInMemoryCheckpointer(), Workflow: checkpoint.Workflow{Name: "review", Revision: 1}, Authorize: func(context.Context, tool.Call) (string, error) { return "v1", nil }}
	g, err := NewReAct(mdl, WithTools(lookup), WithToolReview(review), WithMaxIterations(2))
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("lookup")}, graph.WithRunID("job")))
	var pause *graph.InterruptError
	require.ErrorAs(t, err, &pause)
	out, err := graph.Collect(g.Resume(ctx, "job", graph.WithMaxIterations(30), graph.WithApproval(pause.PauseID, "tool", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})))
	require.ErrorIs(t, err, pregel.ErrMaxIterationsExceeded)
	require.Len(t, out, 1)
	require.Equal(t, 1, lookup.CallCount())
}
