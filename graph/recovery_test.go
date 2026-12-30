package graph_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/stretchr/testify/require"
)

func TestDecisionIsScopedToOneOccurrence(t *testing.T) {
	ctx := context.Background()
	var calls atomic.Int32
	store := checkpoint.NewInMemoryCheckpointer()
	g, err := graph.New().Node("write", func(context.Context, graph.Scope) (*graph.Command, error) {
		calls.Add(1)
		return graph.To("write")
	}, "write").Start("write").InterruptBefore("write").WithWorkflow("test", 1).WithCheckpointer(store, "job").Build()
	require.NoError(t, err)
	var pause *graph.InterruptError
	_, err = graph.Collect(g.Run(ctx, nil))
	require.ErrorAs(t, err, &pause)
	first := pause.PauseID
	require.NotEmpty(t, first)
	origin, err := store.Load(ctx, "job")
	require.NoError(t, err)
	require.Equal(t, first, origin.PauseID)
	_, err = graph.Collect(g.Run(ctx, nil))
	require.ErrorIs(t, err, graph.ErrRunExists)
	_, err = graph.Collect(g.Resume(ctx, "job"))
	require.ErrorAs(t, err, &pause)
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithApproval(pause.PauseID, "write", &graph.ApprovalResponse{Decision: graph.ApprovalDecision("rejected")})))
	require.Error(t, err)
	require.Zero(t, calls.Load())
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithApproval(pause.PauseID, "write", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})))
	require.ErrorAs(t, err, &pause)
	require.NotEqual(t, first, pause.PauseID)
	approve := &graph.ApprovalResponse{Decision: graph.ApprovalApproved}
	for _, id := range []string{"", first} {
		_, err = graph.Collect(g.Resume(ctx, "job", graph.WithApproval(id, "write", approve)))
		require.ErrorIs(t, err, graph.ErrStaleApproval)
	}
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithCheckpoint(origin), graph.WithApproval(first, "write", approve)))
	require.Error(t, err)
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithApproval(pause.PauseID, "write", approve), graph.WithResumeValue(pause.PauseID, "write", "invalid", true)))
	require.Error(t, err)
	_, err = graph.Collect(g.Run(ctx, nil, graph.WithRunID("second")))
	var other *graph.InterruptError
	require.ErrorAs(t, err, &other)
	_, err = graph.Collect(g.Resume(ctx, "second", graph.WithApproval(pause.PauseID, "write", approve)))
	require.ErrorIs(t, err, graph.ErrStaleApproval)
	require.Equal(t, int32(1), calls.Load())
}

func TestForeignResume(t *testing.T) {
	var calls atomic.Int32
	g, err := graph.New().Node("start", func(context.Context, graph.Scope) (*graph.Command, error) {
		calls.Add(1)
		return graph.To(graph.END)
	}, graph.END).Start("start").Build()
	require.NoError(t, err)
	for _, cp := range []*checkpoint.Checkpoint{{RunID: "other"}, {RunID: "job", PausedNodes: []string{"missing"}}, {RunID: "job", State: map[string]any{"invalid": true}}} {
		_, err = graph.Collect(g.Resume(context.Background(), "job", graph.WithCheckpoint(cp)))
		require.Error(t, err)
	}
	require.Zero(t, calls.Load())
}

type failedStore struct {
	*checkpoint.InMemoryCheckpointer
}

var errDisk = errors.New("cannot save")

func (failedStore) Save(context.Context, *checkpoint.Checkpoint) error { return errDisk }
func TestPauseSaveFailure(t *testing.T) {
	g, err := graph.New().Node("start", func(context.Context, graph.Scope) (*graph.Command, error) {
		return graph.To(graph.END)
	}, graph.END).Start("start").InterruptBefore("start").WithWorkflow("test", 1).WithCheckpointer(failedStore{checkpoint.NewInMemoryCheckpointer()}, "job").Build()
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(context.Background(), nil))
	require.ErrorIs(t, err, errDisk)
}

