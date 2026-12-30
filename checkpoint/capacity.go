package checkpoint

import (
	"context"
	"errors"
)

var (
	// ErrTooLarge reports a local size refusal before a storage request.
	ErrTooLarge = errors.New("checkpoint: item exceeds storage limit")
	// ErrSizeUnknown indicates a bounded store behind an opaque encoding.
	ErrSizeUnknown = errors.New("checkpoint: cannot bound encoded item size")
)

// SizedStore is an optional local admission check for size-limited stores.
// CheckSize must not write, contact a service or mutate the candidate.
// It must include any encoding or envelope overhead in the stored item.
type SizedStore interface {
	CheckSize(context.Context, *Checkpoint) error
}

// SizeChecker returns nil for unbounded stores, including wrapped ones.
func SizeChecker(store Checkpointer) SizedStore {
	s, _ := store.(SizedStore)
	switch wrapped := store.(type) {
	case *EncryptedCheckpointer:
		if SizeChecker(wrapped.base) == nil {
			return nil
		}
	case *MultiKeyCheckpointer:
		return SizeChecker(wrapped.EncryptedCheckpointer)
	}
	return s
}
