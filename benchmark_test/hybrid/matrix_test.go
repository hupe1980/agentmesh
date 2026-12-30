package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHybridMatrix(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.Error(t, run(ctx, t.TempDir()))
	require.Error(t, checkDisk(4<<30))
	require.NoError(t, checkDisk(1))
	require.False(t, qualifies(nil))
	require.False(t, qualifies([]result{{Status: "reopen failed"}}))
}
