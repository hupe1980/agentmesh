// Package memory stores conversation history by session.
//
// [NewSimpleMemory] retains a bounded message history in process.
// [NewVectorMemory] supports recent and semantic recall. Its default store
// and the Vecgo adapter both support reading and clearing a whole session.
// Use distinct session IDs and enforce ownership at the application boundary.
// Memory provides context for later turns. Use graph checkpoints for execution
// state and pending reviews.
package memory
