package embedding

import "context"

// Vector is a dense embedding in float32 coordinates.
type Vector = []float32

// Embedder converts text into vector embeddings for semantic similarity and retrieval.
type Embedder interface {
	// Embed converts a single text into a vector embedding.
	Embed(ctx context.Context, text string) (Vector, error)

	// EmbedBatch returns exactly one vector per text, in input order. Reject
	// the whole batch if any input cannot be embedded.
	// Implementations should optimize this for batch processing when possible.
	EmbedBatch(ctx context.Context, texts []string) ([]Vector, error)

	// Dimensions returns the dimensionality of the embeddings produced by this embedder.
	Dimensions() int
}
