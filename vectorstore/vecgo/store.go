// Package vecgo implements exact cosine retrieval in a local Vecgo index.
// Open one Store per directory. Supply stable document IDs for retries.
package vecgo

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"math"
	"os"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/vectorstore"
	native "github.com/hupe1980/vecgo"
	"github.com/hupe1980/vecgo/metadata"
	"golang.org/x/sync/semaphore"
)

var (
	// ErrInvalidInput reports invalid vectors, documents or search options.
	ErrInvalidInput = errors.New("vecgo: invalid input")
	// ErrInvalidIndex reports incompatible or ambiguous persisted records.
	ErrInvalidIndex = errors.New("vecgo: invalid index")
	// ErrClosed indicates that Close has already completed.
	ErrClosed = native.ErrClosed
	// ErrRecoveryRequired means a failed mutation may have been published.
	// Close, reopen, inspect the published state and retry using stable IDs.
	ErrRecoveryRequired = errors.New("vecgo: close and reopen after failed mutation")
)

type index interface {
	Scan(context.Context, ...native.ScanOption) iter.Seq2[*native.Record, error]
	Search(context.Context, []float32, int, ...native.SearchOption) ([]native.Candidate, error)
	BatchInsertDeferred(context.Context, [][]float32, []metadata.Document, [][]byte) ([]native.ID, error)
	BatchDelete(context.Context, []native.ID) (int, error)
	Commit(context.Context) error
	Close() error
}

type version struct {
	id       native.ID
	revision int64
}

// Readers acquire one permit. Mutations and Close acquire all permits.
const exclusive = math.MaxInt64

// Store supports concurrent searches and serializes mutations with readers.
// A successful mutation has been committed. A failed one can be partially visible
// after reopening. Deleting a record does not erase historical versions.
type Store struct {
	gate      *semaphore.Weighted
	db        index
	dimension int
	rows      map[key]version
	blocked   error
}

var _ vectorstore.VectorStore = (*Store)(nil)

// Open creates or reopens a dedicated directory and rebuilds its in-memory
// key index. The dimension must match any published data. The host owns
// access control and must exclude other writers, including other processes.
func Open(ctx context.Context, dir string, dimension int) (*Store, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if dir == "" || dimension <= 0 || uint64(dimension) > math.MaxUint32 {
		return nil, fmt.Errorf("%w: expected a directory and positive dimension", ErrInvalidInput)
	}
	// Vecgo stores metadata and bodies in plaintext. Keep newly created
	// directories private without changing permissions on existing paths.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create vecgo directory: %w", err)
	}
	db, err := native.Open(ctx, native.Local(dir), native.Create(dimension, native.MetricCosine))
	if err != nil {
		if errors.Is(err, native.ErrCorrupt) || errors.Is(err, native.ErrIncompatibleFormat) || errors.Is(err, native.ErrInvalidArgument) {
			return nil, fmt.Errorf("%w: %w", ErrInvalidIndex, err)
		}
		return nil, fmt.Errorf("open vecgo: %w", err)
	}
	return openStore(ctx, db, dimension)
}

func openStore(ctx context.Context, db index, dimension int) (*Store, error) {
	s := &Store{db: db, gate: semaphore.NewWeighted(exclusive), dimension: dimension, rows: make(map[key]version)}
	if err := s.rebuild(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return s, nil
}

func (s *Store) rebuild(ctx context.Context) error {
	var stale []native.ID
	tied := make(map[key]bool)
	for row, err := range s.db.Scan(ctx, native.WithScanFields(native.MetadataField)) {
		if err != nil {
			return fmt.Errorf("scan vecgo: %w", err)
		}
		k, rev, _, err := decode(row.Metadata)
		if err != nil {
			return fmt.Errorf("row %d: %w", row.ID, err)
		}
		old, exists := s.rows[k]
		if !exists || rev > old.revision {
			if exists {
				stale = append(stale, old.id)
			}
			s.rows[k] = version{row.ID, rev}
			delete(tied, k)
		} else {
			if rev == old.revision {
				tied[k] = true
			}
			stale = append(stale, row.ID)
		}
	}
	if len(tied) != 0 {
		return fmt.Errorf("%w: multiple rows share a latest revision", ErrInvalidIndex)
	}
	if len(stale) == 0 {
		return ctx.Err()
	}
	return s.publish(ctx, stale)
}

func (s *Store) acquire(ctx context.Context, weight int64) error {
	if err := s.gate.Acquire(ctx, weight); err != nil {
		return err
	}
	if err := s.blocked; err != nil {
		s.gate.Release(weight)
		return err
	}
	return nil
}

// Close waits for in-flight operations and releases the index. It can be
// called repeatedly. Close does not publish a failed batch.
func (s *Store) Close() error {
	if err := s.gate.Acquire(context.Background(), exclusive); err != nil {
		return err
	}
	defer s.gate.Release(exclusive)
	if s.db == nil {
		return nil
	}
	db := s.db
	s.db = nil
	s.rows = nil
	s.blocked = ErrClosed
	return db.Close()
}

type batch struct {
	keys     []key
	vectors  [][]float32
	metadata []metadata.Document
	payloads [][]byte
}

// Prepare the entire batch before writing. A repeated key sees the revision
// staged by the preceding occurrence, even before native IDs are assigned.
func (s *Store) prepare(ctx context.Context, docs []vectorstore.Document, opts vectorstore.AddOptions) (*batch, error) {
	if !utf8.ValidString(opts.Namespace) {
		return nil, fmt.Errorf("%w: invalid namespace", ErrInvalidInput)
	}
	n := len(docs)
	b := &batch{
		keys:     make([]key, 0, n),
		vectors:  make([][]float32, 0, n),
		metadata: make([]metadata.Document, 0, n),
		payloads: make([][]byte, 0, n),
	}
	revisions := make(map[key]int64, n)
	now := time.Now()
	for i, d := range docs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := validateVector(d.Embedding, s.dimension); err != nil {
			return nil, fmt.Errorf("document %d: %w", i, err)
		}
		if !utf8.ValidString(d.ID) {
			return nil, fmt.Errorf("%w: invalid document ID", ErrInvalidInput)
		}
		if d.ID == "" {
			d.ID = uuid.NewString()
		}
		if d.Timestamp.IsZero() {
			d.Timestamp = now.Add(time.Duration(i))
		}
		k := key{opts.Namespace, d.ID}
		rev := max(s.rows[k].revision, revisions[k])
		if rev == math.MaxInt64 && opts.Upsert {
			return nil, fmt.Errorf("%w: revision exhausted", ErrInvalidInput)
		}
		skip := !opts.Upsert && rev != 0
		if !skip {
			rev++
		}
		md, err := encode(k, rev, d.Timestamp, d.Metadata)
		if err != nil {
			return nil, fmt.Errorf("document %d: %w", i, err)
		}
		if skip {
			continue
		}
		revisions[k] = rev
		b.keys = append(b.keys, k)
		b.vectors = append(b.vectors, d.Embedding)
		b.metadata = append(b.metadata, md)
		b.payloads = append(b.payloads, []byte(d.Content))
	}
	return b, nil
}

