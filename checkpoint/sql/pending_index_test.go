package sql_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	store "github.com/hupe1980/agentmesh/checkpoint/sql"
	"github.com/stretchr/testify/require"
)

type customDialect struct{ *store.SQLiteDialect }

func TestPendingIndex(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "queue.db")
	db, err := sql.Open("sqlite3", path)
	require.NoError(t, err)
	defer db.Close()
	c, err := store.NewSQLiteCheckpointer(ctx, db)
	require.NoError(t, err)
	canceled, stop := context.WithCancel(ctx)
	stop()
	require.ErrorIs(t, c.EnsurePendingIndex(canceled), context.Canceled)
	require.NoError(t, c.EnsurePendingIndex(ctx))
	require.NoError(t, c.EnsurePendingIndex(ctx))
	var name string
	require.NoError(t, db.QueryRow("SELECT name FROM sqlite_schema WHERE type='index' AND sql IS NOT NULL AND sql LIKE '%WHERE pending'").Scan(&name))
	_, err = db.Exec("DROP INDEX " + name + "; CREATE INDEX " + name + " ON checkpoints(run_id,superstep) WHERE NOT pending")
	require.NoError(t, err)
	require.ErrorIs(t, c.EnsurePendingIndex(ctx), store.ErrPendingIndexConflict)
	custom, err := store.NewCheckpointer(ctx, db, store.WithDialect(customDialect{&store.SQLiteDialect{}}))
	require.NoError(t, err)
	require.ErrorIs(t, custom.EnsurePendingIndex(ctx), store.ErrPendingIndexUnsupported)
	ro, err := sql.Open("sqlite3", "file:"+path+"?mode=ro")
	require.NoError(t, err)
	defer ro.Close()
	reopened, err := store.NewSQLiteCheckpointer(ctx, ro)
	require.NoError(t, err)
	_, err = reopened.ListPendingApprovals(ctx)
	require.NoError(t, err)
}

func TestPendingIndexScope(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("sqlite3", ":memory:")
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, suffix := range []string{"a", "b"} {
		c, err := store.NewSQLiteCheckpointer(ctx, db, store.WithTableName(strings.Repeat("X", 62)+suffix))
		require.NoError(t, err)
		require.NoError(t, c.EnsurePendingIndex(ctx))
		require.NoError(t, c.Save(ctx, &checkpoint.Checkpoint{RunID: "job", Superstep: 1, Committed: true, PausedNodes: []string{suffix}}))
		q, err := c.ListPendingApprovals(ctx)
		require.NoError(t, err)
		require.Len(t, q, 1)
		require.Equal(t, []string{suffix}, q[0].PausedNodes)
	}
}
