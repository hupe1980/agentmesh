package weaviate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/go-openapi/strfmt"
	"github.com/google/uuid"
	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/internal/floatconv"
	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/hupe1980/agentmesh/vectorstore/internal/remote"
	weaviateclient "github.com/weaviate/weaviate-go-client/v5/weaviate"
	"github.com/weaviate/weaviate-go-client/v5/weaviate/filters"
	"github.com/weaviate/weaviate-go-client/v5/weaviate/graphql"
	"github.com/weaviate/weaviate/entities/models"
)

const (
	fieldContent   = "content"
	fieldDistance  = "distance"
	fieldDocID     = "docID"
	fieldMetadata  = "metadata"
	fieldNamespace = "agentmeshScope"
	fieldText      = "text"
	fieldTimestamp = "timestamp"
)

// Ensure Store implements the interfaces.
var (
	_ vectorstore.VectorStore  = (*Store)(nil)
	_ vectorstore.Indexer      = (*Store)(nil)
	_ vectorstore.TextSearcher = (*Store)(nil)
)

// Client defines the interface for Weaviate operations.
// This interface allows for mocking in tests.
type Client interface {
	// Schema operations
	ClassExists(ctx context.Context, className string) (bool, error)
	CreateClass(ctx context.Context, class *models.Class) error
	DeleteClass(ctx context.Context, className string) error
	GetSchema(ctx context.Context) (*models.Schema, error)

	// Batch operations
	BatchObjects(ctx context.Context, objects []*models.Object) ([]models.ObjectsGetResponse, error)

	// Data operations
	DeleteObject(ctx context.Context, className, id string) error

	// GraphQL operations
	GraphQLQuery(ctx context.Context, className string, fields []graphql.Field, nearVector []float32, limit int, where *filters.WhereBuilder) (*models.GraphQLResponse, error)

	// GraphQLHybridQuery performs a hybrid search combining keyword (BM25) and vector search.
	GraphQLHybridQuery(ctx context.Context, className string, fields []graphql.Field, query string, vector []float32, alpha float32, limit int, where *filters.WhereBuilder) (*models.GraphQLResponse, error)
}

// Options configures the Weaviate store.
type Options struct {
	// ClassName is the Weaviate class name. Default: "Document"
	ClassName string

	// Metric specifies the distance metric. Default: Cosine
	Metric embedding.Metric
}

// Option configures a Store.
type Option func(*Options)

// WithClassName sets the class name.
func WithClassName(name string) Option {
	return func(o *Options) {
		o.ClassName = name
	}
}

// WithMetric sets the distance metric.
func WithMetric(metric embedding.Metric) Option {
	return func(o *Options) {
		o.Metric = metric
	}
}

// Store is a Weaviate-backed VectorStore implementation.
type Store struct {
	client Client
	opts   Options
}

// NewFromClient creates a new Weaviate vector store with the provided client.
func NewFromClient(client Client, optFns ...Option) *Store {
	opts := Options{
		ClassName: "Document",
		Metric:    embedding.Cosine,
	}
	for _, fn := range optFns {
		fn(&opts)
	}

	return &Store{
		client: client,
		opts:   opts,
	}
}

// New creates a new Weaviate vector store from configuration.
// host is the Weaviate host (e.g., "localhost:8080").
// scheme is the HTTP scheme ("http" or "https").
func New(ctx context.Context, host, scheme string, optFns ...Option) (*Store, error) {
	cfg := weaviateclient.Config{
		Host:   host,
		Scheme: scheme,
	}

	weaviateClient, err := weaviateclient.NewClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("weaviate: failed to create client: %w", err)
	}

	client := &weaviateClientWrapper{client: weaviateClient}
	store := NewFromClient(client, optFns...)

	return store, nil
}

// weaviateClientWrapper wraps the weaviate client to implement the Client interface.
type weaviateClientWrapper struct {
	client *weaviateclient.Client
}

// ClassExists checks if a class exists.
func (w *weaviateClientWrapper) ClassExists(ctx context.Context, className string) (bool, error) {
	return w.client.Schema().ClassExistenceChecker().WithClassName(className).Do(ctx)
}

// CreateClass creates a new class.
func (w *weaviateClientWrapper) CreateClass(ctx context.Context, class *models.Class) error {
	return w.client.Schema().ClassCreator().WithClass(class).Do(ctx)
}

