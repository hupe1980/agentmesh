package qdrant

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/hupe1980/agentmesh/vectorstore/internal/remote"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/internal/safeconv"
	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/qdrant/go-client/qdrant"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

const defaultCollectionInitTimeout = 10 * time.Second

// Ensure Store implements the interfaces.
var (
	_ vectorstore.VectorStore = (*Store)(nil)
	_ vectorstore.Indexer     = (*Store)(nil)
)

// PointsClient defines the interface for Qdrant points operations.
type PointsClient interface {
	Upsert(ctx context.Context, in *qdrant.UpsertPoints, opts ...grpc.CallOption) (*qdrant.PointsOperationResponse, error)
	Query(ctx context.Context, in *qdrant.QueryPoints, opts ...grpc.CallOption) (*qdrant.QueryResponse, error)
	Delete(ctx context.Context, in *qdrant.DeletePoints, opts ...grpc.CallOption) (*qdrant.PointsOperationResponse, error)
}

// CollectionsClient defines the interface for Qdrant collections operations.
type CollectionsClient interface {
	Get(ctx context.Context, in *qdrant.GetCollectionInfoRequest, opts ...grpc.CallOption) (*qdrant.GetCollectionInfoResponse, error)
	Create(ctx context.Context, in *qdrant.CreateCollection, opts ...grpc.CallOption) (*qdrant.CollectionOperationResponse, error)
	Delete(ctx context.Context, in *qdrant.DeleteCollection, opts ...grpc.CallOption) (*qdrant.CollectionOperationResponse, error)
	List(ctx context.Context, in *qdrant.ListCollectionsRequest, opts ...grpc.CallOption) (*qdrant.ListCollectionsResponse, error)
}

// Options configures the Qdrant store.
type Options struct {
	// CollectionName is the default collection to use. Default: "documents"
	CollectionName string

	// Dimensions is the vector dimensionality. Required for auto-creation.
	Dimensions int

	// Metric specifies the distance metric. Default: Cosine
	Metric embedding.Metric

	// AutoCreateCollection creates the collection if it doesn't exist.
	AutoCreateCollection bool

	// GRPCDialOptions are additional options for the gRPC connection.
	GRPCDialOptions []grpc.DialOption
}

// Option configures a Store.
type Option func(*Options)

// WithCollectionName sets the default collection name.
func WithCollectionName(name string) Option {
	return func(o *Options) {
		o.CollectionName = name
	}
}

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

// WithAutoCreateCollection enables automatic collection creation.
func WithAutoCreateCollection(auto bool) Option {
	return func(o *Options) {
		o.AutoCreateCollection = auto
	}
}

// Store is a Qdrant-backed VectorStore implementation.
type Store struct {
	client      PointsClient
	collections CollectionsClient
	conn        *grpc.ClientConn
	opts        Options
}

// New creates a new Qdrant vector store.
// conn is the gRPC connection (may be nil for injected clients).
// pointsClient and collectionsClient are the gRPC clients for Qdrant operations.
// Use qdrant.NewPointsClient(conn) and qdrant.NewCollectionsClient(conn) to create them,
// or pass mock implementations for testing.
func New(conn *grpc.ClientConn, pointsClient PointsClient, collectionsClient CollectionsClient, optFns ...Option) (*Store, error) {
	opts := Options{
		CollectionName:       "documents",
		Metric:               embedding.Cosine,
		AutoCreateCollection: true,
	}
	for _, fn := range optFns {
		fn(&opts)
	}

	store := &Store{
		client:      pointsClient,
		collections: collectionsClient,
		conn:        conn,
		opts:        opts,
	}

	// Auto-create collection if configured
	if opts.AutoCreateCollection && opts.Dimensions > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), defaultCollectionInitTimeout)
		defer cancel()

		if err := store.ensureCollection(ctx, opts.CollectionName, opts.Dimensions, opts.Metric); err != nil {
			return nil, err
		}
	}

	return store, nil
}

// NewFromAddr creates a new Qdrant vector store by connecting to the given address.
// addr should be the gRPC endpoint (e.g., "localhost:6334").
func NewFromAddr(addr string, optFns ...Option) (*Store, error) {
	opts := Options{
		CollectionName:       "documents",
		Metric:               embedding.Cosine,
		AutoCreateCollection: true,
	}
	for _, fn := range optFns {
		fn(&opts)
	}

	dialOpts := opts.GRPCDialOptions
	if len(dialOpts) == 0 {
		dialOpts = []grpc.DialOption{
			grpc.WithTransportCredentials(insecure.NewCredentials()),
		}
	}

	conn, err := grpc.NewClient(addr, dialOpts...)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Qdrant: %w", err)
	}

	store, err := New(conn, qdrant.NewPointsClient(conn), qdrant.NewCollectionsClient(conn), optFns...)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}

	return store, nil
}

