package pinecone

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/internal/safeconv"
	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/hupe1980/agentmesh/vectorstore/internal/remote"
	"github.com/pinecone-io/go-pinecone/pinecone"
	"google.golang.org/protobuf/types/known/structpb"
)

// Ensure Store implements the interfaces.
var (
	_ vectorstore.VectorStore  = (*Store)(nil)
	_ vectorstore.Indexer      = (*Store)(nil)
	_ vectorstore.TextSearcher = (*Store)(nil)
)

// SparseEncoder generates sparse vector representations from text.
// Used for hybrid search to create the keyword/BM25 component.
type SparseEncoder interface {
	// Encode generates a sparse vector from text.
	// Returns indices and values representing non-zero dimensions.
	Encode(text string) (indices []uint32, values []float32, err error)
}

// IndexConnection defines the interface for Pinecone index data operations.
// This interface allows for mocking in tests.
type IndexConnection interface {
	UpsertVectors(ctx context.Context, in []*pinecone.Vector) (uint32, error)
	QueryByVectorValues(ctx context.Context, in *pinecone.QueryByVectorValuesRequest) (*pinecone.QueryVectorsResponse, error)
	DeleteVectorsById(ctx context.Context, ids []string) error
	Close() error
}

// Client defines the interface for Pinecone control plane operations.
// This interface allows for mocking in tests.
type Client interface {
	CreateServerlessIndex(ctx context.Context, in *pinecone.CreateServerlessIndexRequest) (*pinecone.Index, error)
	DeleteIndex(ctx context.Context, name string) error
	ListIndexes(ctx context.Context) ([]*pinecone.Index, error)
}

// Options configures the Pinecone store.
type Options struct {
	// Metric specifies the distance metric. Default: Cosine
	Metric embedding.Metric

	// Cloud specifies the cloud provider for serverless indexes.
	Cloud string

	// Region specifies the region for serverless indexes.
	Region string

	// SparseEncoder generates sparse vectors for hybrid search.
	// A nonzero keyword weight requires an encoder and a dot-product index.
	SparseEncoder SparseEncoder
}

// Option configures a Store.
type Option func(*Options)

// WithMetric sets the distance metric.
func WithMetric(metric embedding.Metric) Option {
	return func(o *Options) {
		o.Metric = metric
	}
}

// WithCloud sets the cloud provider for serverless indexes.
func WithCloud(cloud string) Option {
	return func(o *Options) {
		o.Cloud = cloud
	}
}

// WithRegion sets the region for serverless indexes.
func WithRegion(region string) Option {
	return func(o *Options) {
		o.Region = region
	}
}

// WithSparseEncoder sets the sparse encoder for hybrid search.
// This is required for true hybrid search functionality.
func WithSparseEncoder(encoder SparseEncoder) Option {
	return func(o *Options) {
		o.SparseEncoder = encoder
	}
}

// Store is a Pinecone-backed VectorStore implementation.
type Store struct {
	client    Client
	idx       IndexConnection
	indexName string
	opts      Options
}

// New creates a new Pinecone vector store.
func New(client Client, idx IndexConnection, indexName string, optFns ...Option) *Store {
	opts := Options{
		Metric: embedding.Cosine,
		Cloud:  "aws",
		Region: "us-east-1",
	}
	for _, fn := range optFns {
		fn(&opts)
	}

	return &Store{
		client:    client,
		idx:       idx,
		indexName: indexName,
		opts:      opts,
	}
}

// SDK operations read Namespace from their receiver. Copy the lightweight
// handle per request, sharing the underlying gRPC connection without racing.
// A host-bound handle or custom implementation cannot switch namespaces.
func (s *Store) index(namespace string) (IndexConnection, error) {
	if idx, ok := s.idx.(*pinecone.IndexConnection); ok && idx.Namespace == "" {
		bound := *idx
		bound.Namespace = remote.Scope(namespace)
		return &bound, nil
	}
	if namespace != "" {
		return nil, fmt.Errorf("pinecone: namespace on bound index connection: %w", errors.ErrUnsupported)
	}
	return s.idx, nil
}