// DeleteClass deletes a class.
func (w *weaviateClientWrapper) DeleteClass(ctx context.Context, className string) error {
	return w.client.Schema().ClassDeleter().WithClassName(className).Do(ctx)
}

// GetSchema returns the schema.
func (w *weaviateClientWrapper) GetSchema(ctx context.Context) (*models.Schema, error) {
	dump, err := w.client.Schema().Getter().Do(ctx)
	if err != nil {
		return nil, err
	}
	return &models.Schema{Classes: dump.Classes}, nil
}

// BatchObjects inserts objects in batch.
func (w *weaviateClientWrapper) BatchObjects(ctx context.Context, objects []*models.Object) ([]models.ObjectsGetResponse, error) {
	return w.client.Batch().ObjectsBatcher().WithObjects(objects...).Do(ctx)
}

// DeleteObject deletes an object.
func (w *weaviateClientWrapper) DeleteObject(ctx context.Context, className, id string) error {
	return w.client.Data().Deleter().
		WithClassName(className).
		WithID(id).
		Do(ctx)
}

// GraphQLQuery performs a GraphQL query.
func (w *weaviateClientWrapper) GraphQLQuery(ctx context.Context, className string, fields []graphql.Field, nearVector []float32, limit int, where *filters.WhereBuilder) (*models.GraphQLResponse, error) {
	builder := w.client.GraphQL().Get().
		WithClassName(className).
		WithFields(fields...).
		WithNearVector(w.client.GraphQL().NearVectorArgBuilder().WithVector(nearVector)).
		WithLimit(limit)

	if where != nil {
		builder = builder.WithWhere(where)
	}

	return builder.Do(ctx)
}

// GraphQLHybridQuery performs a hybrid search combining keyword (BM25) and vector search.
func (w *weaviateClientWrapper) GraphQLHybridQuery(ctx context.Context, className string, fields []graphql.Field, query string, vector []float32, alpha float32, limit int, where *filters.WhereBuilder) (*models.GraphQLResponse, error) {
	hybridBuilder := w.client.GraphQL().HybridArgumentBuilder().
		WithQuery(query).
		WithVector(vector).
		WithAlpha(alpha)

	builder := w.client.GraphQL().Get().
		WithClassName(className).
		WithFields(fields...).
		WithHybrid(hybridBuilder).
		WithLimit(limit)

	if where != nil {
		builder = builder.WithWhere(where)
	}

	return builder.Do(ctx)
}

// EnsureClass creates the class if it doesn't exist.
func (s *Store) EnsureClass(ctx context.Context, name string, metric embedding.Metric) error {
	exists, err := s.client.ClassExists(ctx, name)
	if err != nil {
		return fmt.Errorf("weaviate: failed to check class existence: %w", err)
	}

	if exists {
		return nil
	}

	class := &models.Class{
		Class:       name,
		Description: "AgentMesh vector store documents",
		Properties: []*models.Property{
			{
				Name:        fieldContent,
				DataType:    []string{fieldText},
				Description: "Document content",
			},
			{
				Name:        fieldDocID,
				DataType:    []string{fieldText},
				Description: "Original document ID",
			},
			{
				Name:         fieldNamespace,
				DataType:     []string{fieldText},
				Description:  "Exact partition token",
				Tokenization: models.PropertyTokenizationField,
			},
			{
				Name:        fieldTimestamp,
				DataType:    []string{"int"},
				Description: "Creation timestamp",
			},
			{
				Name:        fieldMetadata,
				DataType:    []string{fieldText},
				Description: "JSON-encoded metadata",
			},
		},
		VectorIndexConfig: map[string]any{
			fieldDistance: toWeaviateDistance(metric),
		},
	}

	err = s.client.CreateClass(ctx, class)
	if err != nil {
		return fmt.Errorf("weaviate: failed to create class %q: %w", name, err)
	}

	return nil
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
		return fmt.Errorf("weaviate: insert-only writes: %w", errors.ErrUnsupported)
	}
	scope := remote.Scope(opts.Namespace)
	objects := make([]*models.Object, len(docs))
	now := time.Now()

	for i, doc := range docs {
		docID := doc.ID
		if docID == "" {
			docID = uuid.New().String()
		}

		ts := doc.Timestamp
		if ts.IsZero() {
			ts = now.Add(time.Duration(i) * time.Nanosecond)
		}

		metadata, err := json.Marshal(doc.Metadata)
		if err != nil {
			return fmt.Errorf("weaviate: encode metadata: %w", err)
		}

		properties := map[string]any{
			fieldContent:   doc.Content,
			fieldDocID:     docID,
			fieldNamespace: scope,
			fieldTimestamp: ts.UnixNano(),
			fieldMetadata:  string(metadata),
		}

		objects[i] = &models.Object{
			Class:      s.opts.ClassName,
			ID:         strfmt.UUID(objectID(scope, docID)),
			Properties: properties,
			Vector:     doc.Embedding,
		}
	}

	resp, err := s.client.BatchObjects(ctx, objects)
	if err != nil {
		return fmt.Errorf("weaviate: batch insert failed: %w", err)
	}

	// Check for errors in response
	for i := range resp {
		if resp[i].Result != nil && resp[i].Result.Errors != nil && len(resp[i].Result.Errors.Error) > 0 {
			return fmt.Errorf("weaviate: insert error: %v", resp[i].Result.Errors.Error[0].Message)
		}
	}

	return nil
}