func TestStableParallelWrites(t *testing.T) {
	list := graph.NewListKey[string]("list")
	values := graph.NewMapKey[string, int]("values")
	var previous map[string]int
	worker := func(_ context.Context, s graph.Scope) (*graph.Command, error) {
		return graph.Set(list, []string{s.NodeName()}).With(graph.SetValue(values, map[string]int{s.NodeName(): 1})).To("join")
	}
	g, err := graph.New(list, values).Node("seed", func(context.Context, graph.Scope) (*graph.Command, error) {
		return graph.Set(values, map[string]int{"seed": 1}).To("z", "a")
	}, "a", "z").Node("z", worker, "join").Node("a", worker, "join").Node("join", func(_ context.Context, s graph.Scope) (*graph.Command, error) {
		return graph.Reply(message.NewAIMessageFromText(fmt.Sprint(graph.Get(s, list)))).End()
	}, graph.END).Start("seed").WithNodeMiddleware(func(next graph.NodeFunc) graph.NodeFunc {
		return func(ctx context.Context, s graph.Scope) (*graph.Command, error) {
			if s.NodeName() == "a" {
				previous = graph.Get(s, values)
			}
			return next(ctx, s)
		}
	}).Build()
	require.NoError(t, err)
	for i := range 50 {
		got, err := graph.Last(g.Run(context.Background(), nil, graph.WithMaxConcurrency(i%3+1)))
		require.NoError(t, err)
		require.Equal(t, "[a z]", got.String())
		require.Len(t, previous, 1)
	}
}

func TestEarlyStopCancelsProducer(t *testing.T) {
	var stopped atomic.Bool
	g, err := graph.New().Node("stream", func(ctx context.Context, s graph.Scope) (*graph.Command, error) {
		s.Stream(message.NewAIMessageFromText("first"))
		<-ctx.Done()
		stopped.Store(true)
		return graph.Fail(ctx.Err())
	}, graph.END).Start("stream").Build()
	require.NoError(t, err)
	for range g.Run(t.Context(), nil) {
		break
	}
	require.True(t, stopped.Load())
}

func TestParallelGuardHistory(t *testing.T) {
	ctx := t.Context()
	store := checkpoint.NewInMemoryCheckpointer()
	var calls atomic.Int32
	work := func(context.Context, graph.Scope) (*graph.Command, error) { calls.Add(1); return graph.To("done") }
	g, err := graph.New().Node("a", work, "done").Node("b", work, "done").Node("done", func(context.Context, graph.Scope) (*graph.Command, error) { return graph.To(graph.END) }, graph.END).
		Start("b", "a").InterruptBefore("b").InterruptBefore("a", graph.WithApprovalGuard(func(context.Context, graph.ReadOnlyScope) (bool, string, error) { return true, "check total", nil })).
		InterruptAfter("a").InterruptBefore("done").WithWorkflow("test", 1).WithCheckpointer(store, "job").Build()
	require.NoError(t, err)
	var pause *graph.InterruptError
	_, err = graph.Collect(g.Run(ctx, nil))
	require.ErrorAs(t, err, &pause)
	require.Equal(t, []string{"a", "b"}, pause.Pending)
	queue, err := store.ListPendingApprovals(ctx)
	require.NoError(t, err)
	require.Len(t, queue, 1)
	require.Equal(t, "check total", queue[0].ApprovalMetadata.PendingApprovals["a"].Reason)
	allow := func(name string) graph.ResumeOption {
		return graph.WithApproval(pause.PauseID, name, &graph.ApprovalResponse{Decision: graph.ApprovalApproved})
	}
	first := pause.PauseID
	require.Equal(t, first, queue[0].PauseID)
	for _, opts := range [][]graph.ResumeOption{
		{allow("a"), allow("a"), allow("b")},
		{allow("a"), graph.WithApproval("different", "b", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})},
		{allow("a"), graph.WithApproval(first, "b", &graph.ApprovalResponse{Decision: graph.ApprovalDecision("rejected")})},
	} {
		_, err = graph.Collect(g.Resume(ctx, "job", opts...))
		require.Error(t, err)
		require.Zero(t, calls.Load())
	}
	_, err = graph.Collect(g.Resume(ctx, "job", allow("a")))
	require.ErrorAs(t, err, &pause)
	require.Zero(t, calls.Load())
	_, err = graph.Collect(g.Resume(ctx, "job", allow("a"), allow("b")))
	require.ErrorAs(t, err, &pause)
	require.False(t, pause.Before)
	after := pause.PauseID
	require.NotEqual(t, first, after)
	_, err = graph.Collect(g.Resume(ctx, "job", allow("a")))
	require.ErrorAs(t, err, &pause)
	require.Equal(t, "done", pause.NodeName)
	_, err = graph.Collect(g.Resume(ctx, "job", allow("done")))
	require.NoError(t, err)
	require.Equal(t, int32(2), calls.Load())
	history, err := store.GetApprovalHistory(ctx, "job")
	require.NoError(t, err)
	require.Len(t, history, 4)
	require.NotEqual(t, after, pause.PauseID)
	for i, id := range []string{first, first, after, pause.PauseID} {
		require.Equal(t, id, history[i].PauseID)
	}
}