// Add inserts or updates documents in the store.
func (s *Store) Add(ctx context.Context, docs []vectorstore.Document, optFns ...func(*vectorstore.AddOptions)) error {
	if len(docs) == 0 {
		return nil
	}

	opts := vectorstore.AddOptions{
		Upsert: true,
	}
	for _, fn := range optFns {
		fn(&opts)
	}

	if !opts.Upsert {
		return fmt.Errorf("pinecone: insert-only writes: %w", errors.ErrUnsupported)
	}
	idx, err := s.index(opts.Namespace)
	if err != nil {
		return err
	}
	scope := remote.Scope(opts.Namespace)
	vectors := make([]*pinecone.Vector, len(docs))
	now := time.Now()

	for i, doc := range docs {
		docID := doc.ID
		if docID == "" {
			docID = uuid.New().String()
		}

		if doc.Timestamp.IsZero() {
			doc.Timestamp = now.Add(time.Duration(i) * time.Nanosecond)
		}
		metadata, err := remote.Metadata(doc, scope)
		if err != nil {
			return err
		}
		metadataStruct, err := structpb.NewStruct(metadata)
		if err != nil {
			return fmt.Errorf("pinecone: failed to create metadata: %w", err)
		}

		vectors[i] = &pinecone.Vector{
			Id:       docID,
			Values:   doc.Embedding,
			Metadata: metadataStruct,
		}
		if s.opts.SparseEncoder != nil {
			sparse, err := s.sparse(doc.Content)
			if err != nil {
				return err
			}
			vectors[i].SparseValues = sparse
		}
	}

	_, err = idx.UpsertVectors(ctx, vectors)
	if err != nil {
		return fmt.Errorf("pinecone: failed to upsert vectors: %w", err)
	}

	return nil
}

// Search finds documents similar to the query embedding.
func (s *Store) Search(ctx context.Context, queryEmbedding embedding.Vector, opts vectorstore.SearchOptions) ([]vectorstore.Document, error) {
	opts.Normalize()

	return s.query(ctx, queryEmbedding, opts, nil, 1)
}

// SearchHybrid weights both query vectors for a single dot-product index.
func (s *Store) SearchHybrid(ctx context.Context, query string, queryEmbedding embedding.Vector, opts vectorstore.HybridSearchOptions) ([]vectorstore.Document, error) {
	opts.Normalize()
	if opts.Alpha == 1 {
		return s.Search(ctx, queryEmbedding, opts.SearchOptions)
	}
	if math.IsNaN(opts.Alpha) {
		return nil, errors.New("pinecone: invalid hybrid weight")
	}
	return s.query(ctx, queryEmbedding, opts.SearchOptions, &query, float32(opts.Alpha))
}

func (s *Store) sparse(text string) (*pinecone.SparseValues, error) {
	if s.opts.SparseEncoder == nil || s.opts.Metric != embedding.DotProduct {
		return nil, fmt.Errorf("pinecone: hybrid search requires WithSparseEncoder and WithMetric(embedding.DotProduct): %w", errors.ErrUnsupported)
	}
	indices, values, err := s.opts.SparseEncoder.Encode(text)
	if err != nil {
		return nil, fmt.Errorf("pinecone: failed to encode sparse vector: %w", err)
	}
	if len(indices) == 0 || len(indices) != len(values) {
		return nil, errors.New("pinecone: empty or mismatched sparse vector")
	}
	return &pinecone.SparseValues{Indices: slices.Clone(indices), Values: slices.Clone(values)}, nil
}

func (s *Store) query(ctx context.Context, vector embedding.Vector, opts vectorstore.SearchOptions, text *string, alpha float32) ([]vectorstore.Document, error) {
	idx, err := s.index(opts.Namespace)
	if err != nil {
		return nil, err
	}
	scope := remote.Scope(opts.Namespace)
	filter, err := buildFilter(opts.Filter, scope)
	if err != nil {
		return nil, err
	}
	req := &pinecone.QueryByVectorValuesRequest{
		Vector: vector, TopK: safeconv.IntToUint32(opts.K), MetadataFilter: filter,
		IncludeValues: opts.IncludeEmbeddings, IncludeMetadata: true,
	}
	if text != nil {
		sparse, err := s.sparse(*text)
		if err != nil {
			return nil, err
		}
		req.SparseValues = sparse
		for i := range sparse.Values {
			sparse.Values[i] *= 1 - alpha
		}
		req.Vector = slices.Clone(vector)
		for i := range req.Vector {
			req.Vector[i] *= alpha
		}
	}
	resp, err := idx.QueryByVectorValues(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("pinecone: search failed: %w", err)
	}
	return s.convertMatches(resp.Matches, opts, scope)
}