func searchFields(score string, embeddings bool) []graphql.Field {
	extra := []graphql.Field{{Name: score}}
	if embeddings {
		extra = append(extra, graphql.Field{Name: "vector"})
	}
	return []graphql.Field{{Name: fieldContent}, {Name: fieldDocID}, {Name: fieldNamespace}, {Name: fieldTimestamp}, {Name: fieldMetadata}, {Name: "_additional", Fields: extra}}
}

// Search finds documents similar to the query embedding.
func (s *Store) Search(ctx context.Context, queryEmbedding embedding.Vector, opts vectorstore.SearchOptions) ([]vectorstore.Document, error) {
	opts.Normalize()

	fields := searchFields(fieldDistance, opts.IncludeEmbeddings)

	where, err := scopeFilter(opts.Namespace, opts.Filter)
	if err != nil {
		return nil, err
	}

	result, err := s.client.GraphQLQuery(ctx, s.opts.ClassName, fields, queryEmbedding, opts.K, where)
	if err != nil {
		return nil, fmt.Errorf("weaviate: search failed: %w", err)
	}

	if len(result.Errors) > 0 {
		return nil, fmt.Errorf("weaviate: search error: %v", result.Errors[0].Message)
	}

	// Parse results
	return s.parseSearchResults(result, opts)
}

// SearchHybrid combines keyword (BM25) and vector search.
func (s *Store) SearchHybrid(ctx context.Context, query string, queryEmbedding embedding.Vector, opts vectorstore.HybridSearchOptions) ([]vectorstore.Document, error) {
	opts.Normalize()

	fields := searchFields("score", opts.IncludeEmbeddings)

	where, err := scopeFilter(opts.Namespace, opts.Filter)
	if err != nil {
		return nil, err
	}

	result, err := s.client.GraphQLHybridQuery(
		ctx,
		s.opts.ClassName,
		fields,
		query,
		queryEmbedding,
		float32(opts.Alpha),
		opts.K,
		where,
	)
	if err != nil {
		return nil, fmt.Errorf("weaviate: hybrid search failed: %w", err)
	}

	if len(result.Errors) > 0 {
		return nil, fmt.Errorf("weaviate: hybrid search error: %v", result.Errors[0].Message)
	}

	// Parse results
	return s.parseSearchResults(result, opts.SearchOptions)
}

// A scope contains only letters and digits, so the separator is unambiguous.
func objectID(scope, id string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(scope+"."+id)).String()
}

func scopeFilter(namespace string, filter vectorstore.Filter) (*filters.WhereBuilder, error) {
	if len(filter) > 0 {
		return nil, fmt.Errorf("weaviate: metadata filters on JSON text: %w", errors.ErrUnsupported)
	}
	return filters.Where().WithPath([]string{fieldNamespace}).
		WithOperator(filters.Equal).WithValueText(remote.Scope(namespace)), nil
}

