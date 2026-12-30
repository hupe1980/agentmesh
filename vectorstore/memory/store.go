// Package memory provides an in-memory VectorStore implementation.
//
// The store checks dimensions per namespace, validates whole batches before
// publication and performs exact search. Invalid vectors return [ErrInvalidInput].
package memory

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/internal/snapshot"
	"github.com/hupe1980/agentmesh/vectorstore"
)

// Options configures the in-memory store.
type Options struct {
	// Metric specifies the similarity metric. Default: Cosine
	Metric embedding.Metric
}

type collection struct {
	width int
	docs  map[string]vectorstore.Document
}

// Store is an in-memory VectorStore implementation. Each nonempty namespace
// has one vector width, established by the first successful insertion.
type Store struct {
	collections map[string]collection
	metric      embedding.Metric
	mu          sync.RWMutex
}

// New creates a new in-memory vector store.
func New(optFns ...func(*Options)) *Store {
	opts := Options{
		Metric: embedding.Cosine,
	}
	for _, fn := range optFns {
		fn(&opts)
	}

	return &Store{
		collections: make(map[string]collection),
		metric:      opts.Metric,
	}
}

// Add validates the whole batch before publishing any changes. Every vector
// must be nonempty and finite. Cosine also requires a nonzero norm. Disabling
// upserts skips duplicate writes but still checks their vectors.
func (s *Store) Add(ctx context.Context, docs []vectorstore.Document, optFns ...func(*vectorstore.AddOptions)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	opts := vectorstore.AddOptions{Upsert: true}
	for _, fn := range optFns {
		fn(&opts)
	}
	if len(docs) == 0 {
		return nil
	}

	batch, err := s.prepare(ctx, docs)
	if err != nil {
		return err
	}
	width := len(batch[0].Embedding)

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	c := s.collections[opts.Namespace]
	if c.docs == nil {
		c = collection{width: width, docs: make(map[string]vectorstore.Document, len(batch))}
		s.collections[opts.Namespace] = c
	} else if c.width != width {
		return fmt.Errorf("%w: vector width %d, expected %d", ErrInvalidInput, width, c.width)
	}
	for _, doc := range batch {
		if !opts.Upsert {
			if _, exists := c.docs[doc.ID]; exists {
				continue
			}
		}
		c.docs[doc.ID] = doc
	}
	return nil
}

func (s *Store) prepare(ctx context.Context, docs []vectorstore.Document) ([]vectorstore.Document, error) {
	// Prepare detached records outside the write lock. Once publication
	// starts there are no fallible operations between individual updates.
	width := len(docs[0].Embedding)
	batch := make([]vectorstore.Document, len(docs))
	now := time.Now()
	for i, doc := range docs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(doc.Embedding) != width {
			return nil, fmt.Errorf("%w: inconsistent vector dimensions in batch", ErrInvalidInput)
		}
		if _, err := s.validate(doc.Embedding); err != nil {
			return nil, err
		}
		if doc.ID == "" {
			doc.ID = uuid.NewString()
		}
		if doc.Timestamp.IsZero() {
			doc.Timestamp = now.Add(time.Duration(i))
		}
		batch[i] = cloneDocument(doc, true)
	}
	return batch, nil
}

// Search checks the query even when the namespace or filter matches no records.
// Non-finite thresholds and invalid vectors return [ErrInvalidInput]. Equal
// scores are ordered by ascending document ID.
func (s *Store) Search(ctx context.Context, queryEmbedding embedding.Vector, opts vectorstore.SearchOptions) ([]vectorstore.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if math.IsNaN(opts.MinScore) || math.IsInf(opts.MinScore, 0) {
		return nil, fmt.Errorf("%w: non-finite score threshold", ErrInvalidInput)
	}
	norm2, err := s.validate(queryEmbedding)
	if err != nil {
		return nil, err
	}
	opts.Normalize()
	if err := opts.Filter.Validate(); err != nil {
		return nil, err
	}
	hits, err := s.topK(ctx, queryEmbedding, norm2, opts)
	if err != nil {
		return nil, err
	}
	return cloneResults(ctx, hits, opts.IncludeEmbeddings)
}

func rank(a, b vectorstore.Document) int {
	if a.Score == b.Score {
		return cmp.Compare(a.ID, b.ID)
	}
	return cmp.Compare(b.Score, a.Score)
}

