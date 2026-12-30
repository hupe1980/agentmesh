// Package cache stores responses for reuse across related prompts.
//
// [NewMemory] uses embeddings to select similar requests. A similarity score
// cannot establish identical meaning, authorization or freshness. Scope caches
// to a single trust domain and exclude requests whose result depends on
// mutable state. See model/middleware for exact request caching.
package cache
