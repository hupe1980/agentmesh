package graph

import (
	"context"
	"errors"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/stretchr/testify/require"
)

type unreadableStore struct {
	checkpoint.Checkpointer
	err error
}

func (s unreadableStore) Load(context.Context, string) (*checkpoint.Checkpoint, error) {
	return nil, s.err
}

func TestRestoreUsesAuthoritativeStore(t *testing.T) {
	ctx := t.Context()
	store := checkpoint.NewInMemoryCheckpointer()
	require.NoError(t, store.Save(ctx, &checkpoint.Checkpoint{RunID: "job", State: map[string]any{"value": 42}, Committed: true}))
	cfg := CheckpointConfig{Checkpointer: store}
	run := &runConfig{resuming: true, runID: "job"}
	result, err := restoreCheckpoint(ctx, cfg, run)
	require.NoError(t, err)
	require.Equal(t, 42, result.State["value"])
	failure := errors.New("store unavailable")
	cfg.Checkpointer = unreadableStore{store, failure}
	_, err = restoreCheckpoint(ctx, cfg, run)
	require.ErrorIs(t, err, failure)
}
