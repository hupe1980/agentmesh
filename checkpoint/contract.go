package checkpoint

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxRunIDBytes is the portable key size across built-in stores.
const MaxRunIDBytes = 1020

var (
	// ErrInvalidRunID identifies a nonportable storage key.
	ErrInvalidRunID = errors.New("checkpoint: run ID must be valid UTF-8 without NUL and at most 1020 bytes")
	// ErrInvalidSuperstep identifies a negative storage position.
	ErrInvalidSuperstep = errors.New("checkpoint: superstep must be nonnegative")
)

// ValidateRunID rejects keys that a backend could truncate or reinterpret.
func ValidateRunID(id string) error {
	if id == "" {
		return ErrEmptyRunID
	}
	if len(id) > MaxRunIDBytes || strings.IndexByte(id, 0) >= 0 || !utf8.ValidString(id) {
		return ErrInvalidRunID
	}
	return nil
}

// ValidatePosition checks a point read or write before accessing storage.
func ValidatePosition(id string, step int64) error {
	if err := ValidateRunID(id); err != nil {
		return err
	}
	if step < 0 {
		return ErrInvalidSuperstep
	}
	return nil
}

// ValidateIdentity checks the storage key and any consumed review.
func (cp *Checkpoint) ValidateIdentity() error {
	if cp == nil {
		return ErrNilCheckpoint
	}
	if err := ValidatePosition(cp.RunID, cp.Superstep); err != nil {
		return err
	}
	if err := cp.validateWait(); err != nil {
		return err
	}
	return cp.validateStop()
}

func (cp *Checkpoint) validateWait() error {
	if cp.WaitUntil.IsZero() {
		return nil
	}
	_, offset := cp.WaitUntil.Zone()
	if cp.WaitUntil.Year() < 1 || cp.WaitUntil.Year() > 9999 || offset != 0 || cp.HasPendingApprovals() || cp.Stop != nil || cp.Finished || cp.PauseAfter || cp.PauseID != "" || len(cp.AnsweredNodes) > 0 || len(cp.NextNodes) == 0 || !cp.Committed && len(cp.CompletedNodes) != 1 {
		return errors.New("checkpoint: invalid scheduled frontier")
	}
	return nil
}

func requestedAt(cp *Checkpoint) time.Time {
	var first time.Time
	if cp.ApprovalMetadata != nil {
		for _, p := range cp.ApprovalMetadata.PendingApprovals {
			if p != nil && !p.RequestedAt.IsZero() && (first.IsZero() || p.RequestedAt.Before(first)) {
				first = p.RequestedAt
			}
		}
	}
	if first.IsZero() {
		return cp.Timestamp.UTC()
	}
	return first.UTC()
}

// SortPendingApprovals orders current reviews by earliest request, falling
// back to snapshot time, then run ID. Undated reviews follow dated ones.
func SortPendingApprovals(queue []*Checkpoint) {
	slices.SortFunc(queue, func(a, b *Checkpoint) int {
		x, y := requestedAt(a), requestedAt(b)
		if x.IsZero() != y.IsZero() {
			if x.IsZero() {
				return 1
			}
			return -1
		}
		if n := x.Compare(y); n != 0 {
			return n
		}
		return cmp.Compare(a.RunID, b.RunID)
	})
}
