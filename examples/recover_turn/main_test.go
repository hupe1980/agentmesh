package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRecoverTurn(t *testing.T) {
	for _, mode := range []string{"missing", "matching", "partial", "conflict", "foreign", "unknown", "repair-failed"} {
		t.Run(mode, func(t *testing.T) {
			calls, writes, err := exercise(t.Context(), mode)
			require.Equal(t, 1, calls)
			if mode == "missing" || mode == "matching" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			if mode == "missing" || mode == "repair-failed" {
				require.Equal(t, 2, writes)
			} else {
				require.Equal(t, 1, writes)
			}
		})
	}
}
