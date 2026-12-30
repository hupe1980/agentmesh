package graph_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/event"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/stretchr/testify/require"
)

// Only Load is available. Any write, queue or historical read would panic.
type inspectionStore struct {
	checkpoint.Checkpointer
	head   *checkpoint.Checkpoint
	reads  int
	err    error
	cancel context.CancelFunc
}

func (s *inspectionStore) Load(_ context.Context, id string) (*checkpoint.Checkpoint, error) {
	s.reads++
	if id != "order" {
		return nil, errors.New("wrong job")
	}
	if s.cancel != nil {
		s.cancel()
	}
	return s.head, s.err
}

type privateOrder string

func (*privateOrder) UnmarshalJSON([]byte) error {
	panic("inspection called a state decoder")
}

func inspectingGraph(t *testing.T, s checkpoint.Checkpointer) *graph.Graph {
	t.Helper()
	work := func(context.Context, graph.Scope) (*graph.Command, error) { panic("ran node") }
	guard := graph.WithApprovalGuard(func(context.Context, graph.ReadOnlyScope) (bool, string, error) {
		panic("ran guard")
	})
	g, err := graph.New(graph.NewKey[privateOrder]("private-key")).
		Node("ship", work, "pack", graph.END).Node("pack", work, graph.END).Start("ship").
		InterruptBefore("ship", guard).InterruptAfter("ship", guard).
		WithRunMiddleware(func(graph.RunFunc) graph.RunFunc { panic("ran middleware") }).
		WithWorkflow("orders", 1).WithCheckpointer(s, "different-default").Build()
	require.NoError(t, err)
	return g
}

func inspectionHead() *checkpoint.Checkpoint {
	return &checkpoint.Checkpoint{
		Workflow: checkpoint.Workflow{Name: "orders", Revision: 1},
		RunID:    "order", Superstep: 4, Turn: checkpoint.Turn{StartStep: 2, Limit: 2},
		Committed: true, NextNodes: []string{"ship"},
		State:         map[string]any{"private-key": "private-payload"},
		ManagedValues: []checkpoint.ManagedValueDescriptor{{Name: "private-client", Required: true}},
	}
}

func inspectPause(cp *checkpoint.Checkpoint, after bool) {
	cp.PauseID = "private-token"
	cp.PausedNodes = []string{"ship"}
	cp.ApprovalMetadata = &checkpoint.ApprovalMetadata{PendingApprovals: map[string]*checkpoint.PendingApproval{
		"ship": {NodeName: "ship", Reason: "private-detail"},
	}}
	if after {
		cp.PauseAfter = true
		cp.CompletedNodes = []string{"ship"}
		cp.NextNodes = nil
	}
}

func inspectStop(cp *checkpoint.Checkpoint, kind checkpoint.StopKind) {
	cp.NextNodes = nil
	cp.Stop = &checkpoint.Stop{Kind: kind, PauseID: "private-token", Nodes: []string{"ship"}, Phase: "before"}
	record := checkpoint.ApprovalRecord{PauseID: cp.Stop.PauseID, Timestamp: time.Now(), User: "private-reviewer"}
	if kind == checkpoint.StopDenied {
		record.Decision, record.Phase, record.Nodes = "denied", "before", cp.Stop.Nodes
	} else {
		cp.Stop.Count = 1
		record.Decision, record.NodeName = "approved", "ship"
		if kind == checkpoint.StopClosed {
			cp.Stop.Closure = &checkpoint.Closure{CaseID: "private-case", User: "private-closer", Timestamp: time.Now()}
		}
	}
	cp.ApprovalMetadata = &checkpoint.ApprovalMetadata{ApprovalHistory: []checkpoint.ApprovalRecord{record}}
}

func TestInspectRun(t *testing.T) {
	bus := event.NewBus()
	bus.Subscribe(event.HandlerFunc(func(context.Context, event.Event) error { panic("published an execution event") }))
	ctx := event.WithBus(t.Context(), bus)
	for _, test := range []struct {
		name      string
		phase     graph.RunPhase
		remaining int
		prepare   func(*checkpoint.Checkpoint)
	}{
		{"frontier", graph.PhaseFrontier, 1, func(cp *checkpoint.Checkpoint) { cp.Superstep-- }},
		{"exhausted", graph.PhaseFrontier, 0, func(*checkpoint.Checkpoint) {}},
		{"prepared-final", graph.PhasePrepared, 0, func(cp *checkpoint.Checkpoint) {
			cp.Committed, cp.CompletedNodes, cp.NextNodes = false, []string{"ship"}, nil
			cp.PendingWrites = []checkpoint.PendingWrite{{NodeName: "ship", Channel: "private-key", Value: "private-write"}}
		}},
		{"before", graph.PhaseBeforeReview, 0, func(cp *checkpoint.Checkpoint) { inspectPause(cp, false) }},
		{"after", graph.PhaseAfterReview, 0, func(cp *checkpoint.Checkpoint) { inspectPause(cp, true) }},
		{"denied-at-entry", graph.PhaseDenied, 2, func(cp *checkpoint.Checkpoint) {
			cp.Superstep, cp.Turn.StartStep = 0, 0
			inspectStop(cp, checkpoint.StopDenied)
		}},
		{"unresolved", graph.PhaseReconciliationRequired, 0, func(cp *checkpoint.Checkpoint) { inspectStop(cp, checkpoint.StopReconcile) }},
		{"closed", graph.PhaseClosed, 0, func(cp *checkpoint.Checkpoint) { inspectStop(cp, checkpoint.StopClosed) }},
		{"finished", graph.PhaseFinished, 0, func(cp *checkpoint.Checkpoint) { cp.NextNodes, cp.Finished = nil, true }},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := &inspectionStore{head: inspectionHead()}
			test.prepare(store.head)
			before, err := json.Marshal(store.head)
			require.NoError(t, err)
			g := inspectingGraph(t, store)
			for i := 1; i <= 2; i++ {
				summary, err := g.Inspect(ctx, "order")
				require.NoError(t, err)
				require.Equal(t, i, store.reads)
				require.Equal(t, graph.RunSummary{Phase: test.phase, Superstep: store.head.Superstep, RemainingSteps: test.remaining}, summary)
				wire, err := json.Marshal(summary)
				require.NoError(t, err)
				var fields map[string]any
				require.NoError(t, json.Unmarshal(wire, &fields))
				require.Equal(t, map[string]any{"phase": string(test.phase), "superstep": float64(store.head.Superstep), "remaining_steps": float64(test.remaining)}, fields)
			}
			after, err := json.Marshal(store.head)
			require.NoError(t, err)
			require.Equal(t, before, after)
		})
	}
}

