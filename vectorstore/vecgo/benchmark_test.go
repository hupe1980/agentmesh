package vecgo

import (
	"context"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/stretchr/testify/require"
)

const dimensions = 32

// Bucket labels are independent of direction. Positive coordinates ensure
// that even 1% of the small corpus contains ten eligible nonnegative scores.
func randomVector(r *rand.Rand) []float32 {
	v := make([]float32, dimensions)
	for i := range v {
		v[i] = r.Float32()
	}
	return v
}

func corpus(n int) []vectorstore.Document {
	r := rand.New(rand.NewPCG(1234, 5678))
	docs := make([]vectorstore.Document, n)
	for i := range docs {
		docs[i] = vectorstore.Document{ID: strconv.Itoa(i), Embedding: randomVector(r), Content: "short passage", Metadata: vectorstore.Metadata{
			"rare": i%100 == 0, "some": i%10 == 0,
		}}
	}
	return docs
}

func searchOptions(pct int) vectorstore.SearchOptions {
	opts := vectorstore.SearchOptions{K: 10}
	switch pct {
	case 1:
		opts.Filter = vectorstore.Eq("rare", true)
	case 10:
		opts.Filter = vectorstore.Eq("some", true)
	}
	return opts
}

type match struct {
	id    string
	score float64
}

// scalarTop10 reads only the original caller-owned vectors.
func scalarTop10(docs []vectorstore.Document, query []float32, pct int) [10]match {
	var best [10]match
	for i := 0; i < len(docs); i += 100 / pct {
		var dot, a, b float64
		for j, x := range docs[i].Embedding {
			y := float64(query[j])
			dot += float64(x) * y
			a += float64(x) * float64(x)
			b += y * y
		}
		score := dot / math.Sqrt(a*b)
		if score <= best[9].score {
			continue
		}
		pos := 9
		for pos > 0 && score > best[pos-1].score {
			best[pos] = best[pos-1]
			pos--
		}
		best[pos] = match{docs[i].ID, score}
	}
	return best
}

func verifyRecall(t testing.TB, docs []vectorstore.Document, store *Store, pct, trials int) {
	t.Helper()
	r := rand.New(rand.NewPCG(11, 22))
	opts := searchOptions(pct)
	for range trials {
		query := randomVector(r)
		want := scalarTop10(docs, query, pct)
		hits, err := store.Search(t.Context(), query, opts)
		require.NoError(t, err)
		require.Len(t, hits, len(want))
		seen := make(map[string]bool, len(hits))
		for i, hit := range hits {
			require.InDelta(t, want[i].score, hit.Score, 1e-5)
			require.False(t, seen[hit.ID])
			seen[hit.ID] = true
			require.True(t, slices.ContainsFunc(want[:], func(m match) bool { return m.id == hit.ID }), "unexpected ID %q", hit.ID)
		}
	}
}

func TestExactRecall(t *testing.T) {
	s, err := Open(t.Context(), t.TempDir(), dimensions)
	require.NoError(t, err)
	defer s.Close()
	docs := corpus(1000)
	require.NoError(t, s.Add(t.Context(), docs))
	for _, pct := range []int{1, 10, 100} {
		verifyRecall(t, docs, s, pct, 10)
	}
}

type timedIndex struct {
	index
	commit time.Duration
}

func (db *timedIndex) Commit(ctx context.Context) error {
	start := time.Now()
	err := db.index.Commit(ctx)
	db.commit = time.Since(start)
	return err
}

func BenchmarkExact(b *testing.B) {
	for _, n := range []int{1000, 100000} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			ctx, dir := b.Context(), b.TempDir()
			docs := corpus(n)
			s, err := Open(ctx, dir, dimensions)
			require.NoError(b, err)
			db := &timedIndex{index: s.db}
			s.db = db
			start := time.Now()
			require.NoError(b, s.Add(ctx, docs))
			add := time.Since(start)
			require.NoError(b, s.Close())
			start = time.Now()
			s, err = Open(ctx, dir, dimensions)
			open := time.Since(start)
			require.NoError(b, err)
			defer s.Close()
			// Approximate the standalone key map, excluding backing string data.
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			keys := maps.Clone(s.rows)
			runtime.ReadMemStats(&after)
			runtime.KeepAlive(keys)
			b.Logf("add=%s commit=%s reopen=%s clone-bytes=%d", add, db.commit, open, after.TotalAlloc-before.TotalAlloc)
			for _, pct := range []int{1, 10, 100} {
				verifyRecall(b, docs, s, pct, 40)
				b.Run(fmt.Sprintf("%dpct", pct), func(b *testing.B) {
					opts := searchOptions(pct)
					r := rand.New(rand.NewPCG(11, 22))
					var queries [40][]float32
					for i := range queries {
						queries[i] = randomVector(r)
					}
					times := make([]time.Duration, b.N)
					b.ReportAllocs()
					b.ResetTimer()
					for i := range b.N {
						start := time.Now()
						_, err := s.Search(ctx, queries[i%len(queries)], opts)
						times[i] = time.Since(start)
						if err != nil {
							b.Fatal(err)
						}
					}
					b.StopTimer()
					slices.Sort(times)
					b.ReportMetric(float64(times[(b.N-1)/2].Nanoseconds()), "p50-ns")
					b.ReportMetric(float64(times[(95*b.N-1)/100].Nanoseconds()), "p95-ns")
				})
			}
		})
	}
}
