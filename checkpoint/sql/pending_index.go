package sql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
)

var (
	// ErrPendingIndexUnsupported means this dialect has no built-in queue index.
	ErrPendingIndexUnsupported = errors.New("checkpoint/sql: pending index unsupported for dialect")
	// ErrPendingIndexConflict identifies an occupied or incompatible index name.
	ErrPendingIndexConflict = errors.New("checkpoint/sql: conflicting pending index")
)

// EnsurePendingIndex installs an optional partial index for sparse review
// queues on SQLite and PostgreSQL. Run it in a maintenance window. Index
// creation may lock writers, and maintaining it increases write cost.
func (c *Checkpointer) EnsurePendingIndex(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var inspect func(context.Context, *sql.Tx, string, string) (bool, error)
	switch c.dialect.(type) {
	case *SQLiteDialect:
		inspect = sqlitePending
	case *PostgreSQLDialect:
		inspect = postgresPending
	default:
		return ErrPendingIndexUnsupported
	}
	// Construction restricts table names to unquoted ASCII identifiers.
	table := strings.ToLower(c.tableName)
	h := fnv.New64a()
	_, _ = h.Write([]byte(table))
	name := fmt.Sprintf("am_pending_%016x", h.Sum64())
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	present, err := inspect(ctx, tx, table, name)
	if err != nil {
		return err
	}
	if !present {
		// #nosec G202 -- table is validated by NewCheckpointer and name is generated here.
		if _, err = tx.ExecContext(ctx, "CREATE INDEX "+name+" ON "+table+"(run_id,superstep) WHERE pending"); err != nil {
			return err
		}
		present, err = inspect(ctx, tx, table, name)
		if err != nil {
			return err
		}
		if !present {
			return ErrPendingIndexConflict
		}
	}
	return tx.Commit()
}

func sqlitePending(ctx context.Context, tx *sql.Tx, table, name string) (bool, error) {
	var shadow bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_temp_schema WHERE name COLLATE NOCASE IN (?,?))", table, name).Scan(&shadow); err != nil {
		return false, err
	}
	if shadow {
		return false, ErrPendingIndexConflict
	}
	var ddl string
	err := tx.QueryRowContext(ctx, "SELECT coalesce(sql,'') FROM main.sqlite_schema WHERE name=? COLLATE NOCASE", name).Scan(&ddl)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	expected := "CREATE INDEX " + name + " ON " + table + "(run_id,superstep) WHERE pending"
	if !strings.EqualFold(ddl, expected) {
		return false, ErrPendingIndexConflict
	}
	return true, nil
}

func postgresPending(ctx context.Context, tx *sql.Tx, table, name string) (bool, error) {
	// Resolve the target via the same search path as saves. Check the index
	// in that table's namespace, including invalid or unfinished builds.
	const query = `SELECT coalesce(i.indrelid=t.oid AND i.indisvalid AND i.indisready
 AND NOT i.indisunique AND i.indnatts=2 AND i.indnkeyatts=2
 AND pg_get_indexdef(i.indexrelid,1,true)='run_id'
 AND pg_get_indexdef(i.indexrelid,2,true)='superstep'
 AND pg_get_expr(i.indpred,i.indrelid)='pending' AND a.amname='btree',false)
 FROM pg_class t JOIN pg_class x ON x.relnamespace=t.relnamespace AND x.relname=$2
 LEFT JOIN pg_index i ON i.indexrelid=x.oid LEFT JOIN pg_am a ON x.relam=a.oid
 WHERE t.oid=to_regclass($1)`
	var matches bool
	err := tx.QueryRowContext(ctx, query, table, name).Scan(&matches)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !matches {
		return false, ErrPendingIndexConflict
	}
	return true, nil
}
