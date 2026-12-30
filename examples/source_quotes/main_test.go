package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestQuoteExample(t *testing.T) {
	text, err := answer(t.Context(), t.TempDir())
	require.NoError(t, err)
	require.Equal(t, "Refund policy · Allow <mark>five business days</mark> for refunds &amp; credits.", text)
}
