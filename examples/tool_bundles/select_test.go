package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/tool"
	"github.com/stretchr/testify/require"
)

func TestBundleEligibility(t *testing.T) {
	c := fixture(func(string) bool { return true }, func(string) { t.Fatal("called during selection") })
	var s session
	now := time.Now()
	for _, q := range []string{"private", "credit", "unrelated"} {
		r, err := s.start(c, q, now)
		require.ErrorIs(t, err, errRephrase)
		require.Empty(t, r.Tools)
		require.Nil(t, r.Ask)
	}
	r, err := s.start(c, "track order", now)
	require.NoError(t, err)
	require.Len(t, r.Tools, 2)
	require.Equal(t, "lookup", r.Tools[0].Name())
	require.Equal(t, "tracking", r.Tools[1].Name())
	c.tools = append(c.tools, c.tools[0])
	_, err = s.start(c, "track order", now)
	require.ErrorIs(t, err, errCatalog)
}

type renamed struct{ tool.Tool }

func (renamed) Name() string { return "different" }
func TestBundleBudget(t *testing.T) {
	now := time.Now()
	c := fixture(func(string) bool { return true }, func(string) {})
	var s session
	r, err := s.start(c, "order track TRACK return", now)
	require.NoError(t, err)
	require.Equal(t, []string{"Track an order", "Check a return"}, r.Ask.Labels)
	for _, q := range []string{strings.Repeat("x", 513), "\xff"} {
		_, err = s.start(c, q, now)
		require.Error(t, err)
	}
	c.groups[0].Members = append(c.groups[0].Members, "lookup")
	_, err = s.start(c, "track", now)
	require.ErrorIs(t, err, errCatalog)
	c = fixture(func(string) bool { return true }, func(string) {})
	c.tools[0] = renamed{c.tools[0]}
	_, err = s.start(c, "track", now)
	require.ErrorIs(t, err, errCatalog)
	c = fixture(func(string) bool { return true }, func(string) {})
	big, err := tool.NewFuncTool("tracking", strings.Repeat("x", 8192), func(context.Context, request) (string, error) { return "", nil })
	require.NoError(t, err)
	c.tools[1] = big
	r, err = s.start(c, "order track", now)
	require.ErrorIs(t, err, errBudget)
	require.Empty(t, r.Tools)
	c.groups[0].Members = []string{"lookup", "tracking", "returns", "info0", "info1", "info2"}
	r, err = s.start(c, "track", now)
	require.ErrorIs(t, err, errBudget)
	require.Empty(t, r.Tools)
}
