package vecgo

import (
	"context"
	"errors"
	"iter"
	"math"
	"testing"

	"github.com/hupe1980/agentmesh/vectorstore"
	native "github.com/hupe1980/vecgo"
	"github.com/hupe1980/vecgo/metadata"
	"github.com/stretchr/testify/require"
)

func openNative(t *testing.T, dir string) *native.DB {
	t.Helper()
	db, err := native.Open(t.Context(), native.Local(dir), native.Create(2, native.MetricCosine))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func row(revision int64) metadata.Document {
	return metadata.Document{"_format": metadata.String("agentmesh/1"), "_id": metadata.String("a"), "_ns": metadata.String(""), "_rev": metadata.Int(revision), "_time": metadata.String("2026-01-02T03:04:05Z")}
}

func seed(t *testing.T, dir string, rows ...metadata.Document) {
	t.Helper()
	db := openNative(t, dir)
	for _, md := range rows {
		_, err := db.Insert(t.Context(), []float32{1, 0}, md, []byte("original"))
		require.NoError(t, err)
	}
	require.NoError(t, db.Commit(t.Context()))
	require.NoError(t, db.Close())
}

func TestInvalidIndexPreservesRows(t *testing.T) {
	for name, invalid := range map[string]func(metadata.Document){
		"missing":              func(m metadata.Document) { delete(m, "_ns") },
		"unknown version":      func(m metadata.Document) { m["_format"] = metadata.String("different") },
		"wrong namespace type": func(m metadata.Document) { m["_ns"] = metadata.Int(3) },
		"blank id":             func(m metadata.Document) { m["_id"] = metadata.String("") },
		"bad revision":         func(m metadata.Document) { m["_rev"] = metadata.Int(0) },
		"bad timestamp":        func(m metadata.Document) { m["_time"] = metadata.String("invalid") },
		"untyped":              func(m metadata.Document) { m["user"] = metadata.Bool(true) },
		"ambiguous":            func(m metadata.Document) { m["_rev"] = metadata.Int(2) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			md := row(3)
			invalid(md)
			seed(t, dir, row(1), row(2), md)
			_, err := Open(t.Context(), dir, 2)
			require.ErrorIs(t, err, ErrInvalidIndex)
			db := openNative(t, dir)
			count := 0
			for _, err := range db.Scan(t.Context()) {
				require.NoError(t, err)
				count++
			}
			require.Equal(t, 3, count)
		})
	}
}

func TestRevisionExhausted(t *testing.T) {
	dir := t.TempDir()
	seed(t, dir, row(math.MaxInt64))
	s := testStore(t, dir)
	err := s.Add(t.Context(), []vectorstore.Document{doc("b", "other"), doc("a", "change")})
	require.ErrorIs(t, err, ErrInvalidInput)
	hits, err := s.Search(t.Context(), []float32{1, 0}, vectorstore.SearchOptions{})
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.Equal(t, "original", hits[0].Content)
}

var errInterrupted = errors.New("interrupted")

// Use real disk publications at the boundaries where a flush or process exit
// can leave a different subset of writes in CURRENT.
type interrupted struct {
	index
	point string
}

func (f interrupted) BatchInsertDeferred(ctx context.Context, v [][]float32, m []metadata.Document, p [][]byte) ([]native.ID, error) {
	if f.point == "before insert" {
		return nil, errInterrupted
	}
	return f.index.BatchInsertDeferred(ctx, v, m, p)
}

func (f interrupted) BatchDelete(ctx context.Context, ids []native.ID) (int, error) {
	switch f.point {
	case "before delete":
		return 0, errInterrupted
	case "insert published":
		return 0, errors.Join(errInterrupted, f.index.Commit(ctx))
	case "delete prefix":
		n, err := f.index.BatchDelete(ctx, ids[:1])
		if err != nil {
			return n, err
		}
		return n, errors.Join(errInterrupted, f.index.Commit(ctx))
	}
	return f.index.BatchDelete(ctx, ids)
}

func (f interrupted) Commit(ctx context.Context) error {
	if f.point == "before commit" {
		return errInterrupted
	}
	if err := f.index.Commit(ctx); err != nil {
		return err
	}
	return native.ErrPublicationUnknown
}