// parseSearchResults converts Weaviate GraphQL results to Documents.
func (s *Store) parseSearchResults(result *models.GraphQLResponse, opts vectorstore.SearchOptions) ([]vectorstore.Document, error) {
	data, ok := result.Data["Get"].(map[string]any)
	if !ok {
		return nil, nil
	}

	items, ok := data[s.opts.ClassName].([]any)
	if !ok {
		return nil, nil
	}

	scope := remote.Scope(opts.Namespace)
	results := make([]vectorstore.Document, 0, len(items))

	for _, item := range items {
		props, ok := item.(map[string]any)
		if !ok || props[fieldNamespace] != scope {
			return nil, fmt.Errorf("weaviate: unexpected result namespace")
		}

		doc := vectorstore.Document{}

		// Extract properties
		if content, ok := props[fieldContent].(string); ok {
			doc.Content = content
		}
		if docID, ok := props[fieldDocID].(string); ok {
			doc.ID = docID
		}
		if ts, ok := props[fieldTimestamp].(float64); ok {
			doc.Timestamp = time.Unix(0, int64(ts))
		}
		if metadataJSON, ok := props[fieldMetadata].(string); ok {
			if err := json.Unmarshal([]byte(metadataJSON), &doc.Metadata); err != nil {
				return nil, fmt.Errorf("weaviate: decode metadata: %w", err)
			}
		}

		// Extract additional fields
		if err := s.parseAdditionalFields(props, opts, &doc); err != nil {
			return nil, err
		}

		// Apply min score filter
		if doc.Score < opts.MinScore {
			continue
		}

		results = append(results, doc)
	}

	return results, nil
}

// parseAdditionalFields extracts distance and vector from _additional fields.
func (s *Store) parseAdditionalFields(props map[string]any, opts vectorstore.SearchOptions, doc *vectorstore.Document) error {
	additional, ok := props["_additional"].(map[string]any)
	if !ok {
		return errors.New("weaviate: missing result score")
	}

	switch score := additional["score"].(type) {
	case string:
		value, err := strconv.ParseFloat(score, 64)
		if err != nil {
			return fmt.Errorf("weaviate: invalid result score: %w", err)
		}
		doc.Score = value
	case float64:
		doc.Score = score
	default:
		if distance, ok := additional[fieldDistance].(float64); ok {
			switch s.opts.Metric {
			case embedding.DotProduct:
				doc.Score = -distance
			case embedding.Euclidean:
				doc.Score = 1 / (1 + math.Sqrt(distance))
			default:
				doc.Score = 1 - distance
			}
		}
	}
	if math.IsNaN(doc.Score) || math.IsInf(doc.Score, 0) {
		return errors.New("weaviate: nonfinite score")
	}
	if opts.IncludeEmbeddings {
		if vector, ok := additional["vector"].([]any); ok {
			doc.Embedding = floatconv.ToFloat32FromAny(vector)
		}
	}
	return nil
}

// Delete removes documents by ID.
func (s *Store) Delete(ctx context.Context, ids []string, namespace string) error {
	if len(ids) == 0 {
		return nil
	}

	scope := remote.Scope(namespace)
	for _, id := range ids {
		err := s.client.DeleteObject(ctx, s.opts.ClassName, objectID(scope, id))
		if err != nil {
			return fmt.Errorf("weaviate: failed to delete object %q: %w", id, err)
		}
	}

	return nil
}

// CreateIndex creates a new class (collection).
func (s *Store) CreateIndex(ctx context.Context, name string, _ int, metric embedding.Metric) error {
	return s.EnsureClass(ctx, name, metric)
}

// DeleteIndex removes a class and all its data.
func (s *Store) DeleteIndex(ctx context.Context, name string) error {
	err := s.client.DeleteClass(ctx, name)
	if err != nil {
		return fmt.Errorf("weaviate: failed to delete class %q: %w", name, err)
	}

	return nil
}

// ListIndexes returns all available classes.
func (s *Store) ListIndexes(ctx context.Context) ([]string, error) {
	schema, err := s.client.GetSchema(ctx)
	if err != nil {
		return nil, fmt.Errorf("weaviate: failed to get schema: %w", err)
	}

	names := make([]string, len(schema.Classes))
	for i, class := range schema.Classes {
		names[i] = class.Class
	}

	return names, nil
}

// Close releases resources.
func (s *Store) Close() error {
	// Weaviate client doesn't require explicit closing
	return nil
}

// toWeaviateDistance converts embedding metric to Weaviate distance metric.
func toWeaviateDistance(m embedding.Metric) string {
	switch m {
	case embedding.Cosine:
		return "cosine"
	case embedding.Euclidean:
		return "l2-squared"
	case embedding.DotProduct:
		return "dot"
	default:
		return "cosine"
	}
}
