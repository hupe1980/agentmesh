package graph_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/stretchr/testify/require"
)

func TestMapOrder(t *testing.T) {
	for _, n := range []int{0, 1, 7, 64} {
		for _, width := range []int{1, 2, 8} {
			items, want := make([]int, n), make([]int, n)
			for i := range items {
				items[i] = i % 4
				want[i] = items[i] * 6
			}
			var calls, live, peak atomic.Int32
			ready := make(chan struct{})
			fn, err := graph.NewMapNode(itemsKey, mappedKey, "join", graph.MapLimits{MaxItems: 64, Concurrency: width}, func(ctx context.Context, i int) (int, error) {
				current := live.Add(1)
				defer live.Add(-1)
				for old := peak.Load(); current > old && !peak.CompareAndSwap(old, current); old = peak.Load() {
				}
				if int(calls.Add(1)) == min(width, n) {
					close(ready)
				}
				select {
				case <-ready:
				case <-ctx.Done():
					return 0, ctx.Err()
				}
				return i * 6, nil
			})
			require.NoError(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			cmd, err := fn(ctx, testutil.NewTestScopeFromMap(map[string]any{"items": items}))
			cancel()
			require.NoError(t, err)
			require.Len(t, cmd.Updates, 1)
			require.Equal(t, want, cmd.Updates["mapped"])
			require.EqualValues(t, n, calls.Load())
			require.EqualValues(t, min(width, n), peak.Load())
			require.Zero(t, live.Load())
		}
	}
}
