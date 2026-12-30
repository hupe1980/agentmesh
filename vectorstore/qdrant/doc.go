// Package qdrant stores and searches embeddings in a Qdrant collection.
//
// [NewFromAddr] connects to a gRPC endpoint. Use [New] to provide an existing
// connection and clients. Choose a collection with the same dimensions and
// distance metric as the embedder.
//
// Use a fresh collection. Each logical namespace has a scope marker and
// scoped point IDs. Index agentmeshScope as a keyword for large collections.
// User keys are hex encoded to keep dots and brackets literal. Write string,
// bool, int, int64 or float64 values. Float equality filters and insert-only
// writes are unsupported. The store implements dense search.
package qdrant
