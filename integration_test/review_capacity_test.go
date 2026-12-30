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
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
	"github.com/stretchr/testify/require"
)

type limitedReview struct {
	checkpoint.Checkpointer
	limit int
	peak  int
	fault string
	last  *checkpoint.Checkpoint
}

func (s *limitedReview) CheckSize(_ context.Context, cp *checkpoint.Checkpoint) error {
	b, e := json.Marshal(cp)
	if e != nil {
		return e
	}
	s.peak = max(s.peak, len(b))
	if len(b) > s.limit {
		return checkpoint.ErrTooLarge
	}
	return nil
}

func (s *limitedReview) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if err := s.CheckSize(ctx, cp); err != nil {
		return err
	}
	if cp.Stop != nil && cp.Stop.Kind == checkpoint.StopReconcile && s.fault == "before" {
		return errors.New("offline")
	}
	if err := s.Checkpointer.Save(ctx, cp); err != nil {
		return err
	}
	s.last = cp
	if cp.Stop != nil && cp.Stop.Kind == checkpoint.StopReconcile && s.fault == "after" {
		return errors.New("lost ack")
	}
	return nil
}

func TestReviewCapacityRecovery(t *testing.T) {
	for _, interval := range []int{1, 100} {
		for _, mode := range []string{"before", "after", "refuse", "oversize", "failed"} {
			t.Run(fmt.Sprintf("%s/interval-%d", mode, interval), func(t *testing.T) {
				ctx := t.Context()
				s := &limitedReview{Checkpointer: checkpoint.NewInMemoryCheckpointer(), limit: 10000, fault: mode}
				mdl := testutil.NewModelBuilder().WithToolCalls(message.ToolCall{ID: "a", Name: "lookup", Arguments: "{}"}).WithResponse("done").Build()
				lookup := testutil.NewToolBuilder("lookup").WithCall(func(context.Context, string) (any, error) {
					if mode == "failed" {
						return nil, errors.New("failed")
					}
					return strings.Repeat("x", 13000), nil
				}).Build()
				g, err := agent.NewReAct(mdl, agent.WithTools(lookup), agent.WithToolReview(agent.ToolReview{Store: s, Workflow: checkpoint.Workflow{Name: "fixture", Revision: 1}, Authorize: func(context.Context, tool.Call) (string, error) { return "local", nil }}))
				require.NoError(t, err)
				_, err = graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("test")}, graph.WithRunID("job"), graph.WithCheckpointInterval(interval)))
				var pause *graph.InterruptError
				require.ErrorAs(t, err, &pause)
				if mode == "refuse" {
					s.limit = s.peak
				}
				approve := func() error {
					_, err := graph.Collect(g.Resume(ctx, "job", graph.WithCheckpointInterval(interval), graph.WithApproval(pause.PauseID, "tool", &graph.ApprovalResponse{Decision: graph.ApprovalApproved, User: strings.Repeat("<", 128)})))
					return err
				}
				err = approve()
				require.Error(t, err)
				if mode == "before" || mode == "refuse" {
					if mode == "refuse" {
						require.ErrorIs(t, err, checkpoint.ErrTooLarge)
						require.NotErrorIs(t, err, graph.ErrReviewSave)
					} else {
						require.ErrorIs(t, err, graph.ErrReviewSave)
					}
					require.Zero(t, lookup.CallCount())
					require.NoError(t, g.Reject(ctx, "job", pause.PauseID, "reviewer"))
					return
				}
				require.ErrorIs(t, approve(), graph.ErrStaleApproval)
				_, retryErr := graph.Collect(g.Resume(ctx, "job"))
				require.ErrorIs(t, retryErr, graph.ErrReconciliationRequired)
				if mode == "after" {
					require.ErrorIs(t, err, graph.ErrReviewSave)
					require.Zero(t, lookup.CallCount())
				} else {
					require.Equal(t, 1, lookup.CallCount())
				}
				if mode == "oversize" {
					require.ErrorIs(t, err, graph.ErrReconciliationRequired)
					require.ErrorIs(t, err, checkpoint.ErrTooLarge)
					require.NotErrorIs(t, err, graph.ErrReviewSave)
				}
				if mode == "failed" {
					require.Equal(t, []checkpoint.Outcome{checkpoint.Failed}, s.last.Stop.Statuses)
					s.limit = s.peak
				}
				require.NoError(t, g.CloseReview(ctx, "job", pause.PauseID, strings.Repeat("<", 128), strings.Repeat("a", 128)))
				summary, err := g.Inspect(ctx, "job")
				require.NoError(t, err)
				require.Equal(t, graph.PhaseClosed, summary.Phase)
			})
		}
	}
}
