// Package qdrant stores and searches embeddings in a Qdrant collection.
//
// [NewFromAddr] connects to a gRPC endpoint. Use [New] to provide an existing
// connection and clients. Choose a collection with the same dimensions and
// distance metric as the embedder.
package qdrant
