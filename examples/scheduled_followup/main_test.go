package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWakeScope(t *testing.T) {
	ctx := t.Context()
	require.ErrorContains(t, wake(ctx, nil, "other"), "outside worker scope")
	db, g, err := open(ctx, filepath.Join(t.TempDir(), "jobs.db"), time.Now)
	require.NoError(t, err)
	defer db.Close()
	require.Error(t, wake(ctx, g, job))
	require.NoError(t, run(ctx))
}
