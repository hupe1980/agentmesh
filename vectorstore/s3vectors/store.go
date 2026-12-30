package s3vectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3vectors"
	"github.com/aws/aws-sdk-go-v2/service/s3vectors/document"
	"github.com/aws/aws-sdk-go-v2/service/s3vectors/types"
	"github.com/google/uuid"
	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/internal/safeconv"
	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/hupe1980/agentmesh/vectorstore/internal/remote"
)

// Ensure Store implements the interfaces.
var (
	_ vectorstore.VectorStore = (*Store)(nil)
	_ vectorstore.Indexer     = (*Store)(nil)
)

// Client defines the interface for S3 Vectors operations.
// This interface allows for mocking in tests.
type Client interface {
	PutVectors(ctx context.Context, params *s3vectors.PutVectorsInput, optFns ...func(*s3vectors.Options)) (*s3vectors.PutVectorsOutput, error)
	QueryVectors(ctx context.Context, params *s3vectors.QueryVectorsInput, optFns ...func(*s3vectors.Options)) (*s3vectors.QueryVectorsOutput, error)
	DeleteVectors(ctx context.Context, params *s3vectors.DeleteVectorsInput, optFns ...func(*s3vectors.Options)) (*s3vectors.DeleteVectorsOutput, error)
	CreateIndex(ctx context.Context, params *s3vectors.CreateIndexInput, optFns ...func(*s3vectors.Options)) (*s3vectors.CreateIndexOutput, error)
	DeleteIndex(ctx context.Context, params *s3vectors.DeleteIndexInput, optFns ...func(*s3vectors.Options)) (*s3vectors.DeleteIndexOutput, error)
	ListIndexes(ctx context.Context, params *s3vectors.ListIndexesInput, optFns ...func(*s3vectors.Options)) (*s3vectors.ListIndexesOutput, error)
}

// Ensure the AWS SDK client implements our interface.
var _ Client = (*s3vectors.Client)(nil)

// Options configures the S3 Vectors store.
type Options struct {
	// Dimensions is the vector dimensionality. Required for index creation.
	Dimensions int

	// Metric specifies the distance metric. Default: Cosine
	Metric embedding.Metric
}

// Option configures a Store.
type Option func(*Options)

// WithDimensions sets the vector dimensions.
func WithDimensions(dims int) Option {
	return func(o *Options) {
		o.Dimensions = dims
	}
}

// WithMetric sets the distance metric.
func WithMetric(metric embedding.Metric) Option {
	return func(o *Options) {
		o.Metric = metric
	}
}

// Store is an S3 Vectors-backed VectorStore implementation.
type Store struct {
	client           Client
	vectorBucketName string
	indexName        string
	opts             Options
}

// New creates a new S3 Vectors store.
// client is the S3 Vectors client (use s3vectors.NewFromConfig to create one).
// vectorBucketName is the name of the vector bucket.
// indexName is the name of the vector index.
func New(client Client, vectorBucketName, indexName string, optFns ...Option) *Store {
	opts := Options{
		Metric: embedding.Cosine,
	}
	for _, fn := range optFns {
		fn(&opts)
	}

	return &Store{
		client:           client,
		vectorBucketName: vectorBucketName,
		indexName:        indexName,
		opts:             opts,
	}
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
		return fmt.Errorf("s3vectors: insert-only writes: %w", errors.ErrUnsupported)
	}
	scope := remote.Scope(opts.Namespace)
	vectors := make([]types.PutInputVector, len(docs))
	now := time.Now()

	for i, doc := range docs {
		docID := doc.ID
		if docID == "" {
			docID = uuid.New().String()
		}

		if !utf8.ValidString(docID) {
			return errors.New("s3vectors: invalid document ID")
		}
		if doc.Timestamp.IsZero() {
			doc.Timestamp = now.Add(time.Duration(i) * time.Nanosecond)
		}
		metadata, err := remote.Metadata(doc, scope)
		if err != nil {
			return err
		}
		vectors[i] = types.PutInputVector{
			Key:      aws.String(scope + "." + docID),
			Data:     &types.VectorDataMemberFloat32{Value: doc.Embedding},
			Metadata: toDocumentInterface(metadata),
		}
	}

	_, err := s.client.PutVectors(ctx, &s3vectors.PutVectorsInput{
		VectorBucketName: aws.String(s.vectorBucketName),
		IndexName:        aws.String(s.indexName),
		Vectors:          vectors,
	})
	if err != nil {
		return fmt.Errorf("s3vectors: failed to put vectors: %w", err)
	}

	return nil
}

