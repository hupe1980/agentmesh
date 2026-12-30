package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHybridMetrics(t *testing.T) {
	a := result{Fingerprint: "one", Rows: 10000, Scope: 1, Readers: 1, Cases: []outcome{{Gold: 1, Ranks: []int{2, 1}}, {Gold: 2, Ranks: []int{2}}, {Gold: -1, Ranks: []int{2}}}}
	b := a
	b.Cases = []outcome{{Gold: 1, Ranks: []int{1}}, {Gold: 2, Ranks: []int{1, 2}}, {Gold: -1, Ranks: []int{2}}}
	x, err := paired(a, b)
	require.NoError(t, err)
	require.Equal(t, 1, x[0].Wins)
	require.Equal(t, 1, x[0].Losses)
	require.Equal(t, 1, x[0].Exposed)
	b.Cases[0].Gold = 2
	_, err = paired(a, b)
	require.Error(t, err)
	b.Cases[0].Gold = 1
	b.Fingerprint = "two"
	_, err = paired(a, b)
	require.Error(t, err)
}
