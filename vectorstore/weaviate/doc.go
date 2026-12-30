// Package weaviate stores and searches documents with Weaviate.
//
// Pass a context, host and scheme to [New]. Use [NewFromClient] when the
// application supplies a preconfigured client. Create a fresh collection
// with [Store.EnsureClass] when upgrading from the old unscoped layout.
//
// The adapter includes namespace and document ID in each object UUID and
// uses a field-tokenized agentmeshScope property for dense and hybrid search.
// These are logical partitions within one collection. The application still
// authorizes callers. Metadata round-trips as JSON text. Predicates on that
// text and insert-only writes return [errors.ErrUnsupported].
package weaviate
