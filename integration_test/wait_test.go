package integration_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	store "github.com/hupe1980/agentmesh/checkpoint/sql"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/stretchr/testify/require"
)

func TestWaitRestart(t *testing.T) {
	ctx := t.Context()
	due := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	now := due.Add(-time.Hour)
	path := filepath.Join(t.TempDir(), "wait.db")
	planned, fired := 0, 0
	open := func() (*sql.DB, *graph.Graph) {
		db, err := sql.Open("sqlite3", path)
		require.NoError(t, err)
		cp, err := store.NewSQLiteCheckpointer(ctx, db)
		require.NoError(t, err)
		g, err := graph.New().WithClock(func() time.Time { return now }).WithWorkflow("wait", 1).WithCheckpointer(cp, "job").Node("plan", func(context.Context, graph.Scope) (*graph.Command, error) {
			planned++
			return graph.Cmd().WaitUntil(due).To("work")
		}, "work").Node("work", func(context.Context, graph.Scope) (*graph.Command, error) { fired++; return graph.To(graph.END) }, graph.END).Start("plan").Build()
		require.NoError(t, err)
		return db, g
	}
	var wait *graph.WaitError
	db, g := open()
	_, err := graph.Collect(g.Run(ctx, nil))
	require.ErrorAs(t, err, &wait)
	require.NoError(t, db.Close())
	db, g = open()
	defer db.Close()
	_, err = graph.Collect(g.Resume(ctx, "job"))
	require.ErrorAs(t, err, &wait)
	require.Zero(t, fired)
	now = due.Add(time.Second)
	for range 2 {
		_, err = graph.Collect(g.Resume(ctx, "job"))
		require.NoError(t, err)
	}
	require.Equal(t, 1, planned)
	require.Equal(t, 1, fired)
}