// ensureCollection creates a collection if it doesn't exist.
func (s *Store) ensureCollection(ctx context.Context, name string, dims int, metric embedding.Metric) error {
	// Check if collection exists
	_, err := s.collections.Get(ctx, &qdrant.GetCollectionInfoRequest{
		CollectionName: name,
	})
	if err == nil {
		return nil // Collection exists
	}

	if status.Code(err) != codes.NotFound {
		return fmt.Errorf("get collection %q: %w", name, err)
	}
	return s.CreateIndex(ctx, name, dims, metric)
}

func pointID(scope, id string) *qdrant.PointId {
	return qdrant.NewIDUUID(uuid.NewSHA1(uuid.NameSpaceOID, []byte(scope+":"+id)).String())
}

// A literal key such as user.lang must never turn into a nested payload path.
func field(key string) string { return "m_" + hex.EncodeToString([]byte(key)) }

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
		return fmt.Errorf("qdrant insert-only: %w", errors.ErrUnsupported)
	}
	scope := remote.Scope(opts.Namespace)
	points := make([]*qdrant.PointStruct, len(docs))
	now := time.Now()

	for i, doc := range docs {
		// Generate or use provided ID
		docID := doc.ID
		if docID == "" {
			docID = uuid.New().String()
		}

		payload := map[string]*qdrant.Value{
			"_id": qdrant.NewValueString(docID), "content": qdrant.NewValueString(doc.Content), "agentmeshScope": qdrant.NewValueString(scope),
		}
		ts := doc.Timestamp
		if ts.IsZero() {
			ts = now.Add(time.Duration(i) * time.Nanosecond)
		}
		payload["timestamp"] = qdrant.NewValueInt(ts.UnixNano())
		for k, v := range doc.Metadata {
			switch v.(type) {
			case int, int64, float64, bool, string:
				value, err := qdrant.NewValue(v)
				if err != nil {
					return fmt.Errorf("qdrant metadata %q: %w", k, err)
				}
				payload[field(k)] = value
			default:
				return fmt.Errorf("qdrant metadata %q (%T): %w", k, v, errors.ErrUnsupported)
			}
		}
		points[i] = &qdrant.PointStruct{
			Id:      pointID(scope, docID),
			Vectors: qdrant.NewVectors(doc.Embedding...),
			Payload: payload,
		}
	}

	wait := true
	_, err := s.client.Upsert(ctx, &qdrant.UpsertPoints{
		CollectionName: s.opts.CollectionName,
		Points:         points,
		Wait:           &wait,
	})
	if err != nil {
		return fmt.Errorf("failed to upsert points: %w", err)
	}

	return nil
}

// Search finds documents similar to the query embedding.
func (s *Store) Search(ctx context.Context, queryEmbedding embedding.Vector, opts vectorstore.SearchOptions) ([]vectorstore.Document, error) {
	opts.Normalize()
	scope := remote.Scope(opts.Namespace)
	filter, err := buildFilter(scope, opts.Filter)
	if err != nil {
		return nil, err
	}
	limit := safeconv.IntToUint64(opts.K)
	resp, err := s.client.Query(ctx, &qdrant.QueryPoints{
		CollectionName: s.opts.CollectionName,
		Query:          qdrant.NewQueryDense(queryEmbedding),
		Filter:         filter,
		Limit:          &limit,
		WithPayload:    qdrant.NewWithPayload(true),
		WithVectors:    qdrant.NewWithVectors(opts.IncludeEmbeddings),
	})
	if err != nil {
		return nil, fmt.Errorf("search failed: %w", err)
	}
	results := make([]vectorstore.Document, 0, len(resp.Result))
	for _, point := range resp.Result {
		if point.GetPayload()["agentmeshScope"].GetStringValue() != scope || point.GetPayload()["_id"].GetStringValue() == "" {
			return nil, fmt.Errorf("qdrant: invalid document or unexpected namespace")
		}
		doc := extractDocument(point, opts.IncludeEmbeddings)
		if s.opts.Metric == embedding.Euclidean {
			doc.Score = 1 / (1 + doc.Score)
		}
		if doc.Score >= opts.MinScore {
			results = append(results, doc)
		}
	}
	return results, nil
}

// Delete removes documents by ID.
func (s *Store) Delete(ctx context.Context, ids []string, namespace string) error {
	if len(ids) == 0 {
		return nil
	}

	scope := remote.Scope(namespace)
	pointIDs := make([]*qdrant.PointId, len(ids))
	for i, id := range ids {
		pointIDs[i] = pointID(scope, id)
	}

	wait := true
	_, err := s.client.Delete(ctx, &qdrant.DeletePoints{
		CollectionName: s.opts.CollectionName,
		Points:         &qdrant.PointsSelector{PointsSelectorOneOf: &qdrant.PointsSelector_Points{Points: &qdrant.PointsIdsList{Ids: pointIDs}}},
		Wait:           &wait,
	})
	if err != nil {
		return fmt.Errorf("failed to delete points: %w", err)
	}

	return nil
}

// Close releases resources.
func (s *Store) Close() error {
	if s.conn == nil {
		return nil
	}
	return s.conn.Close()
}

