package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/checkpoint"
	store "github.com/hupe1980/agentmesh/checkpoint/sql"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/stretchr/testify/require"
)

type openStore func() checkpoint.Checkpointer

func sqlStore(t *testing.T, driver, dsn string) openStore {
	var db *sql.DB
	t.Cleanup(func() {
		if db != nil {
			require.NoError(t, db.Close())
		}
	})
	return func() checkpoint.Checkpointer {
		if db != nil {
			require.NoError(t, db.Close())
		}
		var err error
		db, err = sql.Open(driver, dsn)
		require.NoError(t, err)
		s, err := store.NewCheckpointer(t.Context(), db)
		require.NoError(t, err)
		return s
	}
}

func TestStorageContract(t *testing.T) {
	t.Run("memory", func(t *testing.T) {
		m := checkpoint.NewInMemoryCheckpointer()
		storageContract(t, func() checkpoint.Checkpointer { return m })
	})
	t.Run("sqlite", func(t *testing.T) {
		storageContract(t, sqlStore(t, "sqlite3", filepath.Join(t.TempDir(), "store.db")))
	})
}

func TestDeniedStore(t *testing.T) {
	t.Run("memory", func(t *testing.T) {
		m := checkpoint.NewInMemoryCheckpointer()
		checkDeniedStores(t, func() checkpoint.Checkpointer { return m })
	})
	t.Run("signed", func(t *testing.T) {
		m := checkpoint.NewInMemoryCheckpointer(checkpoint.WithSigning(make([]byte, 32)))
		checkDeniedStores(t, func() checkpoint.Checkpointer { return m })
	})
	t.Run("sqlite", func(t *testing.T) {
		checkDeniedStores(t, sqlStore(t, "sqlite3", filepath.Join(t.TempDir(), "denials.db")))
	})
}

// Both outcomes have the same caller-visible error. Only a fresh read can
// establish whether another decision is still possible.
type interruptedDenial struct {
	checkpoint.Checkpointer
	accepted bool
}

func (s interruptedDenial) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if s.accepted {
		if err := s.Checkpointer.Save(ctx, cp); err != nil {
			return err
		}
	}
	return context.DeadlineExceeded
}

func TestDeniedStoreWriteRecovery(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprintf("accepted=%t", accepted), func(t *testing.T) {
			ctx := t.Context()
			open := sqlStore(t, "sqlite3", filepath.Join(t.TempDir(), "interrupted.db"))
			build := func(s checkpoint.Checkpointer) *graph.Graph {
				g, err := graph.New().Node("ship", func(context.Context, graph.Scope) (*graph.Command, error) {
					panic("unexpected dispatch")
				}, graph.END).Start("ship").InterruptBefore("ship").WithWorkflow("denial", 1).WithCheckpointer(s, "job").Build()
				require.NoError(t, err)
				return g
			}
			_, err := graph.Collect(build(open()).Run(ctx, nil))
			var pause *graph.InterruptError
			require.ErrorAs(t, err, &pause)
			g := build(interruptedDenial{open(), accepted})
			err = g.Reject(ctx, "job", pause.PauseID, "operator")
			require.ErrorIs(t, err, graph.ErrReviewSave)
			require.ErrorIs(t, err, context.DeadlineExceeded)
			reopened := open()
			cp, err := reopened.Load(ctx, "job")
			require.NoError(t, err)
			require.NotNil(t, cp)
			require.Equal(t, !accepted, cp.HasPendingApprovals())
			require.Equal(t, accepted, cp.Stop != nil)
			err = build(reopened).Reject(ctx, "job", pause.PauseID, "operator")
			if accepted {
				require.ErrorIs(t, err, graph.ErrStaleApproval)
			} else {
				require.NoError(t, err)
			}
			history, err := open().GetApprovalHistory(ctx, "job")
			require.NoError(t, err)
			require.Len(t, history, 1)
			require.Equal(t, "denied", history[0].Decision)
		})
	}
}