func TestRejectedRouteDoesNotPublishSibling(t *testing.T) {
	for _, dest := range []string{"unknown", "outside"} {
		g, err := graph.New().Node("bad", func(context.Context, graph.Scope) (*graph.Command, error) { return graph.To(dest) }, graph.END).
			Node("outside", func(context.Context, graph.Scope) (*graph.Command, error) { return graph.To(graph.END) }, graph.END).
			Node("sibling", func(context.Context, graph.Scope) (*graph.Command, error) {
				return graph.Reply(message.NewAIMessageFromText("uncommitted")).End()
			}, graph.END).
			Start("sibling", "bad").Build()
		require.NoError(t, err)
		got, err := graph.Collect(g.Run(t.Context(), nil))
		require.ErrorIs(t, err, graph.ErrInvalidTarget)
		require.Empty(t, got)
	}
}

func TestCompiledGraphIsolated(t *testing.T) {
	targets := []string{"finish"}
	builder := graph.New().Node("start", func(context.Context, graph.Scope) (*graph.Command, error) { return graph.To("finish") }, targets...).
		Node("finish", func(context.Context, graph.Scope) (*graph.Command, error) {
			return graph.Reply(message.NewAIMessageFromText("ok")).End()
		}, graph.END).Start("start")
	g, err := builder.Build()
	require.NoError(t, err)
	targets[0] = "wrong"
	builder.Node("start", nil).Start("wrong")
	info, err := g.GetNodeInfo("start")
	require.NoError(t, err)
	info.DeclaredTargets[0] = "wrong"
	g.GetTopology().EntryPoints[0] = "wrong"
	msg, err := graph.Last(g.Run(t.Context(), nil))
	require.NoError(t, err)
	require.Equal(t, "ok", msg.String())
}

func TestAnswerActivatesSiblingGuard(t *testing.T) {
	ctx := t.Context()
	key := graph.NewKey[bool]("review")
	var calls atomic.Int32
	work := func(context.Context, graph.Scope) (*graph.Command, error) {
		calls.Add(1)
		return graph.To(graph.END)
	}
	store := checkpoint.NewInMemoryCheckpointer()
	g, err := graph.New(key).Node("answer", work, graph.END).Node("send", work, graph.END).
		Start("answer", "send").InterruptBefore("answer", graph.WithInputKey(key)).
		InterruptBefore("send", graph.WithApprovalGuard(func(_ context.Context, s graph.ReadOnlyScope) (bool, string, error) {
			return graph.Get(s, key), "send requested", nil
		})).WithWorkflow("test", 1).WithCheckpointer(store, "job").Build()
	require.NoError(t, err)
	var pause *graph.InterruptError
	_, err = graph.Collect(g.Run(ctx, nil))
	require.ErrorAs(t, err, &pause)
	require.Equal(t, []string{"answer"}, pause.Pending)
	first := pause.PauseID
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithResumeValue("old", "answer", key.Name(), true)))
	require.ErrorIs(t, err, graph.ErrStaleApproval)
	cp, err := store.Load(ctx, "job")
	require.NoError(t, err)
	require.NotContains(t, cp.State, key.Name())
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithResumeValue(first, "answer", key.Name(), true)))
	require.ErrorAs(t, err, &pause)
	require.NotEqual(t, first, pause.PauseID)
	require.Equal(t, []string{"send"}, pause.Pending)
	require.Zero(t, calls.Load())
	yes := &graph.ApprovalResponse{Decision: graph.ApprovalApproved}
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithApproval(pause.PauseID, "send", yes)))
	require.NoError(t, err)
	require.Equal(t, int32(2), calls.Load())
}

