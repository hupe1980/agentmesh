package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/hupe1980/vecgo"
	"github.com/hupe1980/vecgo/lexical/bm25"
	"github.com/hupe1980/vecgo/metadata"
	"golang.org/x/sync/errgroup"
)

var methods = []string{"dense", "lexical", "hybrid"}

type engine struct {
	db      *vecgo.DB
	method  string
	current map[vecgo.ID]int
	corpus  string
}

func (e *engine) open(ctx context.Context, dir string) error {
	opts := []vecgo.Option{vecgo.Create(dim, vecgo.MetricCosine)}
	if e.method != "dense" {
		opts = append(opts, vecgo.WithLexicalIndex(bm25.New(), "text"))
	}
	db, err := vecgo.Open(ctx, vecgo.Local(dir), opts...)
	e.db = db
	return err
}

func disk(dir string) (int64, error) {
	var size int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil || d.IsDir() {
			return err
		}
		fi, err := d.Info()
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		size += fi.Size()
		return checkDisk(size)
	})
	return size, err
}

func checkDisk(size int64) error {
	if size >= 4<<30 {
		return fmt.Errorf("disk limit reached at %d bytes", size)
	}
	return nil
}

func (e *engine) build(ctx context.Context, dir string, n int) error {
	digest := sha256.New()
	for i := 0; i < n; i += 2048 {
		size := min(n-i, 2048)
		vs := make([][]float32, size)
		docs := make([]metadata.Document, size)
		for j := range size {
			vs[j] = vector(i + j)
			docs[j] = row(i + j)
			if err := binary.Write(digest, binary.LittleEndian, vs[j]); err != nil {
				return err
			}
			fmt.Fprintln(digest, body(i+j), (i+j)%100)
		}
		ids, err := e.db.BatchInsertDeferred(ctx, vs, docs, nil)
		if err != nil {
			return err
		}
		if len(ids) != size {
			return errors.New("incomplete insert")
		}
		for j, k := range ids {
			if _, ok := e.current[k]; ok {
				return errors.New("reused native id")
			}
			e.current[k] = i + j
		}
		if _, err = disk(dir); err != nil {
			return err
		}
	}
	e.corpus = fmt.Sprintf("%x", digest.Sum(nil))
	return e.db.Commit(ctx)
}

func checked(rows []vecgo.Candidate, ids map[vecgo.ID]int, scope int) ([]int, error) {
	if len(rows) > 10 {
		return nil, errors.New("too many rows")
	}
	out := make([]int, 0, len(rows))
	for _, hit := range rows {
		id, ok := ids[hit.ID]
		if !ok || id%100 >= scope || slices.Contains(out, id) {
			return nil, errors.New("stale, foreign or duplicate row")
		}
		out = append(out, id)
	}
	return out, nil
}

func (e *engine) search(ctx context.Context, q query, scope int) ([]int, error) {
	filter := metadata.NewFilterSet(metadata.Filter{Key: "bucket", Operator: metadata.OpLessThan, Value: metadata.Int(int64(scope))})
	opts := []vecgo.SearchOption{vecgo.WithExact(), vecgo.WithFilter(filter), vecgo.WithoutData()}
	var rows []vecgo.Candidate
	var err error
	switch e.method {
	case "dense":
		rows, err = e.db.Search(ctx, q.Vector, 10, opts...)
	case "hybrid":
		rows, err = e.db.HybridSearch(ctx, q.Vector, q.Text, 10, 60, opts...)
	case "lexical":
		rows, err = e.db.TextSearch(ctx, q.Text, 10, opts...)
	default:
		return nil, errors.New("unknown ranking")
	}
	if err != nil {
		return nil, err
	}
	return checked(rows, e.current, scope)
}

func (e *engine) reference(ctx context.Context, qs []query, scope int) ([]outcome, error) {
	out := make([]outcome, len(qs))
	for i, q := range qs {
		rows, err := e.search(ctx, q, scope)
		if err != nil {
			return nil, err
		}
		out[i] = outcome{q.Group, q.Gold, rows}
	}
	return out, nil
}

// Each reader takes a disjoint stripe. No request waits behind a shared queue.
func (e *engine) pass(ctx context.Context, r *result, qs []query, readers int) (sample, error) {
	delay := make([]int64, len(qs))
	g, ctx := errgroup.WithContext(ctx)
	start := time.Now()
	for w := range readers {
		g.Go(func() error {
			for i := w; i < len(qs); i += readers {
				tick := time.Now()
				rows, err := e.search(ctx, qs[i], r.Scope)
				delay[i] = time.Since(tick).Nanoseconds()
				if err != nil {
					return err
				}
				if !slices.Equal(rows, r.Cases[i].Ranks) {
					return fmt.Errorf("unstable ranks for case %d", i)
				}
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return sample{}, err
	}
	elapsed := time.Since(start)
	slices.Sort(delay)
	return sample{delay[(len(delay)*95+99)/100-1], float64(len(qs)) / elapsed.Seconds()}, nil
}

func (e *engine) measure(ctx context.Context, r result, qs []query, passes int) (result, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if _, err := e.reference(ctx, qs[:40], r.Scope); err != nil {
		return r, err
	}
	for range passes {
		s, err := e.pass(ctx, &r, qs[40:], r.Readers)
		if err != nil {
			return r, err
		}
		r.Samples = append(r.Samples, s)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := e.pass(ctx, &r, qs[40:], r.Readers); err != nil {
		return r, err
	}
	runtime.ReadMemStats(&after)
	r.Allocs = float64(after.Mallocs-before.Mallocs) / 200
	r.Status = "complete"
	return r, nil
}

func evaluate(ctx context.Context, dir string, n int, method string, build, passes int) (results []result, err error) {
	e := engine{method: method, current: make(map[vecgo.ID]int, n)}
	started := time.Now()
	if err = e.open(ctx, dir); err != nil {
		return nil, err
	}
	defer func() {
		if e.db != nil {
			err = errors.Join(err, e.db.Close())
		}
	}()
	if err = e.build(ctx, dir, n); err != nil {
		return nil, err
	}
	base := result{Rows: n, Build: build, Method: method, BuildMS: time.Since(started).Milliseconds()}
	base.Disk, err = disk(dir)
	if err != nil {
		return nil, err
	}
	var refs []result
	for _, mask := range []int{1, 10, 100} {
		r := base
		r.Scope = mask
		qs := questions(n, mask)
		raw, err := json.Marshal(qs)
		if err != nil {
			return nil, err
		}
		r.Fingerprint = fmt.Sprintf("%s-%x", e.corpus, sha256.Sum256(raw))
		r.Cases, err = e.reference(ctx, qs[40:], mask)
		if err != nil {
			return nil, err
		}
		refs = append(refs, r)
	}
	err = e.db.Close()
	e.db = nil
	if err != nil {
		return nil, err
	}
	started = time.Now()
	if err = e.open(ctx, dir); err != nil {
		return nil, err
	}
	reopen := time.Since(started).Microseconds()
	for _, r := range refs {
		r.ReopenUS = reopen
		for _, readers := range []int{1, 8} {
			r.Readers = readers
			x, err := e.measure(ctx, r, questions(n, r.Scope), passes)
			if err != nil {
				return nil, err
			}
			results = append(results, x)
		}
	}
	if _, err = disk(dir); err != nil {
		return nil, err
	}
	return results, nil
}
