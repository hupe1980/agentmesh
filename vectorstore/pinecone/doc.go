// Package pinecone stores and searches embeddings in a Pinecone index.
//
// Pass the client, index connection and index name to [New]. With an unbound
// SDK connection each logical namespace maps to its own Pinecone namespace.
// The physical name is am1 followed by the lowercase hex of the logical name.
// A prebound SDK handle or a custom [IndexConnection] accepts only the empty
// logical namespace and stays on its host-selected physical partition.
//
// Use a fresh index when upgrading from the old unscoped layout. User fields
// have an m_ prefix on the wire. The adapter checks the agentmeshScope marker
// and rejects insert-only writes and boolean membership filters. Use strings
// for integer identifiers larger than 53 bits.
//
// Hybrid search requires [WithSparseEncoder] and a dot-product index configured
// with [WithMetric]. Set both before writing. Query weights apply to copies
// of the dense and sparse values. Euclidean scores use 1/(1+reported distance).
package pinecone
