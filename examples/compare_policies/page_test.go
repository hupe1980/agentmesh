package main

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPolicyPage(t *testing.T) {
	p, err := compare(t.Context(), order, selectQuotes)
	require.NoError(t, err)
	require.True(t, p.Ask)
	p.Mail.Rows[0].Label = "<script>test</script>"
	p.Store.Evidence[0].Mark = "<img src=x>"
	b, err := render(p)
	require.NoError(t, err)
	for _, s := range []string{"<script", "<img", "https://", "http://"} {
		require.NotContains(t, string(b), s)
	}
	for _, s := range []string{"&lt;script&gt;", "&lt;img", `type="radio"`, "focus-visible", "<mark>", "SIMULATION", "Check manually"} {
		require.Contains(t, string(b), s)
	}
}

func TestPublishedComparison(t *testing.T) {
	p, err := compare(t.Context(), order, selectQuotes)
	require.NoError(t, err)
	got, err := render(p)
	require.NoError(t, err)
	want, err := os.ReadFile("../../site/static/returns.html")
	require.NoError(t, err)
	require.Equal(t, string(want), string(got), "refresh with go run ./examples/compare_policies > site/static/returns.html")
}
