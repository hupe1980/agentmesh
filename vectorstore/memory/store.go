// Package memory provides an in-memory VectorStore implementation.
//
// This implementation is suitable for testing, development, and small datasets.
// For production use with large datasets, consider external backends like Pinecone or Qdrant.
package memory

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"sort"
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

	docs, err := s.selectDocuments(ctx, opts.Namespace, opts.Filter)
	if err != nil || len(docs) == 0 {
		return nil, err
	}
	candidates := docs[:0]
	for _, doc := range docs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		doc.Score = float64(embedding.Similarity(queryEmbedding, doc.Embedding, s.metric))
		if doc.Score >= opts.MinScore {
			candidates = append(candidates, doc)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.Score == b.Score {
			return a.ID < b.ID
		}
		return a.Score > b.Score
	})
	results := make([]vectorstore.Document, min(opts.K, len(candidates)))
	for i := range results {
		results[i] = cloneDocument(candidates[i], opts.IncludeEmbeddings)
	}
	return results, nil
}

// Documents in the store are immutable. Copy the headers under lock, then
// score and sort without blocking writers.
func (s *Store) selectDocuments(ctx context.Context, namespace string, filter vectorstore.Filter) ([]vectorstore.Document, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	docs := make([]vectorstore.Document, 0, len(s.docs[namespace]))
	for _, doc := range s.docs[namespace] {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if filter == nil || matchesFilter(doc.Metadata, filter) {
			docs = append(docs, doc)
		}
	}
	return docs, ctx.Err()
}

func cloneDocument(doc vectorstore.Document, embeddings bool) vectorstore.Document {
	doc.Metadata = maps.Clone(doc.Metadata)
	if embeddings {
		doc.Embedding = slices.Clone(doc.Embedding)
	} else {
		doc.Embedding = nil
	}
	return doc
}

// ScanNamespace lists all records in a namespace without their embeddings.
func (s *Store) ScanNamespace(ctx context.Context, namespace string) ([]vectorstore.Document, error) {
	docs, err := s.selectDocuments(ctx, namespace, nil)
	if err != nil {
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
