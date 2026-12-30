// Package memory provides an in-memory VectorStore implementation.
//
// This implementation is suitable for testing, development, and small datasets.
// For production use with large datasets, consider external backends like Pinecone or Qdrant.
package memory

import (
	"cmp"
	"context"
	"github.com/hupe1980/agentmesh/internal/snapshot"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/vectorstore"
)

// Options configures the in-memory store.
type Options struct {
	// Metric specifies the similarity metric. Default: Cosine
	Metric embedding.Metric
}

// Store is an in-memory VectorStore implementation.
type Store struct {
	docs   map[string]map[string]vectorstore.Document // namespace -> id -> document
	metric embedding.Metric
	mu     sync.RWMutex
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
		docs:   make(map[string]map[string]vectorstore.Document),
		metric: opts.Metric,
	}
}

// Add inserts or updates documents in the store.
func (s *Store) Add(ctx context.Context, docs []vectorstore.Document, optFns ...func(*vectorstore.AddOptions)) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	opts := vectorstore.AddOptions{
		Upsert: true,
	}
	for _, fn := range optFns {
		fn(&opts)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	ns := opts.Namespace
	if s.docs[ns] == nil {
		s.docs[ns] = make(map[string]vectorstore.Document)
	}

	now := time.Now()
	for i, doc := range docs {
		// Generate ID if not provided
		if doc.ID == "" {
			doc.ID = uuid.New().String()
		}

		// Set timestamp if not provided
		if doc.Timestamp.IsZero() {
			doc.Timestamp = now.Add(time.Duration(i) * time.Nanosecond)
		}

		// Check for existing document
		if !opts.Upsert {
			if _, exists := s.docs[ns][doc.ID]; exists {
				continue // Skip existing documents when upsert is disabled
			}
		}

		s.docs[ns][doc.ID] = cloneDocument(doc, true)
	}

	return nil
}

// Search finds documents similar to the query embedding.
func (s *Store) Search(ctx context.Context, queryEmbedding embedding.Vector, opts vectorstore.SearchOptions) ([]vectorstore.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	opts.Normalize()

	if err := opts.Filter.Validate(); err != nil {
		return nil, err
	}
	hits, err := s.topK(ctx, queryEmbedding, opts)
	if err != nil {
		return nil, err
	}
	for i, doc := range hits {
		hits[i] = cloneDocument(doc, opts.IncludeEmbeddings)
	}
	return hits, ctx.Err()
}

func rank(a, b vectorstore.Document) int {
	if a.Score == b.Score {
		return cmp.Compare(a.ID, b.ID)
	}
	return cmp.Compare(b.Score, a.Score)
}

// Keep K leaders and batch up to K challengers before sorting again.
// Stored documents are immutable, so the winners can be copied after unlock.
func (s *Store) topK(ctx context.Context, query embedding.Vector, opts vectorstore.SearchOptions) ([]vectorstore.Document, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	docs := s.docs[opts.Namespace]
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
		doc.Score = float64(embedding.Similarity(query, doc.Embedding, s.metric))
		if !(doc.Score >= opts.MinScore) || (bounded && rank(doc, hits[k-1]) >= 0) {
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
	docs := make([]vectorstore.Document, 0, len(s.docs[namespace]))
	for _, doc := range s.docs[namespace] {
		if ctx.Err() != nil {
			break
		}
		docs = append(docs, doc)
	}
	s.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for i, doc := range docs {
		docs[i] = cloneDocument(doc, false)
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
	delete(s.docs, namespace)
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

	nsDocs := s.docs[namespace]
	if nsDocs == nil {
		return nil
	}

	for _, id := range ids {
		delete(nsDocs, id)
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

	nsDocs := s.docs[namespace]
	if len(nsDocs) == 0 {
		return vectorstore.Stats{}, nil
	}

	var dims int
	for _, doc := range nsDocs {
		if len(doc.Embedding) > 0 {
			dims = len(doc.Embedding)
			break
		}
	}

	return vectorstore.Stats{
		DocumentCount: int64(len(nsDocs)),
		Dimensions:    dims,
	}, nil
}

// Clear removes all documents from the store.
func (s *Store) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.docs = make(map[string]map[string]vectorstore.Document)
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
