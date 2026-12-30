package graph_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/stretchr/testify/require"
)

var itemsKey = graph.NewKey[[]int]("items")
var mappedKey = graph.NewKey[[]int]("mapped")

func TestMapLimits(t *testing.T) {
	work := func(_ context.Context, i int) (int, error) { panic("must not start") }
	for _, limits := range []graph.MapLimits{{}, {MaxItems: 1}, {Concurrency: 1}, {MaxItems: -1, Concurrency: 1}} {
		_, err := graph.NewMapNode(itemsKey, mappedKey, "join", limits, work)
		require.Error(t, err)
	}
	fn, err := graph.NewMapNode(itemsKey, mappedKey, "join", graph.MapLimits{MaxItems: 64, Concurrency: 2}, work)
	require.NoError(t, err)
	for _, m := range []map[string]any{{}, {"items": "bad"}, {"items": make([]int, 65)}} {
		cmd, err := fn(t.Context(), testutil.NewTestScopeFromMap(m))
		require.Error(t, err)
		require.Nil(t, cmd)
		var failure *graph.MapError
		require.False(t, errors.As(err, &failure))
	}
}

func TestMapShutdown(t *testing.T) {
	for _, mode := range []string{"error", "panic", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			cause := errors.New("private payload")
			var live, starts atomic.Int32
			ready := make(chan struct{})
			fn, err := graph.NewMapNode(itemsKey, mappedKey, "join", graph.MapLimits{MaxItems: 3, Concurrency: 2}, func(ctx context.Context, i int) (int, error) {
				live.Add(1)
				defer live.Add(-1)
				starts.Add(1)
				if i == 0 {
					close(ready)
					<-ctx.Done()
					return 0, ctx.Err()
				}
				<-ready
				switch mode {
				case "cancel":
					cancel()
				case "panic":
					panic("private payload")
				}
				return 0, cause
			})
			require.NoError(t, err)
			cmd, err := fn(ctx, testutil.NewTestScopeFromMap(map[string]any{"items": []int{0, 1, 2}}))
			require.Nil(t, cmd)
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private")
			require.Zero(t, live.Load())
			require.EqualValues(t, 2, starts.Load())
			if mode == "cancel" {
				require.ErrorIs(t, err, context.Canceled)
				return
			}
			var failure *graph.MapError
			require.ErrorAs(t, err, &failure)
			require.Equal(t, 1, failure.Index)
			if mode == "error" {
				require.ErrorIs(t, err, cause)
			}
		})
	}
}

func BenchmarkMapItems(b *testing.B) {
	for _, n := range []int{1, 64, 1024} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			fn, err := graph.NewMapNode(itemsKey, mappedKey, "join", graph.MapLimits{MaxItems: n, Concurrency: 4}, func(_ context.Context, i int) (int, error) { return i * 2, nil })
			require.NoError(b, err)
			scope := testutil.NewTestScopeFromMap(map[string]any{"items": make([]int, n)})
			b.ReportAllocs()
			for b.Loop() {
				if _, err := fn(b.Context(), scope); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
