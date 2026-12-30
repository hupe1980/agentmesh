package main

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/testutil"
	"github.com/stretchr/testify/require"
)

func TestBundleChoice(t *testing.T) {
	var calls atomic.Int32
	allow := true
	create := func() *catalog { return fixture(func(string) bool { return allow }, func(string) { calls.Add(1) }) }
	c := create()
	var s session
	now := time.Now()
	ask := func() *question {
		r, err := s.start(c, "order", now)
		require.NoError(t, err)
		require.Empty(t, r.Tools)
		require.Len(t, r.Ask.Labels, 2)
		return r.Ask
	}
	old := ask()
	ask()
	_, err := s.answer(c, old, "Track an order", now)
	require.Error(t, err)
	for _, tc := range []struct {
		catalog *catalog
		label   string
		now     time.Time
	}{
		{c, "", now}, {c, "Private credit", now}, {create(), "Track an order", now}, {c, "Track an order", now.Add(time.Minute)},
	} {
		q := ask()
		r, err := s.answer(tc.catalog, q, tc.label, tc.now)
		require.Error(t, err)
		require.Empty(t, r.Tools)
	}
	q := ask()
	result, err := s.answer(c, q, "Track an order", now)
	require.NoError(t, err)
	_, err = s.answer(c, q, "Track an order", now)
	require.Error(t, err)
	rec := testutil.NewConversationRecorder()
	require.NoError(t, run(t.Context(), result, modelFor("lookup", "tracking").WithRecorder(rec).Build()))
	require.Equal(t, int32(2), calls.Load())
	for _, r := range rec.Requests() {
		require.Len(t, r.Tools, 2)
		require.Equal(t, "lookup", r.Tools[0].Name())
		require.Equal(t, "tracking", r.Tools[1].Name())
	}
	calls.Store(0)
	_ = run(t.Context(), result, modelFor("returns").Build())
	allow = false
	_ = run(t.Context(), result, modelFor("tracking").Build())
	require.Zero(t, calls.Load())
}