// Add inserts documents in request order. Existing keys are replaced by
// default. Metadata supports string, bool, int64 and finite float64 values.
func (s *Store) Add(ctx context.Context, docs []vectorstore.Document, options ...func(*vectorstore.AddOptions)) error {
	opts := vectorstore.AddOptions{Upsert: true}
	for _, apply := range options {
		apply(&opts)
	}
	if err := s.acquire(ctx, exclusive); err != nil {
		return err
	}
	defer s.gate.Release(exclusive)
	b, err := s.prepare(ctx, docs, opts)
	if err != nil {
		return err
	}
	if len(b.keys) == 0 {
		return ctx.Err()
	}
	// Searches are exact and we commit immediately, so no live graph is needed.
	ids, err := s.db.BatchInsertDeferred(ctx, b.vectors, b.metadata, b.payloads)
	if err != nil {
		return s.failed(err)
	}
	var stale []native.ID
	for i, k := range b.keys {
		if old, ok := s.rows[k]; ok {
			stale = append(stale, old.id)
		}
		s.rows[k] = version{ids[i], b.metadata[i]["_rev"].I64}
	}
	return s.publish(ctx, stale)
}

// Delete removes current copies of the given IDs in one namespace.
// Missing and repeated IDs are harmless.
func (s *Store) Delete(ctx context.Context, ids []string, namespace string) error {
	if err := s.acquire(ctx, exclusive); err != nil {
		return err
	}
	defer s.gate.Release(exclusive)
	if !utf8.ValidString(namespace) {
		return fmt.Errorf("%w: invalid namespace", ErrInvalidInput)
	}
	stale := make([]native.ID, 0, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !utf8.ValidString(id) {
			return fmt.Errorf("%w: invalid ID", ErrInvalidInput)
		}
		if v, ok := s.rows[key{namespace, id}]; ok {
			stale = append(stale, v.id)
		}
	}
	if len(stale) == 0 {
		return ctx.Err()
	}
	if err := s.publish(ctx, stale); err != nil {
		return err
	}
	for _, id := range ids {
		delete(s.rows, key{namespace, id})
	}
	return nil
}

func (s *Store) publish(ctx context.Context, stale []native.ID) error {
	if len(stale) > 0 {
		if _, err := s.db.BatchDelete(ctx, stale); err != nil {
			return s.failed(err)
		}
	}
	if err := s.db.Commit(ctx); err != nil {
		return s.failed(err)
	}
	return nil
}

func (s *Store) failed(err error) error {
	s.blocked = fmt.Errorf("%w: %w", ErrRecoveryRequired, err)
	return s.blocked
}

// Search ranks eligible documents by exact cosine similarity, breaking ties
// by ascending native ID. Requested embeddings are unit vectors.
func (s *Store) Search(ctx context.Context, query embedding.Vector, opts vectorstore.SearchOptions) ([]vectorstore.Document, error) {
	if err := s.acquire(ctx, 1); err != nil {
		return nil, err
	}
	defer s.gate.Release(1)
	if err := validateVector(query, s.dimension); err != nil {
		return nil, err
	}
	if !finite(opts.MinScore) {
		return nil, fmt.Errorf("%w: nonfinite threshold", ErrInvalidInput)
	}
	opts.Normalize()
	filter, err := filters(opts.Namespace, opts.Filter)
	if err != nil {
		return nil, err
	}
	if len(s.rows) == 0 {
		return nil, ctx.Err()
	}
	options := []native.SearchOption{native.WithExact(), native.WithFilter(filter)}
	if opts.IncludeEmbeddings {
		options = append(options, native.WithVector())
	}
	hits, err := s.db.Search(ctx, query, min(opts.K, len(s.rows)), options...)
	if err != nil {
		return nil, err
	}
	out := make([]vectorstore.Document, 0, len(hits))
	for _, hit := range hits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if float64(hit.Score) < opts.MinScore {
			break
		}
		k, rev, d, err := decode(hit.Metadata)
		if err != nil {
			return nil, err
		}
		if k.namespace != opts.Namespace || s.rows[k] != (version{hit.ID, rev}) {
			return nil, fmt.Errorf("%w: unexpected search result", ErrInvalidIndex)
		}
		d.Content = string(hit.Payload)
		d.Score = float64(hit.Score)
		d.Embedding = hit.Vector
		out = append(out, d)
	}
	return out, nil
}