// CreateIndex creates a new collection.
func (s *Store) CreateIndex(ctx context.Context, name string, dims int, metric embedding.Metric) error {
	distance := toQdrantDistance(metric)
	_, err := s.collections.Create(ctx, &qdrant.CreateCollection{
		CollectionName: name,
		VectorsConfig: &qdrant.VectorsConfig{
			Config: &qdrant.VectorsConfig_Params{
				Params: &qdrant.VectorParams{
					Size:     safeconv.IntToUint64(dims),
					Distance: distance,
				},
			},
		},
	})
	if err != nil {
		return fmt.Errorf("failed to create collection %q: %w", name, err)
	}
	return nil
}

// DeleteIndex removes a collection and all its data.
func (s *Store) DeleteIndex(ctx context.Context, name string) error {
	_, err := s.collections.Delete(ctx, &qdrant.DeleteCollection{
		CollectionName: name,
	})
	if err != nil {
		return fmt.Errorf("failed to delete collection %q: %w", name, err)
	}
	return nil
}

// ListIndexes returns all available collections.
func (s *Store) ListIndexes(ctx context.Context) ([]string, error) {
	resp, err := s.collections.List(ctx, &qdrant.ListCollectionsRequest{})
	if err != nil {
		return nil, fmt.Errorf("failed to list collections: %w", err)
	}

	names := make([]string, len(resp.Collections))
	for i, c := range resp.Collections {
		names[i] = c.Name
	}
	return names, nil
}

// collectionName returns the collection name, using namespace as suffix if provided.
func extractDocument(point *qdrant.ScoredPoint, includeEmbeddings bool) vectorstore.Document {
	doc := vectorstore.Document{Score: float64(point.Score), ID: point.Payload["_id"].GetStringValue()}
	if v, ok := point.Payload["content"]; ok {
		doc.Content = v.GetStringValue()
	}

	if v, ok := point.Payload["timestamp"]; ok {
		doc.Timestamp = time.Unix(0, v.GetIntegerValue())
	}

	// Extract metadata (exclude internal fields)
	doc.Metadata = make(map[string]any)
	for k, v := range point.Payload {
		if key, ok := strings.CutPrefix(k, "m_"); ok {
			raw, err := hex.DecodeString(key)
			if err == nil {
				doc.Metadata[string(raw)] = fromQdrantValue(v)
			}
		}
	}

	// Extract embedding if requested
	if includeEmbeddings && point.Vectors != nil {
		doc.Embedding = extractEmbedding(point.Vectors)
	}

	return doc
}

// extractEmbedding extracts the vector data from VectorsOutput.
func extractEmbedding(vectors *qdrant.VectorsOutput) []float32 {
	if vectors == nil {
		return nil
	}

	vec := vectors.GetVector()
	if vec == nil {
		return nil
	}

	// Try the new Dense field first
	if dense := vec.GetDense(); dense != nil && len(dense.GetData()) > 0 {
		return dense.GetData()
	}

	// Fall back to deprecated Data field for older Qdrant versions
	//nolint:staticcheck // Support older Qdrant versions
	if len(vec.GetData()) > 0 {
		return vec.GetData()
	}

	return nil
}

// Helper functions

func toQdrantDistance(metric embedding.Metric) qdrant.Distance {
	switch metric {
	case embedding.Euclidean:
		return qdrant.Distance_Euclid
	case embedding.DotProduct:
		return qdrant.Distance_Dot
	default:
		return qdrant.Distance_Cosine
	}
}

func fromQdrantValue(v *qdrant.Value) any {
	switch k := v.Kind.(type) {
	case *qdrant.Value_StringValue:
		return k.StringValue
	case *qdrant.Value_IntegerValue:
		return k.IntegerValue
	case *qdrant.Value_DoubleValue:
		return k.DoubleValue
	case *qdrant.Value_BoolValue:
		return k.BoolValue
	default:
		return nil
	}
}

func buildFilter(scope string, filter vectorstore.Filter) (*qdrant.Filter, error) {
	if err := filter.Validate(); err != nil {
		return nil, err
	}
	must := []*qdrant.Condition{qdrant.NewMatch("agentmeshScope", scope)}
	for key, v := range filter {
		values, ok := v.([]any)
		if !ok {
			values = []any{v}
		}
		name := field(key)
		anyOf := make([]*qdrant.Condition, 0, len(values))
		for _, item := range values {
			switch value := item.(type) {
			case string:
				anyOf = append(anyOf, qdrant.NewMatchKeyword(name, value))
			case int:
				anyOf = append(anyOf, qdrant.NewMatchInt(name, int64(value)))
			case int64:
				anyOf = append(anyOf, qdrant.NewMatchInt(name, value))
			case bool:
				anyOf = append(anyOf, qdrant.NewMatchBool(name, value))
			default:
				return nil, fmt.Errorf("qdrant filter %q (%T): %w", key, item, errors.ErrUnsupported)
			}
		}
		if len(anyOf) == 1 {
			must = append(must, anyOf[0])
		} else {
			must = append(must, qdrant.NewFilterAsCondition(&qdrant.Filter{Should: anyOf}))
		}
	}
	return &qdrant.Filter{Must: must}, nil
}
