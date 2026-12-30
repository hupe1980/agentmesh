package vecgo

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/hupe1980/agentmesh/vectorstore/internal/storetest"
	"github.com/hupe1980/agentmesh/vectorstore/memory"
	native "github.com/hupe1980/vecgo"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/semaphore"
)

func TestContract(t *testing.T) {
	t.Run("memory", func(t *testing.T) { storetest.Run(t, memory.New(), nil) })
	t.Run("vecgo", func(t *testing.T) {
		dir := t.TempDir()
		open := func() vectorstore.VectorStore {
			t.Helper()
			store, err := Open(t.Context(), dir, 2)
			require.NoError(t, err)
			return store
		}
		storetest.Run(t, open(), open)
	})
}

func testStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(t.Context(), dir, 2)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Close()) })
	return s
}

func doc(id, content string) vectorstore.Document {
	return vectorstore.Document{ID: id, Content: content, Embedding: []float32{1, 0}}
}

func TestValidationBeforeMutation(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	_, err := Open(ctx, dir, 0)
	require.ErrorIs(t, err, ErrInvalidInput)
	s := testStore(t, dir)
	original := doc("a", "original")
	require.NoError(t, s.Add(ctx, []vectorstore.Document{original}))
	for _, bad := range []vectorstore.Document{
		{Embedding: []float32{1}}, {Embedding: []float32{0, 0}},
		{Embedding: []float32{1, float32(math.NaN())}}, {Embedding: []float32{1, float32(math.Inf(-1))}},
		{Embedding: original.Embedding, ID: "\xff"}, {Embedding: original.Embedding, Timestamp: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)},
		{Embedding: original.Embedding, Metadata: vectorstore.Metadata{"invalid": 1}},
		{Embedding: original.Embedding, Metadata: vectorstore.Metadata{"invalid": math.Inf(1)}},
		{Embedding: original.Embedding, Metadata: vectorstore.Metadata{"\xff": "broken"}},
	} {
		err = s.Add(ctx, []vectorstore.Document{doc("a", "replacement"), bad})
		require.ErrorIs(t, err, ErrInvalidInput)
	}
	hits, err := s.Search(ctx, original.Embedding, vectorstore.SearchOptions{})
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.Equal(t, original.Content, hits[0].Content)
	require.NoError(t, s.Close())
	_, err = Open(ctx, dir, 3)
	require.Error(t, err)
}

type waitingIndex struct {
	index
	release chan struct{}
}

func (db waitingIndex) BatchDelete(context.Context, []native.ID) (int, error) { return 1, nil }
func (db waitingIndex) Commit(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-db.release:
		return nil
	}
}
func (db waitingIndex) Close() error { return nil }

func TestCancelWhileWriting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := waitingIndex{release: make(chan struct{})}
		s := &Store{db: db, gate: semaphore.NewWeighted(exclusive), dimension: 2, rows: map[key]version{{"", "a"}: {1, 1}}}
		writer, stop := context.WithCancel(t.Context())
		defer stop()
		wrote := make(chan error, 1)
		go func() { wrote <- s.Delete(writer, []string{"a"}, "") }()
		synctest.Wait() // The writer holds the gate in Commit.
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		query := make(chan error, 1)
		go func() { _, err := s.Search(ctx, []float32{1, 0}, vectorstore.SearchOptions{}); query <- err }()
		synctest.Wait()
		closed := make(chan error, 1)
		go func() { closed <- s.Close() }()
		synctest.Wait()
		cancel()
		require.ErrorIs(t, <-query, context.Canceled)
		select {
		case <-closed:
			t.Fatal("Close returned before publication settled")
		default:
		}
		stop()
		err := <-wrote
		require.ErrorIs(t, err, context.Canceled)
		require.ErrorIs(t, err, ErrRecoveryRequired)
		require.NoError(t, <-closed)
	})
}

func TestDirectoryAndClose(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	s := testStore(t, dir)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(dir)
		require.NoError(t, err)
		require.Zero(t, info.Mode().Perm()&0o077)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, s.Add(ctx, nil), context.Canceled)
	require.ErrorIs(t, s.Delete(ctx, nil, ""), context.Canceled)
	require.NoError(t, s.Close())
	require.NoError(t, s.Close())
	require.ErrorIs(t, s.Add(t.Context(), nil), ErrClosed)
	require.ErrorIs(t, s.Delete(t.Context(), nil, ""), ErrClosed)
	_, err := s.Search(t.Context(), []float32{1, 0}, vectorstore.SearchOptions{})
	require.ErrorIs(t, err, ErrClosed)
}

