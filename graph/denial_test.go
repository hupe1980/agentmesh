package graph_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/stretchr/testify/require"
)

type faultStore struct {
	checkpoint.Checkpointer
	before, after error
	saves         int
}

func (s *faultStore) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	s.saves++
	if s.before != nil {
		return s.before
	}
	if err := s.Checkpointer.Save(ctx, cp); err != nil {
		return err
	}
	return s.after
}

func TestDenyReview(t *testing.T) {
	ctx := t.Context()
	for _, after := range []bool{false, true} {
		t.Run(map[bool]string{false: "before", true: "after"}[after], func(t *testing.T) {
			store := &faultStore{Checkpointer: checkpoint.NewInMemoryCheckpointer()}
			calls := 0
			work := func(context.Context, graph.Scope) (*graph.Command, error) { calls++; return graph.To(graph.END) }
			build := func(rev uint64) *graph.Graph {
				b := graph.New().Node("write", work, graph.END).Start("write").WithWorkflow("test", rev).WithCheckpointer(store, "job")
				if after {
					b.InterruptAfter("write")
				} else {
					b.InterruptBefore("write")
				}
				g, err := b.Build()
				require.NoError(t, err)
				return g
			}
			g := build(1)
			_, err := graph.Collect(g.Run(ctx, nil, graph.WithMaxIterations(1)))
			var pause *graph.InterruptError
			require.ErrorAs(t, err, &pause)
			id := pause.PauseID
			original, err := store.Load(ctx, "job")
			require.NoError(t, err)
			initial := store.saves
			for _, bad := range []string{"", " x", "\n", "a\x00b", "\xff", strings.Repeat("x", 129)} {
				require.Error(t, g.Reject(ctx, "job", id, bad))
			}
			require.ErrorIs(t, g.Reject(ctx, "other", id, "reviewer"), graph.ErrCheckpointNotFound)
			require.ErrorIs(t, build(2).Reject(ctx, "job", id, "reviewer"), graph.ErrIncompatibleCheckpoint)
			require.ErrorIs(t, g.Reject(ctx, "job", "old", "reviewer"), graph.ErrStaleApproval)
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			require.ErrorIs(t, g.Reject(cancelled, "job", id, "reviewer"), context.Canceled)
			require.Equal(t, initial, store.saves)
			require.NoError(t, g.Reject(ctx, "job", id, "reviewer"))
			for range 100 {
				_, err = graph.Collect(g.Resume(ctx, "job", graph.WithApproval(id, "write", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})))
				require.ErrorIs(t, err, graph.ErrStaleApproval)
				require.ErrorIs(t, g.Reject(ctx, "job", id, "reviewer"), graph.ErrStaleApproval)
			}
			_, err = graph.Collect(g.Resume(ctx, "job"))
			require.ErrorIs(t, err, graph.ErrApprovalRejected)
			_, err = graph.Collect(g.Continue(ctx, "job", original.Superstep, map[string]any{"invalid": 1}))
			require.ErrorIs(t, err, graph.ErrInvalidContinuation)
			_, err = graph.Collect(g.Run(ctx, nil))
			require.ErrorIs(t, err, graph.ErrRunExists)
			cp, err := store.Load(ctx, "job")
			require.NoError(t, err)
			require.Equal(t, initial+1, store.saves)
			require.Equal(t, original.Superstep, cp.Superstep)
			require.Equal(t, original.Turn, cp.Turn)
			require.Equal(t, original.State, cp.State)
			require.Equal(t, checkpoint.StopDenied, cp.Stop.Kind)
			require.Equal(t, int(cp.Superstep), calls)
			require.Len(t, cp.ApprovalMetadata.ApprovalHistory, 1)
		})
	}
}

func TestDenyReviewLostAcknowledgment(t *testing.T) {
	ctx := t.Context()
	fault := errors.New("write failed")
	for _, lostAck := range []bool{true, false} {
		store := &faultStore{Checkpointer: checkpoint.NewInMemoryCheckpointer()}
		work := func(context.Context, graph.Scope) (*graph.Command, error) { panic("unexpected work") }
		g, err := graph.New().Node("a", work, graph.END).Node("b", work, graph.END).Start("b", "a").InterruptBefore("b").InterruptBefore("a").WithWorkflow("test", 1).WithCheckpointer(store, "job").Build()
		require.NoError(t, err)
		_, err = graph.Collect(g.Run(ctx, nil))
		var pause *graph.InterruptError
		require.ErrorAs(t, err, &pause)
		if lostAck {
			store.after = fault
		} else {
			store.before = fault
		}
		require.ErrorIs(t, g.Reject(ctx, "job", pause.PauseID, "operator"), fault)
		cp, err := store.Load(ctx, "job")
		require.NoError(t, err)
		if lostAck {
			require.Equal(t, []string{"a", "b"}, cp.Stop.Nodes)
			require.False(t, cp.HasPendingApprovals())
			require.Len(t, cp.ApprovalMetadata.ApprovalHistory, 1)
		} else {
			require.Nil(t, cp.Stop)
			require.Equal(t, pause.PauseID, cp.PauseID)
		}
	}
}

