package graph_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/pregel"
	"github.com/stretchr/testify/require"
)

var followAt = time.Date(2030, 1, 1, 10, 0, 0, 123, time.FixedZone("local", 3600))

func TestWaitSchedule(t *testing.T) {
	for _, when := range []time.Time{{}, time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)} {
		_, err := graph.Cmd().WaitUntil(when).To("work")
		require.Error(t, err)
	}
	_, err := graph.Cmd().WaitUntil(followAt).WaitUntil(followAt).To("work")
	require.Error(t, err)
	_, err = graph.Cmd().WaitUntil(followAt).End()
	require.Error(t, err)
	for _, mode := range []string{"no-store", "mixed-review", "parallel", "sparse"} {
		t.Run(mode, func(t *testing.T) {
			store := checkpoint.NewInMemoryCheckpointer()
			schedule := func(context.Context, graph.Scope) (*graph.Command, error) {
				return graph.Cmd().WaitUntil(followAt).To("work")
			}
			b := graph.New().Node("plan", schedule, "work").Node("work", func(context.Context, graph.Scope) (*graph.Command, error) { panic("early") }, graph.END).Start("plan").WithClock(func() time.Time { return followAt.Add(-time.Hour) })
			if mode != "no-store" {
				b.WithWorkflow("schedule", 1).WithCheckpointer(store, "job")
			}
			if mode == "mixed-review" {
				b.InterruptAfter("plan")
			}
			if mode == "parallel" {
				b.Node("other", schedule, "work").Start("plan", "other")
			}
			g, err := b.Build()
			require.NoError(t, err)
			_, err = graph.Collect(g.Run(t.Context(), nil, graph.WithCheckpointInterval(100)))
			var wait *graph.WaitError
			if mode != "sparse" {
				require.Error(t, err)
				require.False(t, errors.As(err, &wait))
				return
			}
			require.ErrorAs(t, err, &wait)
			require.Equal(t, followAt.UTC(), wait.Until)
			cp, err := store.Load(t.Context(), "job")
			require.NoError(t, err)
			raw, err := json.Marshal(cp)
			require.NoError(t, err)
			require.Contains(t, string(raw), `"format":4`)
			var read checkpoint.Checkpoint
			require.Error(t, json.Unmarshal([]byte(strings.Replace(string(raw), `"format":4`, `"format":3`, 1)), &read))
			cp.Finished = true
			require.Error(t, cp.ValidateIdentity())
		})
	}
}

func TestWaitRelease(t *testing.T) {
	for _, mode := range []string{"prepared", "approval", "exhausted", "due"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			store := &breakCommit{Checkpointer: checkpoint.NewInMemoryCheckpointer(), failed: mode != "prepared"}
			now := followAt.Add(-time.Second)
			calls, scheduled := 0, 0
			k := graph.NewKey[int]("count")
			b := graph.New(k).WithClock(func() time.Time { return now }).WithWorkflow("wait", 1).WithCheckpointer(store, "job")
			b.Node("plan", func(context.Context, graph.Scope) (*graph.Command, error) {
				scheduled++
				return graph.Set(k, 7).WaitUntil(followAt).To("work")
			}, "work")
			b.Node("work", func(_ context.Context, s graph.Scope) (*graph.Command, error) {
				calls += graph.Get(s, k)
				return graph.To(graph.END)
			}, graph.END).Start("plan")
			if mode == "approval" {
				b.InterruptBefore("work")
			}
			g, err := b.Build()
			require.NoError(t, err)
			limit := 2
			if mode == "exhausted" {
				limit = 1
			}
			_, err = graph.Collect(g.Run(ctx, nil, graph.WithMaxIterations(limit)))
			if mode == "prepared" {
				require.ErrorContains(t, err, "stop after prepare")
				head, inspectErr := g.Inspect(ctx, "job")
				require.NoError(t, inspectErr)
				require.Equal(t, graph.PhasePrepared, head.Phase)
				_, err = graph.Collect(g.Resume(ctx, "job"))
				var waiting *graph.WaitError
				require.ErrorAs(t, err, &waiting)
			}
			var wait *graph.WaitError
			require.ErrorAs(t, err, &wait)
			require.Zero(t, calls)
			now = followAt
			_, err = graph.Collect(g.Resume(ctx, "job"))
			switch mode {
			case "exhausted":
				require.ErrorIs(t, err, pregel.ErrMaxIterationsExceeded)
				require.Zero(t, calls)
				return
			case "approval":
				var pause *graph.InterruptError
				require.ErrorAs(t, err, &pause)
				require.Zero(t, calls)
				_, err = graph.Collect(g.Resume(ctx, "job", graph.WithApproval(pause.PauseID, "work", &graph.ApprovalResponse{Decision: graph.ApprovalApproved, User: "ops"})))
			}
			require.NoError(t, err)
			require.Equal(t, 7, calls)
			require.Equal(t, 1, scheduled)
			summary, err := g.Inspect(ctx, "job")
			require.NoError(t, err)
			require.Equal(t, graph.PhaseFinished, summary.Phase)
			require.True(t, summary.WaitUntil.IsZero())
		})
	}
}