func TestInspectRejectsInvalid(t *testing.T) {
	ctx := t.Context()
	_, err := inspectingGraph(t, nil).Inspect(ctx, "order")
	require.Error(t, err)
	var absent *inspectionStore
	_, err = graph.New().WithWorkflow("orders", 1).WithCheckpointer(absent, "order").Build()
	require.ErrorContains(t, err, "checkpoint store")
	store := &inspectionStore{}
	g := inspectingGraph(t, store)
	_, err = g.Inspect(ctx, "")
	require.ErrorIs(t, err, checkpoint.ErrEmptyRunID)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = g.Inspect(cancelled, "order")
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, store.reads)
	_, err = g.Inspect(ctx, "order")
	require.ErrorIs(t, err, graph.ErrCheckpointNotFound)
	store.err = errors.New("store unavailable")
	_, err = g.Inspect(ctx, "order")
	require.ErrorIs(t, err, store.err)
	store.err = nil
	store.head = inspectionHead()
	store.head.Workflow.Revision++
	_, err = g.Inspect(ctx, "order")
	require.ErrorIs(t, err, graph.ErrIncompatibleCheckpoint)
	loading, cancel := context.WithCancel(ctx)
	defer cancel()
	store.cancel = cancel
	store.head = inspectionHead()
	_, err = g.Inspect(loading, "order")
	require.ErrorIs(t, err, context.Canceled)

	for name, damage := range map[string]func(*checkpoint.Checkpoint){
		"other-job":   func(cp *checkpoint.Checkpoint) { cp.RunID = "foreign" },
		"turn":        func(cp *checkpoint.Checkpoint) { cp.Turn.Limit = 1 },
		"frontier":    func(cp *checkpoint.Checkpoint) { cp.NextNodes = nil },
		"index-only":  func(cp *checkpoint.Checkpoint) { cp.PendingDecision = true },
		"unknown-key": func(cp *checkpoint.Checkpoint) { cp.State["foreign"] = true },
		"unknown-write": func(cp *checkpoint.Checkpoint) {
			cp.Committed = false
			cp.CompletedNodes = []string{"ship"}
			cp.PendingWrites = []checkpoint.PendingWrite{{NodeName: "ship", Channel: "foreign"}}
		},
		"undeclared-guard": func(cp *checkpoint.Checkpoint) {
			inspectPause(cp, false)
			cp.NextNodes, cp.PausedNodes = []string{"pack"}, []string{"pack"}
			cp.ApprovalMetadata.PendingApprovals = map[string]*checkpoint.PendingApproval{"pack": {NodeName: "pack"}}
		},
		"broken-stop": func(cp *checkpoint.Checkpoint) { inspectStop(cp, checkpoint.StopClosed); cp.Stop.Closure = nil },
	} {
		t.Run(name, func(t *testing.T) {
			store := &inspectionStore{head: inspectionHead()}
			damage(store.head)
			summary, err := inspectingGraph(t, store).Inspect(ctx, "order")
			require.Error(t, err)
			require.Zero(t, summary)
			require.Equal(t, 1, store.reads)
		})
	}
}

func TestInspectActiveWriter(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})
	g, err := graph.New().Node("ship", func(ctx context.Context, _ graph.Scope) (*graph.Command, error) {
		close(started)
		select {
		case <-ctx.Done():
			return graph.Fail(ctx.Err())
		case <-release:
			return graph.To(graph.END)
		}
	}, graph.END).Start("ship").InterruptBefore("ship").WithWorkflow("orders", 1).WithCheckpointer(checkpoint.NewInMemoryCheckpointer(), "job").Build()
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(ctx, nil))
	var pause *graph.InterruptError
	require.ErrorAs(t, err, &pause)
	done := make(chan error, 1)
	go func() {
		_, runErr := graph.Collect(g.Resume(ctx, "job", graph.WithApproval(pause.PauseID, "ship", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})))
		done <- runErr
	}()
	select {
	case err := <-done:
		t.Fatalf("worker stopped early: %v", err)
	case <-started:
	}
	during, err := g.Inspect(ctx, "job")
	require.NoError(t, err)
	require.Equal(t, graph.PhaseBeforeReview, during.Phase)
	close(release)
	require.NoError(t, <-done)
	after, err := g.Inspect(ctx, "job")
	require.NoError(t, err)
	require.Equal(t, graph.PhaseFinished, after.Phase)
}
