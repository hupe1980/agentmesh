package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHybridReopen(t *testing.T) {
	for _, method := range methods {
		r, err := evaluate(t.Context(), t.TempDir(), 1000, method, 1, 1)
		require.NoError(t, err)
		require.Len(t, r, 6)
		for _, x := range r {
			require.Equal(t, "complete", x.Status)
			require.Len(t, x.Cases, 200)
		}
	}
}

func TestHybridReport(t *testing.T) {
	var rows []result
	for _, n := range []int{10000, 100000} {
		for _, scope := range []int{1, 10, 100} {
			for _, readers := range []int{1, 8} {
				for _, method := range methods {
					for build := 1; build <= 2; build++ {
						r := result{Rows: n, Scope: scope, Readers: readers, Method: method, Build: build, Status: "complete", RSS: 1024, Disk: 1024, Fingerprint: "same"}
						for range 5 {
							r.Samples = append(r.Samples, sample{100, 1})
						}
						for j := range 200 {
							x := outcome{Group: j % 4, Gold: 0}
							if x.Group == 3 {
								x.Gold = -1
							} else if method == "hybrid" {
								x.Ranks = []int{0}
							}
							r.Cases = append(r.Cases, x)
						}
						rows = append(rows, r)
					}
				}
			}
		}
	}
	require.True(t, qualifies(rows))
	// A consistently mislabeled matrix would pass a pairwise comparison alone.
	for i := range rows {
		rows[i].Cases[1].Group = 0
	}
	require.False(t, qualifies(rows))
	for i := range rows {
		rows[i].Cases[1].Group = 1
		rows[i].Cases[3].Gold = 1
	}
	require.False(t, qualifies(rows))
	for i := range rows {
		rows[i].Cases[3].Gold = -1
	}
	require.False(t, qualifies(rows[1:]))
	rows[0].Status = "censored"
	require.False(t, qualifies(rows))
	rows[0].Status = "complete"
	rows[0].Cases[0].Ranks = []int{1}
	require.False(t, qualifies(rows))
	rows[0].Cases[0].Ranks = []int{100}
	require.False(t, qualifies(rows))
}
