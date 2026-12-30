// Package embedding converts text to dense vectors and compares them by
// cosine similarity, dot product or Euclidean distance.
//
// Use [NewSimpleEmbedder] for repeatable storage tests. For semantic
// retrieval, use the same trained model for documents and queries. The
// embedding/openai adapter implements [Embedder]. Match the index size to
// the embedder's dimension before writing records.
package embedding
