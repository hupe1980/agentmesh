// Package sql persists graph checkpoints through database/sql.
//
// Pass an open database to [NewSQLiteCheckpointer],
// [NewPostgreSQLCheckpointer] or [NewMySQLCheckpointer]. The application
// registers the driver and closes the database. Start with a fresh table. Each
// (run_id, superstep) row holds a versioned snapshot and a later write can
// replace that step, including when a pause is resolved.
//
// Serialize writers per run. A single upsert cannot prevent competing workers
// from performing the same external action.
package sql