// Delete removes documents by ID.
func (s *Store) Delete(ctx context.Context, ids []string, namespace string) error {
	if len(ids) == 0 {
		return nil
	}

	idx, err := s.index(namespace)
	if err != nil {
		return err
	}
	err = idx.DeleteVectorsById(ctx, ids)
	if err != nil {
		return fmt.Errorf("pinecone: failed to delete vectors: %w", err)
	}

	return nil
}

// CreateIndex creates a new serverless index.
func (s *Store) CreateIndex(ctx context.Context, name string, dims int, metric embedding.Metric) error {
	_, err := s.client.CreateServerlessIndex(ctx, &pinecone.CreateServerlessIndexRequest{
		Name:      name,
		Dimension: safeconv.IntToInt32(dims),
		Metric:    toPineconeMetric(metric),
		Cloud:     pinecone.Cloud(s.opts.Cloud),
		Region:    s.opts.Region,
	})
	if err != nil {
		return fmt.Errorf("pinecone: failed to create index %q: %w", name, err)
	}

	return nil
}

// DeleteIndex removes an index and all its data.
func (s *Store) DeleteIndex(ctx context.Context, name string) error {
	err := s.client.DeleteIndex(ctx, name)
	if err != nil {
		return fmt.Errorf("pinecone: failed to delete index %q: %w", name, err)
	}

	return nil
}

// ListIndexes returns all available indexes.
func (s *Store) ListIndexes(ctx context.Context) ([]string, error) {
	indexes, err := s.client.ListIndexes(ctx)
	if err != nil {
		return nil, fmt.Errorf("pinecone: failed to list indexes: %w", err)
	}

	names := make([]string, len(indexes))
	for i, idx := range indexes {
		names[i] = idx.Name
	}

	return names, nil
}

// Close releases resources.
func (s *Store) Close() error {
	if s.idx != nil {
		return s.idx.Close()
	}
	return nil
}

// buildFilter creates a Pinecone metadata filter from vectorstore filter options.
func buildFilter(filter vectorstore.Filter, scope string) (*pinecone.MetadataFilter, error) {
	f, err := remote.Filter(filter, scope)
	if err != nil {
		return nil, err
	}
	for _, value := range filter {
		list, _ := value.([]any)
		for _, v := range list {
			if _, ok := v.(bool); ok {
				return nil, fmt.Errorf("pinecone: boolean list filter: %w", errors.ErrUnsupported)
			}
		}
	}
	return structpb.NewStruct(f)
}

func (s *Store) convertMatches(matches []*pinecone.ScoredVector, opts vectorstore.SearchOptions, scope string) ([]vectorstore.Document, error) {
	results := make([]vectorstore.Document, 0, len(matches))
	for _, match := range matches {
		if match == nil || match.Vector == nil || match.Vector.Metadata == nil {
			return nil, errors.New("pinecone: missing scoped result")
		}
		doc := vectorstore.Document{ID: match.Vector.Id, Score: float64(match.Score)}
		if s.opts.Metric == embedding.Euclidean {
			doc.Score = 1 / (1 + doc.Score)
		}
		if doc.Score < opts.MinScore {
			continue
		}
		if err := remote.ReadMetadata(&doc, match.Vector.Metadata.AsMap(), scope); err != nil {
			return nil, err
		}
		if opts.IncludeEmbeddings {
			doc.Embedding = match.Vector.Values
		}
		results = append(results, doc)
	}
	return results, nil
}

// toPineconeMetric converts embedding metric to Pinecone metric.
func toPineconeMetric(m embedding.Metric) pinecone.IndexMetric {
	switch m {
	case embedding.Cosine:
		return pinecone.Cosine
	case embedding.Euclidean:
		return pinecone.Euclidean
	case embedding.DotProduct:
		return pinecone.Dotproduct
	default:
		return pinecone.Cosine
	}
}