// Compare the cutoff without copying two documents per candidate.
func ahead(score float64, id string, last *vectorstore.Document) bool {
	return score > last.Score || (score == last.Score && id < last.ID)
}

// Keep K leaders and batch up to K challengers before sorting again.
// Stored documents are immutable, so the winners can be copied after unlock.
func (s *Store) topK(ctx context.Context, query embedding.Vector, norm2 float64, opts vectorstore.SearchOptions) ([]vectorstore.Document, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.collections[opts.Namespace]
	if c.width != 0 && c.width != len(query) {
		return nil, fmt.Errorf("%w: query width %d, expected %d", ErrInvalidInput, len(query), c.width)
	}
	docs := c.docs
	k := min(opts.K, len(docs))
	if k == 0 {
		return nil, ctx.Err()
	}
	hits := make([]vectorstore.Document, 0, min(k*2, len(docs)))
	bounded := false
	for _, doc := range docs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(opts.Filter) > 0 && !matchesFilter(doc.Metadata, opts.Filter) {
			continue
		}
		doc.Score = s.score(query, doc.Embedding, norm2)
		if doc.Score < opts.MinScore || (bounded && !ahead(doc.Score, doc.ID, &hits[k-1])) {
			continue
		}
		hits = append(hits, doc)
		if len(hits) == 2*k {
			slices.SortFunc(hits, rank)
			hits = hits[:k]
			bounded = true
		}
	}
	slices.SortFunc(hits, rank)
	n := min(k, len(hits))
	clear(hits[n:cap(hits)])
	return hits[:n:n], ctx.Err()
}

func cloneDocument(doc vectorstore.Document, embeddings bool) vectorstore.Document {
	doc.Metadata = snapshot.Copy(doc.Metadata, nil)
	if embeddings {
		doc.Embedding = slices.Clone(doc.Embedding)
	} else {
		doc.Embedding = nil
	}
	return doc
}

// ScanNamespace lists all records in a namespace without their embeddings.
func (s *Store) ScanNamespace(ctx context.Context, namespace string) ([]vectorstore.Document, error) {
	s.mu.RLock()
	docs := make([]vectorstore.Document, 0, len(s.collections[namespace].docs))
	for _, doc := range s.collections[namespace].docs {
		if ctx.Err() != nil {
			break
		}
		docs = append(docs, doc)
	}
	s.mu.RUnlock()
	return cloneResults(ctx, docs, false)
}

func cloneResults(ctx context.Context, docs []vectorstore.Document, embeddings bool) ([]vectorstore.Document, error) {
	for i, doc := range docs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		docs[i] = cloneDocument(doc, embeddings)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return docs, nil
}

// ClearNamespace deletes one complete namespace in a single critical section.
func (s *Store) ClearNamespace(ctx context.Context, namespace string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	delete(s.collections, namespace)
	return nil
}

// Delete removes documents by ID.
func (s *Store) Delete(ctx context.Context, ids []string, namespace string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	nsDocs := s.collections[namespace].docs
	if nsDocs == nil {
		return nil
	}

	for _, id := range ids {
		delete(nsDocs, id)
	}
	if len(nsDocs) == 0 {
		delete(s.collections, namespace)
	}

	return nil
}

// Close releases resources. For in-memory store, this is a no-op.
func (s *Store) Close() error {
	return nil
}

// Stats returns storage statistics.
func (s *Store) Stats(ctx context.Context, namespace string) (vectorstore.Stats, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if err := ctx.Err(); err != nil {
		return vectorstore.Stats{}, err
	}
	c := s.collections[namespace]
	return vectorstore.Stats{DocumentCount: int64(len(c.docs)), Dimensions: c.width}, nil
}

// Clear removes all documents from the store.
func (s *Store) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.collections)
}

// matchesFilter checks if document metadata matches the filter criteria.
func matchesFilter(metadata vectorstore.Metadata, filter vectorstore.Filter) bool {
	if metadata == nil && len(filter) > 0 {
		return false
	}

	for key, filterValue := range filter {
		metaValue, exists := metadata[key]
		if !exists {
			return false
		}

		// Handle slice values (IN filter)
		if values, ok := filterValue.([]any); ok {
			found := false
			for _, v := range values {
				if reflect.DeepEqual(metaValue, v) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		} else if !reflect.DeepEqual(metaValue, filterValue) {
			return false
		}
	}

	return true
}