func TestDenyReviewWithoutHydration(t *testing.T) {
	ctx := t.Context()
	work := func(context.Context, graph.Scope) (*graph.Command, error) { panic("unexpected work") }
	build := func(store checkpoint.Checkpointer) *graph.Graph {
		b := graph.New().Node("ship", work, graph.END).Start("ship").InterruptBefore("ship").WithWorkflow("orders", 1)
		if store != nil {
			b.WithCheckpointer(store, "job")
		}
		g, err := b.Build()
		require.NoError(t, err)
		return g
	}
	require.Error(t, build(nil).Reject(ctx, "job", "id", "ops"))
	store := checkpoint.NewInMemoryCheckpointer()
	g := build(store)
	acquired := 0
	client := graph.NewManagedValue("client", 0, graph.WithManagedValueRequired(), graph.WithManagedValueRehydrator(func(context.Context) error { acquired++; return nil }))
	_, err := graph.Collect(g.Run(ctx, nil, graph.WithManagedValues(client)))
	var pause *graph.InterruptError
	require.ErrorAs(t, err, &pause)
	before, err := store.Load(ctx, "job")
	require.NoError(t, err)
	require.NotEmpty(t, before.ManagedValues)
	malformed := *before
	malformed.State = map[string]any{"unregistered": 1}
	require.NoError(t, store.Save(ctx, &malformed))
	require.ErrorContains(t, g.Reject(ctx, "job", pause.PauseID, "ops"), "unregistered")
	require.NoError(t, store.Save(ctx, before))
	invalid := &graph.ApprovalResponse{Decision: "rejected", User: "ops"}
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithApproval(pause.PauseID, "ship", invalid), graph.WithManagedValues(client)))
	require.Error(t, err)
	require.NoError(t, g.Reject(ctx, "job", pause.PauseID, "ops"))
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithManagedValues(client)))
	require.ErrorIs(t, err, graph.ErrApprovalRejected)
	require.Zero(t, acquired)
	after, err := store.Load(ctx, "job")
	require.NoError(t, err)
	require.Equal(t, before.ManagedValues, after.ManagedValues)
}

func TestDenyReviewAfterInput(t *testing.T) {
	ctx := t.Context()
	store := &faultStore{Checkpointer: checkpoint.NewInMemoryCheckpointer()}
	address := graph.NewKey[string]("address")
	work := func(context.Context, graph.Scope) (*graph.Command, error) {
		panic("answer or refusal executed a sibling")
	}
	g, err := graph.New(address).Node("ask", work, graph.END).Node("ship", work, graph.END).
		Start("ask", "ship").InterruptBefore("ask", graph.WithInputKey(address)).InterruptBefore("ship").
		WithWorkflow("orders", 1).WithCheckpointer(store, "job").Build()
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(ctx, nil))
	var pause *graph.InterruptError
	require.ErrorAs(t, err, &pause)
	first := pause.PauseID
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithResumeValue(first, "ask", address.Name(), "Paris"),
		graph.WithApproval(first, "ship", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})))
	require.ErrorAs(t, err, &pause)
	require.NotEqual(t, first, pause.PauseID)
	initial := store.saves
	require.ErrorIs(t, g.Reject(ctx, "job", first, "ops"), graph.ErrStaleApproval)
	require.Equal(t, initial, store.saves)
	require.NoError(t, g.Reject(ctx, "job", pause.PauseID, "ops"))
	cp, err := store.Load(ctx, "job")
	require.NoError(t, err)
	require.Zero(t, cp.Superstep)
	require.Equal(t, "Paris", cp.State[address.Name()])
	require.Empty(t, cp.AnsweredNodes)
	require.Equal(t, []string{"ship"}, cp.Stop.Nodes)
	history, err := store.GetApprovalHistory(ctx, "job")
	require.NoError(t, err)
	require.Len(t, history, 2)
	require.Equal(t, first, history[0].PauseID)
	require.Equal(t, pause.PauseID, history[1].PauseID)
}
