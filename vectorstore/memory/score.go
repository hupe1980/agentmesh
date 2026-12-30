package memory

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/hupe1980/agentmesh/embedding"
)

// ErrInvalidInput identifies unsupported metrics, invalid coordinates,
// dimension mismatches and non-finite score thresholds.
var ErrInvalidInput = errors.New("vectorstore/memory: invalid input")

func (s *Store) validate(v embedding.Vector) (float64, error) {
	switch s.metric {
	case embedding.Cosine, embedding.Euclidean, embedding.DotProduct:
	default:
		return 0, fmt.Errorf("%w: unsupported metric", ErrInvalidInput)
	}
	if len(v) == 0 {
		return 0, fmt.Errorf("%w: empty vector", ErrInvalidInput)
	}
	// Squaring any finite float32 in float64 avoids overflow and underflow.
	var norm2 float64
	for _, x := range v {
		norm2 += float64(x) * float64(x)
	}
	if math.IsNaN(norm2) || math.IsInf(norm2, 0) {
		return 0, fmt.Errorf("%w: non-finite vector", ErrInvalidInput)
	}
	if norm2 == 0 && s.metric == embedding.Cosine {
		return 0, fmt.Errorf("%w: zero cosine vector", ErrInvalidInput)
	}
	return norm2, nil
}

// score accepts validated vectors of the same width. Widen before subtraction
// and multiplication. Compensate the dot product so cancellation between
// large terms does not discard smaller contributions.
func (s *Store) score(query, doc embedding.Vector, queryNorm2 float64) float64 {
	if s.metric == embedding.Euclidean {
		var d2 float64
		for i, x := range query {
			d := float64(x) - float64(doc[i])
			d2 += d * d
		}
		return 1 / (1 + math.Sqrt(d2))
	}
	var sum, correction, docNorm2 float64
	for i, x := range query {
		y := float64(doc[i])
		docNorm2 += y * y
		term := float64(x) * y
		next := sum + term
		if math.Abs(sum) >= math.Abs(term) {
			correction += (sum - next) + term
		} else {
			correction += (term - next) + sum
		}
		sum = next
	}
	dot := sum + correction
	if s.metric == embedding.DotProduct {
		return dot
	}
	// A compensated dot product can round just below the squared norm.
	// Keep self-matches eligible at MinScore=1 without rounding nearby hits.
	if queryNorm2 == docNorm2 && slices.Equal(query, doc) {
		return 1
	}
	return min(1, max(-1, dot/math.Sqrt(queryNorm2*docNorm2)))
}