// Search finds documents similar to the query embedding.
func (s *Store) Search(ctx context.Context, queryEmbedding embedding.Vector, opts vectorstore.SearchOptions) ([]vectorstore.Document, error) {
	opts.Normalize()
	if toS3VectorsMetric(s.opts.Metric) == "" {
		return nil, fmt.Errorf("s3vectors: unsupported metric: %w", errors.ErrUnsupported)
	}
	if opts.IncludeEmbeddings {
		return nil, fmt.Errorf("s3vectors: query embeddings: %w", errors.ErrUnsupported)
	}
	scope := remote.Scope(opts.Namespace)
	filter, err := remote.Filter(opts.Filter, scope)
	if err != nil {
		return nil, err
	}

	input := &s3vectors.QueryVectorsInput{
		VectorBucketName: aws.String(s.vectorBucketName),
		IndexName:        aws.String(s.indexName),
		QueryVector:      &types.VectorDataMemberFloat32{Value: queryEmbedding},
		TopK:             aws.Int32(safeconv.IntToInt32(opts.K)),
		ReturnMetadata:   true,
		Filter:           toDocumentInterface(filter),
		ReturnDistance:   true,
	}

	resp, err := s.client.QueryVectors(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("s3vectors: query failed: %w", err)
	}

	// Convert results
	results := make([]vectorstore.Document, 0, len(resp.Vectors))
	for _, v := range resp.Vectors {
		if v.Distance == nil {
			return nil, errors.New("s3vectors: missing result distance")
		}
		distance := float64(*v.Distance)
		score := 1 - distance
		if s.opts.Metric == embedding.Euclidean {
			score = 1 / (1 + distance)
		}
		if score < opts.MinScore {
			continue
		}

		id, ok := strings.CutPrefix(aws.ToString(v.Key), scope+".")
		if !ok || id == "" || v.Metadata == nil {
			return nil, errors.New("s3vectors: invalid scoped result")
		}
		raw, err := v.Metadata.MarshalSmithyDocument()
		if err != nil {
			return nil, fmt.Errorf("s3vectors: read metadata: %w", err)
		}
		var metadata map[string]any
		if err := json.Unmarshal(raw, &metadata); err != nil {
			return nil, fmt.Errorf("s3vectors: decode metadata: %w", err)
		}
		doc := vectorstore.Document{ID: id, Score: score}
		if err := remote.ReadMetadata(&doc, metadata, scope); err != nil {
			return nil, err
		}
		results = append(results, doc)
	}

	return results, nil
}

// Delete removes documents by ID.
func (s *Store) Delete(ctx context.Context, ids []string, namespace string) error {
	if len(ids) == 0 {
		return nil
	}

	scope := remote.Scope(namespace)
	keys := make([]string, len(ids))
	for i, id := range ids {
		if !utf8.ValidString(id) {
			return errors.New("s3vectors: invalid document ID")
		}
		keys[i] = scope + "." + id
	}

	_, err := s.client.DeleteVectors(ctx, &s3vectors.DeleteVectorsInput{
		VectorBucketName: aws.String(s.vectorBucketName),
		IndexName:        aws.String(s.indexName),
		Keys:             keys,
	})
	if err != nil {
		return fmt.Errorf("s3vectors: failed to delete vectors: %w", err)
	}

	return nil
}

// CreateIndex creates a new vector index.
func (s *Store) CreateIndex(ctx context.Context, name string, dims int, metric embedding.Metric) error {
	if toS3VectorsMetric(metric) == "" {
		return fmt.Errorf("s3vectors: unsupported metric: %w", errors.ErrUnsupported)
	}
	_, err := s.client.CreateIndex(ctx, &s3vectors.CreateIndexInput{
		VectorBucketName: aws.String(s.vectorBucketName),
		IndexName:        aws.String(name),
		Dimension:        aws.Int32(safeconv.IntToInt32(dims)),
		DistanceMetric:   toS3VectorsMetric(metric),
	})
	if err != nil {
		return fmt.Errorf("s3vectors: failed to create index %q: %w", name, err)
	}

	return nil
}

// DeleteIndex removes an index and all its data.
func (s *Store) DeleteIndex(ctx context.Context, name string) error {
	_, err := s.client.DeleteIndex(ctx, &s3vectors.DeleteIndexInput{
		VectorBucketName: aws.String(s.vectorBucketName),
		IndexName:        aws.String(name),
	})
	if err != nil {
		return fmt.Errorf("s3vectors: failed to delete index %q: %w", name, err)
	}

	return nil
}

// ListIndexes returns all available indexes in the vector bucket.
func (s *Store) ListIndexes(ctx context.Context) ([]string, error) {
	resp, err := s.client.ListIndexes(ctx, &s3vectors.ListIndexesInput{
		VectorBucketName: aws.String(s.vectorBucketName),
	})
	if err != nil {
		return nil, fmt.Errorf("s3vectors: failed to list indexes: %w", err)
	}

	names := make([]string, len(resp.Indexes))
	for i, idx := range resp.Indexes {
		names[i] = aws.ToString(idx.IndexName)
	}

	return names, nil
}

// Close releases resources.
func (s *Store) Close() error {
	// AWS SDK client doesn't require explicit closing
	return nil
}

// toS3VectorsMetric converts embedding metric to S3 Vectors distance metric.
func toS3VectorsMetric(m embedding.Metric) types.DistanceMetric {
	switch m {
	case embedding.Cosine:
		return types.DistanceMetricCosine
	case embedding.Euclidean:
		return types.DistanceMetricEuclidean
	default:
		return ""
	}
}

// toDocumentInterface converts a map to document.Interface for AWS SDK.
func toDocumentInterface(m map[string]any) document.Interface {
	return document.NewLazyDocument(m)
}
