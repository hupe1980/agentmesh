package sql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/internal/validate"
)

var (
	// validTableNameRegex allows only alphanumeric characters and underscores.
	// Table names must start with a letter or underscore.
	// Hyphens are NOT allowed as they require quoting in SQL and can cause ambiguity.
	validTableNameRegex = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,62}$`)
)

// sanitizeTableName validates and sanitizes a table name to prevent SQL injection.
// Returns an error if the table name contains invalid characters or is too long.
//
// Security rules:
// - Must start with letter or underscore
// - Can only contain alphanumeric characters and underscores
// - Maximum length of 63 characters (compatible with MySQL/PostgreSQL/SQLite limits)
// - Rejects SQL keywords, special characters, and comment sequences
// - No hyphens (they require quoting and can cause SQL ambiguity)
func sanitizeTableName(name string) (string, error) {
	if err := validate.NotEmpty(name, "table name"); err != nil {
		return "", err
	}

	// PostgreSQL truncates names beyond 63 bytes.
	if len(name) > 63 {
		return "", fmt.Errorf("table name too long (max 63 characters): %s", name)
	}

	// Reject SQL comment sequences (defense-in-depth)
	if strings.Contains(name, "--") || strings.Contains(name, "/*") || strings.Contains(name, "*/") {
		return "", fmt.Errorf("invalid table name: cannot contain SQL comment sequences: %s", name)
	}

	// Validate against allowlist pattern
	if !validTableNameRegex.MatchString(name) {
		return "", fmt.Errorf("invalid table name: must start with letter or underscore and contain only alphanumeric and underscore characters: %s", name)
	}

	// Reject SQL keywords (case-insensitive)
	upperName := strings.ToUpper(name)
	sqlKeywords := []string{
		"SELECT", "INSERT", "UPDATE", "DELETE", "DROP", "CREATE", "ALTER",
		"TABLE", "FROM", "WHERE", "JOIN", "UNION", "ORDER", "GROUP", "HAVING",
	}
	for _, keyword := range sqlKeywords {
		if upperName == keyword {
			return "", fmt.Errorf("table name cannot be SQL keyword: %s", name)
		}
	}

	return name, nil
}

// Checkpointer implements checkpoint.Checkpointer using database/sql.
// It's database-agnostic and works with any SQL driver (SQLite, PostgreSQL, MySQL, MariaDB, etc.)
//
// Security: Table names are validated to prevent SQL injection. User-provided table names
// are sanitized using an allowlist approach that only permits safe characters.
type Checkpointer struct {
	db        *sql.DB
	tableName string
	dialect   Dialect
}

// Dialect defines database-specific SQL syntax variations.
type Dialect interface {
	// CreateTableSQL returns the SQL statement to create the checkpoints table.
	CreateTableSQL(tableName string) string

	// PlaceholderForPosition returns the placeholder syntax for the given position.
	// Examples: "?" for MySQL/SQLite, "$1" for PostgreSQL
	PlaceholderForPosition(position int) string
}

// Option configures Checkpointer.
type Option func(*Checkpointer)

// WithTableName sets a custom table name (default: "checkpoints").
// The table name is validated to prevent SQL injection attacks.
// Returns an error if the table name contains invalid characters.
//
// Valid table names:
// - Must start with a letter or underscore
// - Can contain alphanumeric characters and underscores only
// - Maximum 63 characters
// - Cannot be SQL keywords or contain SQL comment sequences
//
// Example valid names: "checkpoints", "my_checkpoints", "agent_state"
// Example invalid names: "my table", "drop;table", "123start", "my-table"
func WithTableName(name string) Option {
	return func(c *Checkpointer) {
		// Note: Validation happens in NewCheckpointer, but we store the name here
		// This allows the error to be returned during construction
		c.tableName = name
	}
}

// WithDialect sets a custom SQL dialect (default: auto-detected from driver).
func WithDialect(dialect Dialect) Option {
	return func(c *Checkpointer) {
		c.dialect = dialect
	}
}

// NewCheckpointer creates a new SQL-based checkpointer.
// It automatically creates the checkpoints table if it doesn't exist.
//
// Security: Table names are validated to prevent SQL injection. Custom table names
// must contain only alphanumeric characters and underscores.
//
// Example:
//
//	db, _ := sql.Open("sqlite3", "checkpoints.db")
//	checkpointer, err := sql.NewCheckpointer(ctx, db)
//
//	// With custom table name
//	checkpointer, err := sql.NewCheckpointer(ctx, db, sql.WithTableName("my_checkpoints"))
func NewCheckpointer(ctx context.Context, db *sql.DB, opts ...Option) (*Checkpointer, error) {
	if db == nil {
		return nil, ErrDatabaseRequired
	}

	c := &Checkpointer{
		db:        db,
		tableName: "checkpoints",
	}

	for _, opt := range opts {
		opt(c)
	}

	// Validate and sanitize table name to prevent SQL injection
	sanitizedName, err := sanitizeTableName(c.tableName)
	if err != nil {
		return nil, fmt.Errorf("invalid table name: %w", err)
	}
	c.tableName = sanitizedName

	// Auto-detect dialect if not set
	if c.dialect == nil {
		driverName := ""
		if driver := db.Driver(); driver != nil {
			// Try to get driver name (not standardized, but often available)
			driverName = fmt.Sprintf("%T", driver)
		}

		c.dialect = detectDialect(driverName)
	}

	// Create table if not exists
	if err := c.createTable(ctx); err != nil {
		return nil, fmt.Errorf("failed to create checkpoints table: %w", err)
	}

	return c, nil
}

func detectDialect(driverName string) Dialect {
	// Simple heuristic based on driver type name
	driverName = strings.ToLower(driverName)
	switch {
	case strings.Contains(driverName, "pq."), strings.Contains(driverName, "stdlib."), strings.Contains(driverName, "postgres"), strings.Contains(driverName, "pgx"):
		return &PostgreSQLDialect{}
	case strings.Contains(driverName, "mysql"), strings.Contains(driverName, "mariadb"):
		return &MySQLDialect{}
	case strings.Contains(driverName, "sqlite"):
		return &SQLiteDialect{}
	default:
		// Default to SQLite syntax (most compatible)
		return &SQLiteDialect{}
	}
}

func (c *Checkpointer) createTable(ctx context.Context) error {
	createSQL := c.dialect.CreateTableSQL(c.tableName)
	_, err := c.db.ExecContext(ctx, createSQL)
	return err
}

// Save persists a checkpoint to the database.
func (c *Checkpointer) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := cp.ValidateIdentity(); err != nil {
		return err
	}
	data, err := json.Marshal(cp)
	if err != nil {
		return fmt.Errorf("encode checkpoint: %w", err)
	}
	ph := c.dialect.PlaceholderForPosition
	// #nosec G201 -- tableName is allowlisted by NewCheckpointer. Values use bound parameters.
	query := fmt.Sprintf("INSERT INTO %s (run_id,superstep,payload,pending) VALUES (%s,%s,%s,%s)", c.tableName, ph(1), ph(2), ph(3), ph(4))
	pending := cp.HasPendingApprovals()
	args := []any{cp.RunID, cp.Superstep, data, pending}
	if _, ok := c.dialect.(*MySQLDialect); ok {
		query += " ON DUPLICATE KEY UPDATE payload=?,pending=?"
		args = append(args, data, pending)
	} else {
		query += " ON CONFLICT(run_id,superstep) DO UPDATE SET payload=excluded.payload,pending=excluded.pending"
	}
	if _, err = c.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("save checkpoint: %w", err)
	}
	return nil
}

type scanner interface{ Scan(...any) error }

func decodeRow(row scanner, expected string) (*checkpoint.Checkpoint, error) {
	var id string
	var step int64
	var data []byte
	if err := row.Scan(&id, &step, &data); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	var cp checkpoint.Checkpoint
	if err := json.Unmarshal(data, &cp); err != nil {
		return nil, fmt.Errorf("decode checkpoint: %w", err)
	}
	if (expected != "" && expected != id) || cp.RunID != id || cp.Superstep != step {
		return nil, errors.New("checkpoint identity mismatch")
	}
	if err := cp.ValidateIdentity(); err != nil {
		return nil, err
	}
	return &cp, nil
}
func (c *Checkpointer) selectRun() string {
	return "SELECT run_id,superstep,payload FROM " + c.tableName + " WHERE run_id=" + c.dialect.PlaceholderForPosition(1)
}

// Load reads the latest snapshot, returning nil for a missing run.
func (c *Checkpointer) Load(ctx context.Context, id string) (*checkpoint.Checkpoint, error) {
	if err := checkpoint.ValidateRunID(id); err != nil {
		return nil, err
	}
	return decodeRow(c.db.QueryRowContext(ctx, c.selectRun()+" ORDER BY superstep DESC LIMIT 1", id), id)
}

// LoadAtSuperstep reads one saved round.
func (c *Checkpointer) LoadAtSuperstep(ctx context.Context, id string, step int64) (*checkpoint.Checkpoint, error) {
	if err := checkpoint.ValidatePosition(id, step); err != nil {
		return nil, err
	}
	return decodeRow(c.db.QueryRowContext(ctx, c.selectRun()+" AND superstep="+c.dialect.PlaceholderForPosition(2), id, step), id)
}
func (c *Checkpointer) query(ctx context.Context, q string, expected string) ([]*checkpoint.Checkpoint, error) {
	var args []any
	if expected != "" {
		args = append(args, expected)
	}
	rows, err := c.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []*checkpoint.Checkpoint
	for rows.Next() {
		cp, err := decodeRow(rows, expected)
		if err != nil {
			return nil, err
		}
		out = append(out, cp)
	}
	return out, rows.Err()
}

// List returns the run history, newest step first.
func (c *Checkpointer) List(ctx context.Context, id string) ([]*checkpoint.Checkpoint, error) {
	if err := checkpoint.ValidateRunID(id); err != nil {
		return nil, err
	}
	return c.query(ctx, c.selectRun()+" ORDER BY superstep DESC", id)
}

// Delete removes the history of one run.
func (c *Checkpointer) Delete(ctx context.Context, id string) error {
	if err := checkpoint.ValidateRunID(id); err != nil {
		return err
	}
	// #nosec G202 -- only the validated table name and dialect placeholder are interpolated.
	res, err := c.db.ExecContext(ctx, "DELETE FROM "+c.tableName+" WHERE run_id="+c.dialect.PlaceholderForPosition(1), id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return &checkpoint.RunNotFoundError{RunID: id}
	}
	return err
}

// Close closes the underlying database.
func (c *Checkpointer) Close() error { return c.db.Close() }

// ListPendingApprovals returns current pauses, excluding superseded steps.
func (c *Checkpointer) ListPendingApprovals(ctx context.Context) ([]*checkpoint.Checkpoint, error) {
	latest, err := c.query(ctx, fmt.Sprintf("SELECT c.run_id,c.superstep,c.payload FROM %s c WHERE c.pending AND NOT EXISTS (SELECT 1 FROM %s p WHERE p.run_id=c.run_id AND p.superstep>c.superstep)", c.tableName, c.tableName), "")
	if err != nil {
		return nil, err
	}
	pending := latest[:0]
	for _, cp := range latest {
		if cp.HasPendingApprovals() {
			pending = append(pending, cp)
		}
	}
	checkpoint.SortPendingApprovals(pending)
	return pending, nil
}

// GetApprovalHistory returns recorded decisions in execution order.
func (c *Checkpointer) GetApprovalHistory(ctx context.Context, id string) ([]checkpoint.ApprovalRecord, error) {
	return checkpoint.History(c.List(ctx, id))
}
