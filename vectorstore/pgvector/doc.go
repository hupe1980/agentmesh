// Package pgvector stores embeddings in PostgreSQL with the vector extension.
//
// Configure [WithDimensions] to create a fresh table when opening the store.
// Each table has one vector dimension and a primary key on (namespace, id).
// [WithTableName] accepts a single identifier in the current schema. A
// namespace is always a bound value. JSONB filters preserve scalar types.
//
// Search is exact by default. Evaluate approximate indexes on representative
// data after loading. [Store.CreateIndex] and [Store.DeleteIndex] manage
// whole tables, including all their namespaces.
package pgvector
