package sql

import "fmt"

// SQLiteDialect provides SQLite-specific SQL syntax.
type SQLiteDialect struct{}

// CreateTableSQL generates the CREATE TABLE statement for SQLite.
// The payload contains the full versioned snapshot.
//
// Security: Table name should be pre-validated by NewCheckpointer's sanitizeTableName().
// This method assumes the table name is already safe.
func (d *SQLiteDialect) CreateTableSQL(tableName string) string {
	// Defense-in-depth: Panic if somehow an invalid table name slips through
	// This should never happen in production if NewCheckpointer validation is working
	if _, err := sanitizeTableName(tableName); err != nil {
		panic(fmt.Sprintf("SECURITY: Invalid table name passed to CreateTableSQL: %v", err))
	}

	return fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS %s (
            run_id TEXT NOT NULL, superstep INTEGER NOT NULL, payload BLOB NOT NULL, pending BOOLEAN NOT NULL, PRIMARY KEY(run_id,superstep)
        )`, tableName)
}

// PlaceholderForPosition returns the SQL placeholder for SQLite.
func (d *SQLiteDialect) PlaceholderForPosition(position int) string {
	return "?"
}

// PostgreSQLDialect provides PostgreSQL-specific SQL syntax.
type PostgreSQLDialect struct{}

// CreateTableSQL generates the CREATE TABLE statement for PostgreSQL.
// The payload contains the full versioned snapshot.
//
// Security: Table name should be pre-validated by NewCheckpointer's sanitizeTableName().
// This method assumes the table name is already safe.
func (d *PostgreSQLDialect) CreateTableSQL(tableName string) string {
	// Defense-in-depth: Panic if somehow an invalid table name slips through
	if _, err := sanitizeTableName(tableName); err != nil {
		panic(fmt.Sprintf("SECURITY: Invalid table name passed to CreateTableSQL: %v", err))
	}

	return fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS %s (
            run_id TEXT COLLATE "C" NOT NULL, superstep BIGINT NOT NULL, payload BYTEA NOT NULL, pending BOOLEAN NOT NULL, PRIMARY KEY(run_id,superstep)
        )`, tableName)
}

// PlaceholderForPosition returns the SQL placeholder for PostgreSQL.
func (d *PostgreSQLDialect) PlaceholderForPosition(position int) string {
	return fmt.Sprintf("$%d", position)
}

// MySQLDialect provides MySQL/MariaDB-specific SQL syntax.
type MySQLDialect struct{}

// CreateTableSQL generates the CREATE TABLE statement for MySQL.
// The payload contains the full versioned snapshot.
//
// Security: Table name should be pre-validated by NewCheckpointer's sanitizeTableName().
// This method assumes the table name is already safe.
func (d *MySQLDialect) CreateTableSQL(tableName string) string {
	// Defense-in-depth: Panic if somehow an invalid table name slips through
	if _, err := sanitizeTableName(tableName); err != nil {
		panic(fmt.Sprintf("SECURITY: Invalid table name passed to CreateTableSQL: %v", err))
	}

	return fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS %s (
            run_id VARBINARY(1020) NOT NULL, superstep BIGINT NOT NULL, payload LONGBLOB NOT NULL, pending BOOLEAN NOT NULL, PRIMARY KEY(run_id,superstep)
        )`, tableName)
}

// PlaceholderForPosition returns the SQL placeholder for MySQL.
func (d *MySQLDialect) PlaceholderForPosition(position int) string {
	return "?"
}