func checkDeniedStores(t *testing.T, open openStore) {
	t.Helper()
	t.Run("plain", func(t *testing.T) { checkDeniedStore(t, open) })
	t.Run("encrypted", func(t *testing.T) {
		checkDeniedStore(t, func() checkpoint.Checkpointer {
			s, err := checkpoint.NewMultiKeyCheckpointer(open(), make([]byte, 32))
			require.NoError(t, err)
			return s
		})
	})
}

func checkDeniedStore(t *testing.T, open openStore) {
	t.Helper()
	for _, phase := range []string{"before", "after"} {
		t.Run(phase, func(t *testing.T) {
			const id, reviewer = "denial", "operator-42"
			ctx := t.Context()
			calls := 0
			build := func(store checkpoint.Checkpointer) *graph.Graph {
				g, err := graph.New().Node("ship", func(context.Context, graph.Scope) (*graph.Command, error) {
					calls++
					return graph.Reply(message.NewAIMessageFromText("accepted")).End()
				}, graph.END).Start("ship").InterruptBefore("ship").InterruptAfter("ship").
					WithWorkflow("denial", 1).WithCheckpointer(store, id).Build()
				require.NoError(t, err)
				return g
			}
			_, err := graph.Collect(build(open()).Run(ctx, nil, graph.WithMaxIterations(1)))
			var pause *graph.InterruptError
			require.ErrorAs(t, err, &pause)
			before := pause.PauseID
			approve := func() graph.ResumeOption {
				return graph.WithApproval(pause.PauseID, "ship", &graph.ApprovalResponse{Decision: graph.ApprovalApproved, User: "first"})
			}
			effects := 0
			if phase == "after" {
				_, err = graph.Collect(build(open()).Resume(ctx, id, approve()))
				require.ErrorAs(t, err, &pause)
				require.False(t, pause.Before)
				effects = 1
			}

			queue, err := open().ListPendingApprovals(ctx)
			require.NoError(t, err)
			require.Len(t, queue, 1)
			prior := queue[0]
			require.Equal(t, pause.PauseID, prior.PauseID)
			require.NoError(t, build(open()).Reject(ctx, id, pause.PauseID, reviewer))

			s := open()
			g := build(s)
			require.ErrorIs(t, g.Reject(ctx, id, pause.PauseID, reviewer), graph.ErrStaleApproval)
			_, err = graph.Collect(g.Resume(ctx, id, approve()))
			require.ErrorIs(t, err, graph.ErrStaleApproval)
			_, err = graph.Collect(g.Resume(ctx, id))
			require.ErrorIs(t, err, graph.ErrApprovalRejected)
			_, err = graph.Collect(g.Continue(ctx, id, prior.Superstep, map[string]any{graph.MessagesKeyName: []message.Message{}}))
			require.ErrorIs(t, err, graph.ErrInvalidContinuation)
			require.Equal(t, effects, calls)

			head, err := s.Load(ctx, id)
			require.NoError(t, err)
			require.NotNil(t, head)
			require.NotNil(t, head.Stop)
			require.Equal(t, checkpoint.StopDenied, head.Stop.Kind)
			require.Equal(t, phase, head.Stop.Phase)
			require.Equal(t, pause.PauseID, head.Stop.PauseID)
			require.Equal(t, prior.PausedNodes, head.Stop.Nodes)
			require.Equal(t, prior.Superstep, head.Superstep)
			require.Equal(t, prior.Turn, head.Turn)
			require.Equal(t, prior.State, head.State)
			require.Equal(t, prior.CompletedNodes, head.CompletedNodes)
			require.True(t, head.Committed)
			require.False(t, head.Finished)
			require.False(t, head.HasPendingApprovals())
			require.Empty(t, head.NextNodes)
			queue, err = s.ListPendingApprovals(ctx)
			require.NoError(t, err)
			require.Empty(t, queue)
			history, err := s.GetApprovalHistory(ctx, id)
			require.NoError(t, err)
			require.Len(t, history, effects+1)
			if effects == 1 {
				require.Equal(t, before, history[0].PauseID)
				require.Equal(t, "approved", history[0].Decision)
			}
			deny := history[effects]
			require.Equal(t, reviewer, deny.User)
			require.Equal(t, "denied", deny.Decision)
			require.Equal(t, pause.PauseID, deny.PauseID)
			require.Equal(t, phase, deny.Phase)
			require.Equal(t, prior.PausedNodes, deny.Nodes)
			require.Empty(t, deny.NodeName)
			require.False(t, deny.Timestamp.IsZero())
			require.NoError(t, s.Delete(ctx, id))
		})
	}
}

