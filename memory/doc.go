// Package memory stores conversation history by session.
//
// [NewSimpleMemory] retains a bounded message history in process.
// [NewVectorMemory] supports recall with embeddings. Use distinct session IDs
// and enforce ownership at the application boundary. Memory is context for
// later turns. Use graph checkpoints for execution state and pending reviews.
package memory
