// Package vectorstore defines the storage and retrieval boundary for embeddings.
//
// Use [VectorStore] for dense search and [TextSearcher] for hybrid ranking.
// [NewEmbeddingStore] couples an embedder to a store. Keep the same embedder
// and dimensions when indexing and querying.
//
// The host selects an authorized namespace. Use that namespace for every
// add, search and delete. The empty namespace selects a separate partition.
// [Eq], [In] and [And] narrow a search. Check adapter support before relying
// on a filter, insert-only writes or returned embeddings.
//
// Use memory for in-process search, vecgo for an embedded index or pgvector
// with PostgreSQL. Remote adapters include pinecone, qdrant, s3vectors and
// weaviate. Scores and thresholds depend on the configured metric and backend.
package vectorstore