func TestCancelledResumeSkipsRehydration(t *testing.T) {
	g, err := graph.New().Node("entry", func(_ context.Context, _ graph.Scope) (*graph.Command, error) { return graph.To(graph.END) }, graph.END).Start("entry").Build()
	if err != nil {
		t.Fatal(err)
	}
	cp := &checkpoint.Checkpoint{RunID: "job", Committed: true, NextNodes: []string{"entry"}, ManagedValues: []checkpoint.ManagedValueDescriptor{{Name: "client", Required: true}}}
	n := 0
	m := graph.NewManagedValue("client", 0, graph.WithManagedValueRehydrator(func(context.Context) error { n++; return nil }))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithCheckpoint(cp), graph.WithManagedValues(m)))
	if !errors.Is(err, context.Canceled) || n != 0 {
		t.Errorf("pre-cancelled restore invoked %d callbacks (err=%v)", n, err)
	}
}

func TestAfterGuardRecoversWithoutRepeatingAction(t *testing.T) {
	ctx := t.Context()
	for _, writes := range []bool{false, true} {
		t.Run(fmt.Sprintf("writes=%t", writes), func(t *testing.T) {
			store := checkpoint.NewInMemoryCheckpointer()
			calls, checks, next := 0, 0, 0
			failed := errors.New("review service unavailable")
			total := graph.NewCounterKey("total")
			g, err := graph.New(total).Node("ship", func(context.Context, graph.Scope) (*graph.Command, error) {
				calls++
				if writes {
					return graph.Set(total, 3).To("notify")
				}
				return graph.To("notify")
			}, "notify").Node("notify", func(context.Context, graph.Scope) (*graph.Command, error) {
				next++
				return graph.To(graph.END)
			}, graph.END).Start("ship").InterruptAfter("ship", graph.WithApprovalGuard(func(_ context.Context, s graph.ReadOnlyScope) (bool, string, error) {
				checks++
				if checks == 1 {
					return false, "", failed
				}
				if writes && graph.Get(s, total) != 3 {
					return false, "", errors.New("wrong recovered total")
				}
				return true, "verify receipt", nil
			})).WithWorkflow("test", 1).WithCheckpointer(store, "job").Build()
			require.NoError(t, err)
			_, err = graph.Collect(g.Run(ctx, nil, graph.WithCheckpointInterval(5)))
			require.ErrorIs(t, err, failed)
			prepared, err := store.Load(ctx, "job")
			require.NoError(t, err)
			require.NotNil(t, prepared)
			require.False(t, prepared.Committed)
			require.Equal(t, []string{"ship"}, prepared.CompletedNodes)
			_, err = graph.Collect(g.Resume(ctx, "job"))
			var review *graph.InterruptError
			require.ErrorAs(t, err, &review)
			require.False(t, review.Before)
			require.Zero(t, next)
			_, err = graph.Collect(g.Resume(ctx, "job", graph.WithApproval(review.PauseID, "ship", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})))
			require.NoError(t, err)
			require.Equal(t, 1, calls)
			require.Equal(t, 2, checks)
			require.Equal(t, 1, next)
		})
	}
}
