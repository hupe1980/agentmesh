package graph_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/event"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/stretchr/testify/require"
)

func TestReviewTransitions(t *testing.T) {
	bus := event.NewBus()
	ctx := event.WithBus(t.Context(), bus)
	var got []event.Event
	bus.Subscribe(event.HandlerFunc(func(_ context.Context, e event.Event) error {
		got = append(got, e)
		return nil
	}), event.EventInterrupt, event.EventResume, event.EventGraphError, event.EventGraphComplete, event.EventCheckpointError)
	build := func(store checkpoint.Checkpointer) *graph.Graph {
		work := func(context.Context, graph.Scope) (*graph.Command, error) { return graph.To(graph.END) }
		g, err := graph.New().Node("one", work, graph.END).Node("two", work, graph.END).Start("one", "two").InterruptBefore("one").InterruptBefore("two").WithWorkflow("review", 1).WithCheckpointer(store, "job").Build()
		require.NoError(t, err)
		return g
	}
	g := build(checkpoint.NewInMemoryCheckpointer())
	_, err := graph.Collect(g.Run(ctx, nil))
	var pause *graph.InterruptError
	require.ErrorAs(t, err, &pause)
	require.Len(t, got, 1)
	require.Equal(t, event.EventInterrupt, got[0].Type)
	require.Equal(t, "job", got[0].RunID)
	require.Equal(t, 2, got[0].Data["pending"])
	require.Equal(t, true, got[0].Data["durable"])
	yes := &graph.ApprovalResponse{Decision: graph.ApprovalApproved, Reason: "private-marker"}
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithApproval("old", "one", yes)))
	require.ErrorIs(t, err, graph.ErrStaleApproval)
	_, err = graph.Collect(g.Resume(ctx, "job"))
	require.ErrorAs(t, err, &pause)
	require.Len(t, got, 1)
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithApproval(pause.PauseID, "one", yes), graph.WithApproval(pause.PauseID, "two", yes)))
	require.NoError(t, err)
	require.Len(t, got, 3)
	require.Equal(t, event.EventResume, got[1].Type)
	require.Equal(t, event.EventGraphComplete, got[2].Type)
	data, err := json.Marshal(got)
	require.NoError(t, err)
	require.NotContains(t, string(data), pause.PauseID)
	require.NotContains(t, string(data), "private-marker")
	got = nil
	_, err = graph.Collect(build(failedStore{checkpoint.NewInMemoryCheckpointer()}).Run(ctx, nil))
	require.ErrorIs(t, err, errDisk)
	require.Len(t, got, 2)
	require.Equal(t, event.EventCheckpointError, got[0].Type)
	require.Equal(t, event.EventGraphError, got[1].Type)
}

func TestReviewSharedBus(t *testing.T) {
	bus := event.NewBus()
	ctx := event.WithBus(t.Context(), bus)
	var mu sync.Mutex
	byJob := map[string][]event.Event{}
	bus.Subscribe(event.HandlerFunc(func(_ context.Context, e event.Event) error {
		mu.Lock()
		defer mu.Unlock()
		byJob[e.RunID] = append(byJob[e.RunID], e)
		return nil
	}), event.EventInterrupt, event.EventResume, event.EventGraphComplete)
	work := func(context.Context, graph.Scope) (*graph.Command, error) { return graph.To(graph.END) }
	build := func() *graph.Builder {
		return graph.New().Node("ship", work, graph.END).Start("ship").InterruptBefore("ship")
	}
	g, err := build().WithWorkflow("orders", 1).WithCheckpointer(checkpoint.NewInMemoryCheckpointer(), "").Build()
	require.NoError(t, err)
	var wg sync.WaitGroup
	for _, job := range []string{"north", "south"} {
		wg.Go(func() {
			_, err := graph.Collect(g.Run(ctx, nil, graph.WithRunID(job)))
			var pause *graph.InterruptError
			if !errors.As(err, &pause) {
				t.Errorf("missing pause for %q: %v", job, err)
				return
			}
			if job == "north" {
				_, err = graph.Collect(g.Resume(ctx, job, graph.WithApproval(pause.PauseID, "ship", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})))
				if err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	require.Len(t, byJob, 2)
	north, south := byJob["north"], byJob["south"]
	require.Len(t, north, 3)
	require.Len(t, south, 1)
	require.Equal(t, event.EventInterrupt, south[0].Type)
	require.NotZero(t, north[0].Attempt)
	require.NotEqual(t, south[0].Attempt, north[0].Attempt)
	require.Greater(t, north[1].Attempt, north[0].Attempt)
	require.Equal(t, north[1].Attempt, north[2].Attempt)
	require.Equal(t, event.EventResume, north[1].Type)
	require.Equal(t, event.EventGraphComplete, north[2].Type)
	transient, err := build().Build()
	require.NoError(t, err)
	_, err = graph.Collect(transient.Run(ctx, nil, graph.WithRunID("temp")))
	var pause *graph.InterruptError
	require.ErrorAs(t, err, &pause)
	require.Len(t, byJob["temp"], 1)
	require.Equal(t, false, byJob["temp"][0].Data["durable"])
}