func TestInterruptedReplacement(t *testing.T) {
	for _, tc := range []struct{ point, want string }{
		{"before insert", "original"}, {"before delete", "original"},
		{"insert published", "new"}, {"delete prefix", "new"},
		{"before commit", "original"}, {"lost acknowledgment", "new"},
	} {
		t.Run(tc.point, func(t *testing.T) {
			dir, ctx := t.TempDir(), t.Context()
			s := testStore(t, dir)
			require.NoError(t, s.Add(ctx, []vectorstore.Document{doc("a", "original"), doc("b", "original"), doc("c", "untouched")}))
			s.db = interrupted{s.db, tc.point}
			next := []vectorstore.Document{doc("a", "new"), doc("b", "new")}
			err := s.Add(ctx, next)
			require.ErrorIs(t, err, ErrRecoveryRequired)
			if tc.point == "lost acknowledgment" {
				require.ErrorIs(t, err, native.ErrPublicationUnknown)
			} else {
				require.ErrorIs(t, err, errInterrupted)
			}
			_, err = s.Search(ctx, []float32{1, 0}, vectorstore.SearchOptions{})
			require.ErrorIs(t, err, ErrRecoveryRequired)
			require.ErrorIs(t, s.Add(ctx, nil), ErrRecoveryRequired)
			require.ErrorIs(t, s.Delete(ctx, nil, ""), ErrRecoveryRequired)
			require.NoError(t, s.Close())
			s = testStore(t, dir)
			checkVersions(t, s, tc.want)
			require.NoError(t, s.Add(ctx, next))
			require.NoError(t, s.Close())
			checkVersions(t, testStore(t, dir), "new")
		})
	}
}

func checkVersions(t *testing.T, s *Store, want string) {
	t.Helper()
	hits, err := s.Search(t.Context(), []float32{1, 0}, vectorstore.SearchOptions{})
	require.NoError(t, err)
	require.Len(t, hits, 3)
	contents := make(map[string]string)
	for _, h := range hits {
		contents[h.ID] = h.Content
	}
	require.Equal(t, map[string]string{"a": want, "b": want, "c": "untouched"}, contents)
	// Search clamps K to the current logical key count. Check that the
	// physical rows were removed too.
	n := 0
	for _, err := range s.db.Scan(t.Context()) {
		require.NoError(t, err)
		n++
	}
	require.Equal(t, 3, n)
}

func TestInterruptedRepair(t *testing.T) {
	dir, ctx := t.TempDir(), t.Context()
	seed(t, dir, row(3), row(1), row(2))
	s, err := openStore(ctx, interrupted{openNative(t, dir), "delete prefix"}, 2)
	require.Nil(t, s)
	require.ErrorIs(t, err, ErrRecoveryRequired)
	require.ErrorIs(t, err, errInterrupted)
	s = testStore(t, dir)
	require.Equal(t, int64(3), s.rows[key{"", "a"}].revision)
	require.NoError(t, s.Close())
	db := openNative(t, dir)
	count := 0
	for rec, err := range db.Scan(ctx) {
		require.NoError(t, err)
		require.Equal(t, int64(3), rec.Metadata["_rev"].I64)
		count++
	}
	require.Equal(t, 1, count)
}

func TestInterruptedDelete(t *testing.T) {
	dir, ctx := t.TempDir(), t.Context()
	s := testStore(t, dir)
	require.NoError(t, s.Add(ctx, []vectorstore.Document{doc("a", "1"), doc("b", "2")}))
	s.db = interrupted{s.db, "delete prefix"}
	ids := []string{"a", "b"}
	require.ErrorIs(t, s.Delete(ctx, ids, ""), ErrRecoveryRequired)
	require.NoError(t, s.Close())
	s = testStore(t, dir)
	hits, err := s.Search(ctx, []float32{1, 0}, vectorstore.SearchOptions{})
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.Equal(t, "b", hits[0].ID)
	require.NoError(t, s.Delete(ctx, ids, ""))
	require.NoError(t, s.Close())
	s = testStore(t, dir)
	hits, err = s.Search(ctx, []float32{1, 0}, vectorstore.SearchOptions{})
	require.NoError(t, err)
	require.Empty(t, hits)
}

