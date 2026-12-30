package main

import (
	"context"
	"errors"
	"testing"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/stretchr/testify/require"
)

func TestPolicyViews(t *testing.T) {
	calls := 0
	selectFn := func(ctx context.Context, p policy) ([]agent.Quote, error) { calls++; return selectQuotes(ctx, p) }
	for _, bad := range [][]line{nil, make([]line, 9), {{"\n", "hat", 0}}} {
		_, err := compare(t.Context(), bad, selectFn)
		require.Error(t, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := compare(ctx, order, selectFn)
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, calls)
	items := []line{}
	for i := range 8 {
		items = append(items, line{"Hat", "hat", 8 - i})
	}
	p, err := compare(t.Context(), items, selectFn)
	require.NoError(t, err)
	require.Equal(t, 2, calls)
	require.False(t, p.Ask)
	for i, r := range p.Mail.Rows {
		require.Equal(t, 8-i, r.Days)
	}
	data, err := render(p)
	require.NoError(t, err)
	require.NotContains(t, string(data), `type="radio"`)
	p, err = compare(t.Context(), order, func(context.Context, policy) ([]agent.Quote, error) { return nil, errors.New("private") })
	require.NoError(t, err)
	require.False(t, p.Ask)
	require.Contains(t, p.Mail.Rows[1].Reason, "R1")
}
