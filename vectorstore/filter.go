package vectorstore

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

// ErrInvalidFilter identifies malformed predicates. Backends can further
// restrict types and operators and must reject unsupported conditions.
var ErrInvalidFilter = errors.New("vectorstore: invalid filter")

// Validate accepts conjunctions of scalar equalities and nonempty membership
// lists. An empty map intentionally matches the whole selected namespace.
func (f Filter) Validate() error {
	for k, v := range f {
		if k == "" || !utf8.ValidString(k) || strings.ContainsRune(k, 0) || !validPredicate(v) {
			return fmt.Errorf("%w for field %q", ErrInvalidFilter, k)
		}
	}
	return nil
}

func validPredicate(v any) bool {
	values, ok := v.([]any)
	if !ok {
		return validScalar(v)
	}
	for _, item := range values {
		if !validScalar(item) {
			return false
		}
	}
	return len(values) > 0
}

func validScalar(v any) bool {
	switch x := v.(type) {
	case string:
		return utf8.ValidString(x)
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	case float32:
		return !math.IsNaN(float64(x)) && !math.IsInf(float64(x), 0)
	case float64:
		return !math.IsNaN(x) && !math.IsInf(x, 0)
	}
	return false
}