func TestInterruptedClearNamespace(t *testing.T) {
	for _, point := range []string{"before delete", "delete prefix", "before commit", "lost acknowledgment"} {
		t.Run(point, func(t *testing.T) {
			ctx, dir := t.Context(), t.TempDir()
			s := testStore(t, dir)
			require.NoError(t, s.Add(ctx, []vectorstore.Document{doc("a", "other")}))
			require.NoError(t, s.Add(ctx, []vectorstore.Document{doc("a", "private"), doc("b", "private")}, func(o *vectorstore.AddOptions) { o.Namespace = "A" }))
			s.db = interrupted{s.db, point}
			require.ErrorIs(t, s.ClearNamespace(ctx, "A"), ErrRecoveryRequired)
			for _, ns := range []string{"", "A"} {
				out, err := s.ScanNamespace(ctx, ns)
				require.ErrorIs(t, err, ErrRecoveryRequired)
				require.Nil(t, out)
				require.ErrorIs(t, s.ClearNamespace(ctx, ns), ErrRecoveryRequired)
			}
			require.NoError(t, s.Close())
			s = testStore(t, dir)
			require.NoError(t, s.ClearNamespace(ctx, "A"))
			require.NoError(t, s.Close())
			s = testStore(t, dir)
			out, err := s.ScanNamespace(ctx, "")
			require.NoError(t, err)
			require.Len(t, out, 1)
			require.Equal(t, "other", out[0].Content)
			require.Nil(t, out[0].Embedding)
			out, err = s.ScanNamespace(ctx, "A")
			require.NoError(t, err)
			require.Empty(t, out)
		})
	}
}

func TestScanNamespaceGuards(t *testing.T) {
	ctx := t.Context()
	s := testStore(t, t.TempDir())
	require.NoError(t, s.Add(ctx, []vectorstore.Document{doc("a", "body")}))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err := s.ScanNamespace(cancelled, "")
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, s.ClearNamespace(cancelled, ""), context.Canceled)
	_, err = s.ScanNamespace(ctx, "\xff")
	require.ErrorIs(t, err, ErrInvalidInput)
	require.ErrorIs(t, s.ClearNamespace(ctx, "\xff"), ErrInvalidInput)
	k := key{"", "a"}
	stale := s.rows[k]
	stale.revision++
	s.rows[k] = stale
	out, err := s.ScanNamespace(ctx, "")
	require.ErrorIs(t, err, ErrInvalidIndex)
	require.Nil(t, out)
	require.NoError(t, s.Close())
	_, err = s.ScanNamespace(ctx, "")
	require.ErrorIs(t, err, ErrClosed)
	require.ErrorIs(t, s.ClearNamespace(ctx, ""), ErrClosed)
}

type cancelScan struct {
	index
	cancel context.CancelFunc
}

func (s cancelScan) Scan(ctx context.Context, opts ...native.ScanOption) iter.Seq2[*native.Record, error] {
	return func(yield func(*native.Record, error) bool) {
		for row, err := range s.index.Scan(ctx, opts...) {
			if !yield(row, err) {
				return
			}
			s.cancel()
			return
		}
	}
}

func TestCancelledNamespaceScan(t *testing.T) {
	s := testStore(t, t.TempDir())
	require.NoError(t, s.Add(t.Context(), []vectorstore.Document{doc("a", "first"), doc("b", "second")}))
	backend := s.db
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.db = cancelScan{backend, cancel}
	out, err := s.ScanNamespace(ctx, "")
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, out)
	ctx, cancelClear := context.WithCancel(t.Context())
	defer cancelClear()
	s.db = cancelScan{backend, cancelClear}
	require.ErrorIs(t, s.ClearNamespace(ctx, ""), context.Canceled)
	s.db = backend
	out, err = s.ScanNamespace(t.Context(), "")
	require.NoError(t, err)
	require.Len(t, out, 2)
}

type brokenScan struct {
	index
	mode string
}

func (s brokenScan) Scan(ctx context.Context, opts ...native.ScanOption) iter.Seq2[*native.Record, error] {
	return func(yield func(*native.Record, error) bool) {
		for row, err := range s.index.Scan(ctx, opts...) {
			if s.mode == "nil" {
				yield(nil, nil)
				return
			}
			if yield(row, err) && s.mode == "duplicate" {
				yield(row, err)
			}
			return
		}
	}
}

func TestIncompleteNamespaceScan(t *testing.T) {
	ctx := t.Context()
	s := testStore(t, t.TempDir())
	require.NoError(t, s.Add(ctx, []vectorstore.Document{doc("a", "first"), doc("b", "second")}))
	backend := s.db
	for _, mode := range []string{"short", "duplicate", "nil"} {
		t.Run(mode, func(t *testing.T) {
			s.db = brokenScan{backend, mode}
			defer func() { s.db = backend }()
			out, err := s.ScanNamespace(ctx, "")
			require.ErrorIs(t, err, ErrInvalidIndex)
			require.Nil(t, out)
			require.ErrorIs(t, s.ClearNamespace(ctx, ""), ErrInvalidIndex)
		})
	}
	out, err := s.ScanNamespace(ctx, "")
	require.NoError(t, err)
	require.Len(t, out, 2)
}