func storageContract(t *testing.T, open openStore) {
	ctx := t.Context()
	s := open()
	for _, tc := range []struct {
		id   string
		step int64
		want error
	}{
		{"", 0, checkpoint.ErrEmptyRunID}, {"x", -1, checkpoint.ErrInvalidSuperstep},
		{"x\x00", 0, checkpoint.ErrInvalidRunID}, {"\xff", 0, checkpoint.ErrInvalidRunID},
		{strings.Repeat("é", 511), 0, checkpoint.ErrInvalidRunID},
	} {
		require.ErrorIs(t, s.Save(ctx, &checkpoint.Checkpoint{RunID: tc.id, Superstep: tc.step}), tc.want)
		_, err := s.LoadAtSuperstep(ctx, tc.id, tc.step)
		require.ErrorIs(t, err, tc.want)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, s.Save(cancelled, &checkpoint.Checkpoint{RunID: "stop"}), context.Canceled)
	for _, id := range []string{"a", "A", "A ", strings.Repeat("é", 510)} {
		for _, step := range []int64{10, 2, 10} {
			require.NoError(t, s.Save(ctx, &checkpoint.Checkpoint{RunID: id, Superstep: step}))
		}
	}
	s = open()
	for _, id := range []string{"a", "A", "A ", strings.Repeat("é", 510)} {
		history, err := s.List(ctx, id)
		require.NoError(t, err)
		require.Len(t, history, 2)
		require.Equal(t, int64(10), history[0].Superstep)
		cp, err := s.LoadAtSuperstep(ctx, id, 2)
		require.NoError(t, err)
		require.Equal(t, history[1], cp)
		require.Equal(t, id, cp.RunID)
		require.NoError(t, s.Delete(ctx, id))
		var missing *checkpoint.RunNotFoundError
		require.ErrorAs(t, s.Delete(ctx, id), &missing)
		cp, err = s.Load(ctx, id)
		require.NoError(t, err)
		require.Nil(t, cp)
	}
	checkReviews(t, open)
	encrypted := func() checkpoint.Checkpointer {
		e, err := checkpoint.NewMultiKeyCheckpointer(open(), make([]byte, 32))
		require.NoError(t, err)
		return e
	}
	checkReviews(t, encrypted)
	checkRestoredMessage(t, open)
	checkRecoveryPositions(t, open)
	checkRecoveryPositions(t, encrypted)
}

func checkReviews(t *testing.T, open openStore) {
	s, ctx := open(), t.Context()
	stamp := func(sec int64) time.Time { return time.Unix(sec, 0).UTC() }
	ids := []string{"z", "b", "a", "old", "replaced", "fallback", "undated"}
	for i, id := range ids {
		cp := &checkpoint.Checkpoint{RunID: id, Superstep: 1, PausedNodes: []string{"use"}}
		if id != "undated" {
			cp.Timestamp = stamp(int64(100 - i))
		}
		if id != "fallback" && id != "undated" {
			first := int64(30)
			if id == "z" {
				first = 10
			}
			cp.ApprovalMetadata = &checkpoint.ApprovalMetadata{PendingApprovals: map[string]*checkpoint.PendingApproval{
				"use": {RequestedAt: stamp(50)}, "other": {RequestedAt: stamp(first)},
			}}
		}
		require.NoError(t, s.Save(ctx, cp))
	}
	require.NoError(t, s.Save(ctx, &checkpoint.Checkpoint{RunID: "old", Superstep: 2}))
	require.NoError(t, s.Save(ctx, &checkpoint.Checkpoint{RunID: "replaced", Superstep: 1}))
	s = open()
	queue, err := s.ListPendingApprovals(ctx)
	require.NoError(t, err)
	var got []string
	for _, cp := range queue {
		got = append(got, cp.RunID)
	}
	require.Equal(t, []string{"z", "a", "b", "fallback", "undated"}, got)
	for _, id := range ids {
		require.NoError(t, s.Delete(ctx, id))
	}
}

