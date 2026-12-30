package pgvector

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
)

// Ensure Store implements the interfaces.
var (
	_ vectorstore.VectorStore = (*Store)(nil)
	_ vectorstore.Indexer     = (*Store)(nil)
)

// Pool defines the interface for PostgreSQL pool operations.
type Pool interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
	Close()
}

// Options configures the pgvector store.
type Options struct {
	// TableName is the default table to use. Default: "documents"
	TableName string

	// Dimensions is the vector dimensionality. Required for table creation.
	Dimensions int

	// Metric specifies the distance metric. Default: Cosine
	Metric embedding.Metric

	// AutoCreateTable creates the table if it doesn't exist.
	AutoCreateTable bool
}

// Option configures a Store.
type Option func(*Options)

// WithTableName sets the default table name.
func WithTableName(name string) Option {
	return func(o *Options) {
		o.TableName = name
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

// WithAutoCreateTable enables automatic table creation.
func WithAutoCreateTable(auto bool) Option {
	return func(o *Options) {
		o.AutoCreateTable = auto
	}
}

// Store is a pgvector-backed VectorStore implementation.
type Store struct {
	pool Pool
	opts Options
}

// NewFromPool creates a new pgvector vector store with the provided pool.
func NewFromPool(ctx context.Context, pool Pool, optFns ...Option) (*Store, error) {
	opts := Options{
		TableName:       "documents",
		Metric:          embedding.Cosine,
		AutoCreateTable: true,
	}
	for _, fn := range optFns {
		fn(&opts)
	}

	if err := validateTable(opts.TableName); err != nil {
		return nil, err
	}

	_, err := pool.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS vector")
	if err != nil {
		return nil, fmt.Errorf("failed to enable vector extension: %w", err)
	}

	store := &Store{
		pool: pool,
		opts: opts,
	}

	// Auto-create table if configured
	if opts.AutoCreateTable && opts.Dimensions > 0 {
		if err := store.CreateIndex(ctx, opts.TableName, opts.Dimensions, opts.Metric); err != nil {
			return nil, err
		}
	}

	return store, nil
}

// New creates a new pgvector vector store by connecting to the given connection string.
func New(ctx context.Context, connString string, optFns ...Option) (*Store, error) {
	pool, err := pgxpool.New(ctx, connString)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to PostgreSQL: %w", err)
	}

	store, err := NewFromPool(ctx, pool, optFns...)
	if err != nil {
		pool.Close()
		return nil, err
	}

	return store, nil
}

// PostgreSQL silently truncates long identifiers in a standard build.
func validateTable(name string) error {
	if name == "" || len(name) > 63 || !utf8.ValidString(name) || strings.ContainsRune(name, 0) {
		return fmt.Errorf("pgvector: invalid table name %q", name)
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

	statement := fmt.Sprintf(`INSERT INTO %s (id, content, embedding, metadata, namespace, created_at)
 VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (namespace,id) `, pgx.Identifier{s.opts.TableName}.Sanitize())
	if opts.Upsert {
		statement += `DO UPDATE SET content=EXCLUDED.content, embedding=EXCLUDED.embedding,
 metadata=EXCLUDED.metadata, created_at=EXCLUDED.created_at`
	} else {
		statement += "DO NOTHING"
	}
	batch := &pgx.Batch{}
	now := time.Now()

	for i, doc := range docs {
		id := doc.ID
		if id == "" {
			id = uuid.New().String()
		}

		ts := doc.Timestamp
		if ts.IsZero() {
			ts = now.Add(time.Duration(i) * time.Nanosecond)
		}

		metadataJSON, err := json.Marshal(doc.Metadata)
		if err != nil {
			return fmt.Errorf("failed to marshal metadata: %w", err)
		}

		vec := pgvector.NewVector(doc.Embedding)

		batch.Queue(statement, id, doc.Content, vec, metadataJSON, opts.Namespace, ts)
	}

	results := s.pool.SendBatch(ctx, batch)
	for range docs {
		if _, err := results.Exec(); err != nil {
			_ = results.Close()
			return fmt.Errorf("failed to insert document: %w", err)
		}
	}
	return results.Close()
}

// Search finds documents similar to the query embedding.
func (s *Store) Search(ctx context.Context, queryEmbedding embedding.Vector, opts vectorstore.SearchOptions) ([]vectorstore.Document, error) {
	opts.Normalize()
	if err := opts.Filter.Validate(); err != nil {
		return nil, err
	}
	args := []any{pgvector.NewVector(queryEmbedding), opts.Namespace, opts.K}
	conditions := []string{"namespace = $2"}
	for key, v := range opts.Filter {
		values, ok := v.([]any)
		if !ok {
			values = []any{v}
		}
		raw, err := json.Marshal(values)
		if err != nil {
			return nil, err
		}
		// Compare JSON values directly so the number 7 cannot match the string "7".
		conditions = append(conditions, fmt.Sprintf("metadata -> $%d::text IN (SELECT jsonb_array_elements($%d::jsonb))", len(args)+1, len(args)+2))
		args = append(args, key, string(raw))
	}

	// Build select columns
	selectCols := "id, content, metadata, namespace, created_at"
	if opts.IncludeEmbeddings {
		selectCols = "id, content, embedding, metadata, namespace, created_at"
	}

	query := fmt.Sprintf(`SELECT %s, (embedding %s $1) AS distance
 FROM %s WHERE %s ORDER BY distance, id LIMIT $3`,
		selectCols, metricToOperator(s.opts.Metric), pgx.Identifier{s.opts.TableName}.Sanitize(), strings.Join(conditions, " AND "))

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("search failed: %w", err)
	}
	defer rows.Close()

	results := make([]vectorstore.Document, 0)

	for rows.Next() {
		doc, err := s.scanDocument(rows, opts.IncludeEmbeddings)
		if err != nil {
			return nil, err
		}

		// Filter by min score (convert distance to score)
		score := distanceToScore(doc.Score, s.opts.Metric)
		if score < opts.MinScore {
			continue
		}

		doc.Score = score
		results = append(results, doc)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating results: %w", err)
	}

	return results, nil
}

// scanDocument scans a row into a Document.
func (s *Store) scanDocument(rows pgx.Rows, includeEmbedding bool) (vectorstore.Document, error) {
	var doc vectorstore.Document
	var metadataJSON []byte
	var distance float64
	var namespace string
	var createdAt time.Time

	if includeEmbedding {
		var vec pgvector.Vector
		err := rows.Scan(&doc.ID, &doc.Content, &vec, &metadataJSON, &namespace, &createdAt, &distance)
		if err != nil {
			return doc, fmt.Errorf("failed to scan row: %w", err)
		}
		doc.Embedding = vec.Slice()
	} else {
		err := rows.Scan(&doc.ID, &doc.Content, &metadataJSON, &namespace, &createdAt, &distance)
		if err != nil {
			return doc, fmt.Errorf("failed to scan row: %w", err)
		}
	}

	doc.Timestamp = createdAt
	doc.Score = distance // Will be converted to score later

	if len(metadataJSON) > 0 {
		if err := json.Unmarshal(metadataJSON, &doc.Metadata); err != nil {
			return doc, fmt.Errorf("failed to unmarshal metadata: %w", err)
		}
	}

	return doc, nil
}

// Delete removes documents by ID.
func (s *Store) Delete(ctx context.Context, ids []string, namespace string) error {
	if len(ids) == 0 {
		return nil
	}

	query := fmt.Sprintf("DELETE FROM %s WHERE namespace = $1 AND id = ANY($2::text[])", pgx.Identifier{s.opts.TableName}.Sanitize())
	_, err := s.pool.Exec(ctx, query, namespace, ids)
	if err != nil {
		return fmt.Errorf("failed to delete documents: %w", err)
	}

	return nil
}

// Close releases resources.
func (s *Store) Close() error {
	s.pool.Close()
	return nil
}

// CreateIndex creates an exact-search table. Install an approximate index
// separately after evaluating recall on representative filtered queries.
func (s *Store) CreateIndex(ctx context.Context, name string, dims int, _ embedding.Metric) error {
	if err := validateTable(name); err != nil {
		return err
	}
	if dims <= 0 {
		return fmt.Errorf("pgvector: dimensions must be positive")
	}
	query := fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
   namespace TEXT COLLATE "C" NOT NULL DEFAULT '',
   id TEXT COLLATE "C" NOT NULL,
   content TEXT NOT NULL,
   embedding vector(%d) NOT NULL,
   metadata JSONB,
   created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
   PRIMARY KEY (namespace, id)
 )`, pgx.Identifier{name}.Sanitize(), dims)
	if _, err := s.pool.Exec(ctx, query); err != nil {
		return fmt.Errorf("failed to create table %q: %w", name, err)
	}
	return nil
}

// DeleteIndex removes a table and all its data.
func (s *Store) DeleteIndex(ctx context.Context, name string) error {
	if err := validateTable(name); err != nil {
		return err
	}
	query := fmt.Sprintf("DROP TABLE IF EXISTS %s", pgx.Identifier{name}.Sanitize())
	_, err := s.pool.Exec(ctx, query)
	if err != nil {
		return fmt.Errorf("failed to drop table %q: %w", name, err)
	}
	return nil
}

// ListIndexes returns all tables with vector columns.
func (s *Store) ListIndexes(ctx context.Context) ([]string, error) {
	query := `
		SELECT DISTINCT table_name 
		FROM information_schema.columns 
		WHERE udt_name = 'vector' 
		AND table_schema = current_schema()
	`

	rows, err := s.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("failed to list tables: %w", err)
	}
	defer rows.Close()

	tables := make([]string, 0)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("failed to scan table name: %w", err)
		}
		tables = append(tables, name)
	}

	return tables, rows.Err()
}

func metricToOperator(metric embedding.Metric) string {
	switch metric {
	case embedding.Euclidean:
		return "<->"
	case embedding.DotProduct:
		return "<#>"
	default: // Cosine
		return "<=>"
	}
}

func distanceToScore(distance float64, metric embedding.Metric) float64 {
	switch metric {
	case embedding.Euclidean:
		// L2 distance: smaller is better, convert to 0-1 range
		return 1.0 / (1.0 + distance)
	case embedding.DotProduct:
		// Inner product: pgvector returns negative, negate to get similarity
		return -distance
	default: // Cosine
		// Cosine distance: 0 means identical, 2 means opposite
		return 1.0 - distance
	}
}