func TestScopedTypedFilters(t *testing.T) {
	dir, ctx := t.TempDir(), t.Context()
	s := testStore(t, dir)
	hidden := doc("same", "hidden")
	hidden.Metadata = vectorstore.Metadata{"n": int64(1)}
	require.NoError(t, s.Add(ctx, []vectorstore.Document{hidden}))
	mine := doc("same", "mine")
	mine.Embedding = []float32{3, 4}
	mine.Metadata = vectorstore.Metadata{"_ns": "", "_id": "forged", "_format": "different", "n": int64(1), "active": true, "": "empty", "i:n": 1.0}
	other := doc("another", "float")
	other.Metadata = vectorstore.Metadata{"n": 1.0}
	const ns = "β:⚙"
	require.NoError(t, s.Add(ctx, []vectorstore.Document{mine, other}, func(o *vectorstore.AddOptions) { o.Namespace = ns }))
	require.NoError(t, s.Close())
	s = testStore(t, dir)
	find := func(f vectorstore.Filter) []vectorstore.Document {
		t.Helper()
		hits, err := s.Search(ctx, hidden.Embedding, vectorstore.SearchOptions{K: 1, Namespace: ns, Filter: f, IncludeEmbeddings: true})
		require.NoError(t, err)
		return hits
	}
	hits := find(vectorstore.And(vectorstore.In("n", int64(0), int64(1)), vectorstore.Eq("active", true), vectorstore.Eq("_ns", "")))
	require.Len(t, hits, 1)
	require.Equal(t, mine.Content, hits[0].Content)
	require.Equal(t, mine.ID, hits[0].ID)
	require.Equal(t, mine.Metadata, hits[0].Metadata)
	require.InDeltaSlice(t, []float32{.6, .8}, hits[0].Embedding, 1e-5)
	hits[0].Embedding[0] = 0
	require.Equal(t, float32(.6), find(vectorstore.Eq("i:n", 1.0))[0].Embedding[0])
	require.Equal(t, "mine", find(vectorstore.Eq("n", int64(1)))[0].Content)
	require.Equal(t, "float", find(vectorstore.In("n", 1.0))[0].Content)
	require.Empty(t, find(vectorstore.Eq("_ns", ns)))
	require.Empty(t, find(vectorstore.Eq("missing", false)))
	require.Empty(t, find(vectorstore.Eq("n", int64(2))))
}

func TestRejectInvalidSearchOnEmptyStore(t *testing.T) {
	s := testStore(t, t.TempDir())
	for _, f := range []vectorstore.Filter{
		vectorstore.Eq("", "x"), vectorstore.In("n"), vectorstore.In("n", int64(1), float64(2)), vectorstore.Eq("bad", nil), vectorstore.Eq("bad", math.NaN()), vectorstore.Eq("bad", []string{"x"}), vectorstore.Eq("bad", 1),
	} {
		_, err := s.Search(t.Context(), []float32{1, 0}, vectorstore.SearchOptions{Filter: f})
		require.ErrorIs(t, err, ErrInvalidInput)
	}
	for _, q := range [][]float32{{0, 0}, {1}, {1, float32(math.NaN())}} {
		_, err := s.Search(t.Context(), q, vectorstore.SearchOptions{})
		require.ErrorIs(t, err, ErrInvalidInput)
	}
	for _, score := range []float64{math.NaN(), math.Inf(-1), math.Inf(1)} {
		_, err := s.Search(t.Context(), []float32{1, 0}, vectorstore.SearchOptions{MinScore: score})
		require.ErrorIs(t, err, ErrInvalidInput)
	}
}

func TestRankAndThreshold(t *testing.T) {
	s := testStore(t, t.TempDir())
	docs := []vectorstore.Document{doc("z", "first"), doc("a", "second"), {ID: "zero", Embedding: []float32{0, 1}}, {ID: "negative", Embedding: []float32{-1, 0}}}
	require.NoError(t, s.Add(t.Context(), docs))
	for _, tc := range []struct {
		k         int
		threshold float64
		want      []string
	}{
		{1, 0, []string{"z"}}, {math.MaxInt, 2, []string{"z", "a"}}, {0, -1, []string{"z", "a", "zero"}},
	} {
		hits, err := s.Search(t.Context(), []float32{1, 0}, vectorstore.SearchOptions{K: tc.k, MinScore: tc.threshold})
		require.NoError(t, err)
		var got []string
		for _, h := range hits {
			got = append(got, h.ID)
		}
		require.Equal(t, tc.want, got)
	}
}
