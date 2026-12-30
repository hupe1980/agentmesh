package integration_test

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	store "github.com/hupe1980/agentmesh/checkpoint/sql"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/pregel"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
)

func TestDurableContinuation(t *testing.T) {
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "state.db")
	count := graph.NewCounterKey("count")
	calls := 0
	build := func() (*graph.Graph, *sql.DB) {
		db, err := sql.Open("sqlite3", file)
		require.NoError(t, err)
		cp, err := store.NewSQLiteCheckpointer(ctx, db)
		require.NoError(t, err)
		g, err := graph.New(count).Node("submit", func(context.Context, graph.Scope) (*graph.Command, error) {
			calls++
			return graph.Set(count, 9007199254740993).To("confirm")
		}, "confirm").Node("confirm", func(_ context.Context, s graph.Scope) (*graph.Command, error) {
			if graph.Get(s, count) != 9007199254740993 || s.LastMessage() == nil {
				return graph.Reply(message.NewAIMessageFromText("lost state")).End()
			}
			return graph.Reply(s.LastMessage()).End()
		}, graph.END).Start("submit").InterruptAfter("submit").WithWorkflow("test", 1).WithCheckpointer(cp, "run").Build()
		require.NoError(t, err)
		return g, db
	}
	g, db := build()
	_, err := graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("hello")}))
	var pause *graph.InterruptError
	require.ErrorAs(t, err, &pause)
	require.NoError(t, db.Close())
	g, db = build()
	defer db.Close()
	result, err := graph.Last(g.Resume(ctx, "run", graph.WithApproval(pause.PauseID, "submit", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})))
	require.NoError(t, err)
	require.Equal(t, "hello", result.String())
	reader, err := store.NewSQLiteCheckpointer(ctx, db)
	require.NoError(t, err)
	history, err := reader.GetApprovalHistory(ctx, "run")
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.NotEmpty(t, pause.PauseID)
	require.Equal(t, pause.PauseID, history[0].PauseID)
	require.Equal(t, 1, calls)
	out, err := graph.Collect(g.Resume(ctx, "run"))
	require.NoError(t, err)
	require.Empty(t, out)
	require.Equal(t, 1, calls)
	_, err = graph.Collect(g.Resume(ctx, "unknown"))
	require.Error(t, err)
}

func TestTurnLimitAfterRestart(t *testing.T) {
	ctx := t.Context()
	child := os.Getenv("AGENTMESH_TEST_TURN_WRITER") == "1"
	dir := "."
	if !child {
		dir = t.TempDir()
		executable, err := os.Executable()
		require.NoError(t, err)
		cmd := exec.CommandContext(ctx, executable, "-test.run=^TestTurnLimitAfterRestart$")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "AGENTMESH_TEST_TURN_WRITER=1")
		log, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", log)
	}
	file := filepath.Join(dir, "turn.db")
	var calls []string
	build := func() (*graph.Graph, *sql.DB) {
		db, err := sql.Open("sqlite3", file)
		require.NoError(t, err)
		cp, err := store.NewSQLiteCheckpointer(ctx, db)
		require.NoError(t, err)
		g, err := graph.New().
			Node("first", func(context.Context, graph.Scope) (*graph.Command, error) {
				calls = append(calls, "first")
				return graph.To("second")
			}, "second").
			Node("second", func(context.Context, graph.Scope) (*graph.Command, error) {
				calls = append(calls, "second")
				return graph.To("first")
			}, "first").
			Start("first").InterruptBefore("second").WithWorkflow("steps", 1).WithCheckpointer(cp, "run").Build()
		require.NoError(t, err)
		return g, db
	}
	g, db := build()
	if child {
		_, err := graph.Collect(g.Run(ctx, nil, graph.WithMaxIterations(2)))
		var pause *graph.InterruptError
		require.ErrorAs(t, err, &pause)
		require.Equal(t, []string{"first"}, calls)
		require.NoError(t, db.Close())
		return
	}
	reader, err := store.NewSQLiteCheckpointer(ctx, db)
	require.NoError(t, err)
	pause, err := reader.Load(ctx, "run")
	require.NoError(t, err)
	require.NotNil(t, pause)
	require.Equal(t, 1, int(pause.Superstep))
	require.Equal(t, 2, pause.Turn.Limit)
	_, err = graph.Collect(g.Resume(ctx, "run", graph.WithMaxIterations(20), graph.WithApproval(pause.PauseID, "second", &graph.ApprovalResponse{Decision: graph.ApprovalApproved})))
	require.ErrorIs(t, err, pregel.ErrMaxIterationsExceeded)
	require.NoError(t, db.Close())
	g, db = build()
	defer db.Close()
	_, err = graph.Collect(g.Resume(ctx, "run"))
	require.ErrorIs(t, err, pregel.ErrMaxIterationsExceeded)
	require.Equal(t, []string{"second"}, calls)
}
