package main

import (
	"slices"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/tool"
	"github.com/stretchr/testify/require"
)

func TestBundleReplay(t *testing.T) {
	c := fixture(func(string) bool { return true }, func(string) { t.Fatal("called during replay") })
	var s session
	var complete, extra, bytes, refused [3]int
	var ratios []float64
	direct, choices := 0, 0
	for i, q := range []string{
		"track", "tracking", "parcel", "shipment", "track order", "order tracking", "find parcel", "locate shipment", "parcel tracking", "where is my order", "where is shipment", "track this",
		"return", "refund", "exchange", "policy", "return order", "order refund", "how to exchange", "return policy", "can I return", "exchange it", "is a refund possible", "review policy",
		"order", "order help", "my order", "order issue", "order", "order help", "my order", "order issue",
		"hello", "email", "help", "cancel", "credit", "private", "credit check", "private credit",
	} {
		group := 0
		if (i >= 12 && i < 24) || i >= 28 {
			group = 1
		}
		var want []string
		if i < 32 {
			want = c.groups[group].Members
		}
		now := time.Now()
		r, err := s.start(c, q, now)
		if i >= 32 {
			require.ErrorIs(t, err, errRephrase)
			require.Empty(t, r.Tools)
		} else {
			require.NoError(t, err)
			if r.Ask != nil {
				choices++
				r, err = s.answer(c, r.Ask, c.groups[group].Label, now)
				require.NoError(t, err)
			} else {
				direct++
			}
		}
		for k, tools := range [][]tool.Tool{c.tools, c.tools[:5], r.Tools} {
			size, err := definitionBytes(tools)
			require.NoError(t, err)
			bytes[k] += size
			if len(tools) == 0 {
				refused[k]++
				continue
			}
			hits := 0
			for _, f := range tools {
				if slices.Contains(want, f.Name()) {
					hits++
				}
			}
			extra[k] += len(tools) - hits
			if hits > 0 && hits == len(want) {
				complete[k]++
			}
		}
		if i < 32 {
			full, _ := definitionBytes(c.tools)
			ratios = append(ratios, float64(r.Bytes)/float64(full))
		}
	}
	slices.Sort(ratios)
	require.Equal(t, 32, complete[2])
	require.Equal(t, 8, refused[2])
	require.Zero(t, extra[2])
	require.Less(t, ratios[16], .2)
	t.Logf("full/first-five/bundle complete=%v extra=%v bytes=%v refused=%v direct=%d choices=%d median fraction=%.4f", complete, extra, bytes, refused, direct, choices, ratios[16])
}