func checkRestoredMessage(t *testing.T, open openStore) {
	ctx := t.Context()
	build := func(revision uint64) *graph.Graph {
		g, err := graph.New().Node("use", func(_ context.Context, s graph.Scope) (*graph.Command, error) {
			parts := s.LastMessage().Parts()
			if len(parts) != 2 {
				return graph.Fail(fmt.Errorf("restored %d message parts", len(parts)))
			}
			data := parts[0].(message.DataPart).Data
			uri, ok := parts[1].(message.FilePart).File.(message.FileURI)
			if fmt.Sprint(data["shipment"]) != "9007199254740993" || fmt.Sprint(data["order"]) != "map[qty:7]" || !ok || uri.URI != "file:///abc" {
				return graph.Fail(fmt.Errorf("restored data %v and attachment %v", data, parts[1]))
			}
			return graph.To(graph.END)
		}, graph.END).Start("use").InterruptBefore("use").WithWorkflow("storage-contract", revision).WithCheckpointer(open(), "job").Build()
		require.NoError(t, err)
		return g
	}
	nested := map[string]any{"qty": 7}
	msg := message.NewHumanMessage(message.Parts{message.DataPart{Data: map[string]any{"shipment": int64(9007199254740993), "order": nested}}, message.FilePart{File: &message.FileURI{URI: "file:///abc"}}})
	_, err := graph.Collect(build(1).Run(ctx, []message.Message{msg}))
	var pause *graph.InterruptError
	require.ErrorAs(t, err, &pause)
	nested["qty"] = 9
	_, err = graph.Collect(build(2).Resume(ctx, "job", graph.WithApproval(pause.PauseID, "use", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})))
	require.ErrorIs(t, err, graph.ErrIncompatibleCheckpoint)
	_, err = graph.Collect(build(1).Resume(ctx, "job", graph.WithApproval(pause.PauseID, "use", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})))
	require.NoError(t, err)
}

// Exercise resume, including the zero-write prepared step and a terminal
// after-review, through the actual wire representation of every store.
func checkRecoveryPositions(t *testing.T, open openStore) {
	t.Helper()
	ctx := t.Context()
	const id = "recovery-positions"
	calls := 0
	build := func(store checkpoint.Checkpointer) *graph.Graph {
		node := func(context.Context, graph.Scope) (*graph.Command, error) {
			calls++
			return graph.To(graph.END)
		}
		g, err := graph.New().Node("ship", node, graph.END).Start("ship").
			InterruptBefore("ship").InterruptAfter("ship").
			WithWorkflow("positions", 1).WithCheckpointer(store, id).Build()
		require.NoError(t, err)
		return g
	}
	decision := func(p *graph.InterruptError) graph.ResumeOption {
		return graph.WithApproval(p.PauseID, "ship", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})
	}
	_, err := graph.Collect(build(open()).Run(ctx, nil))
	var before, after *graph.InterruptError
	require.ErrorAs(t, err, &before)
	require.True(t, before.Before)
	_, err = graph.Collect(build(stopAtPrepare{open()}).Resume(ctx, id, decision(before)))
	require.ErrorIs(t, err, errAfterPrepare)
	require.Equal(t, 1, calls)
	_, err = graph.Collect(build(open()).Resume(ctx, id))
	require.ErrorAs(t, err, &after)
	require.False(t, after.Before)
	_, err = graph.Collect(build(open()).Resume(ctx, id, decision(after)))
	require.NoError(t, err)
	_, err = graph.Collect(build(open()).Resume(ctx, id))
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	require.NoError(t, open().Delete(ctx, id))
}

var errAfterPrepare = errors.New("stop after prepare")

type stopAtPrepare struct{ checkpoint.Checkpointer }

func (s stopAtPrepare) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if err := s.Checkpointer.Save(ctx, cp); err != nil {
		return err
	}
	if !cp.Committed {
		return errAfterPrepare
	}
	return nil
}
