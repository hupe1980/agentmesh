package embedding

import (
	"context"
	"hash/fnv"
	"math"
	"math/rand/v2"
)

// SimpleEmbedder hashes text into deterministic vectors for tests.
// Scores do not measure semantic similarity. Empty text yields a zero vector.
type SimpleEmbedder struct {
	dimensions int
}

// NewSimpleEmbedder creates a new simple embedder with the specified dimensions.
func NewSimpleEmbedder(dimensions int) *SimpleEmbedder {
	if dimensions <= 0 {
		dimensions = 128 // Default dimension
	}
	return &SimpleEmbedder{
		dimensions: dimensions,
	}
}

// Embed generates a deterministic embedding based on text content.
func (se *SimpleEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	v := make([]float32, se.dimensions)
	if text == "" {
		return v, nil
	}
	// Hash once. Appending a byte per dimension gave nearly collinear
	// results and repeated the same coordinates after dimension 256.
	h := fnv.New64a()
	_, _ = h.Write([]byte(text))
	rng := rand.New(rand.NewPCG(h.Sum64(), 1))
	for i := range v {
		v[i] = rng.Float32()
	}
	return normalizeSimple(v), nil
}

// EmbedBatch generates embeddings for multiple texts.
func (se *SimpleEmbedder) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	result := make([][]float32, len(texts))
	for i, text := range texts {
		embedding, err := se.Embed(ctx, text)
		if err != nil {
			return nil, err
		}
		result[i] = embedding
	}
	return result, nil
}

// Dimensions returns the dimensionality of embeddings.
func (se *SimpleEmbedder) Dimensions() int {
	return se.dimensions
}

// normalizeSimple converts a vector to unit length.
func normalizeSimple(vec []float32) []float32 {
	var sum float32
	for _, v := range vec {
		sum += v * v
	}

	if sum == 0 {
		return vec
	}

	norm := float32(math.Sqrt(float64(sum)))

	for i, v := range vec {
		vec[i] = v / norm
	}
	return vec
}
