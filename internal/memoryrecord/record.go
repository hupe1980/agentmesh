// Package memoryrecord checks vector-backed conversation records and orders
// them using the original timestamp from the memory writer.
package memoryrecord

import (
	"errors"
	"strings"
	"time"

	"github.com/hupe1980/agentmesh/vectorstore"
)

const (
	// Session is the session marker independent of backend partitioning.
	Session = "_session"
	// Timestamp preserves nanoseconds even when a backend rounds timestamps.
	Timestamp = "_timestamp"
)

// ErrSessionMismatch marks a foreign or missing session.
var ErrSessionMismatch = errors.New("memory: vector result does not belong to this session")

// Validate verifies ownership and restores the original instant before
// ordering or decoding. The caller must pass a local copy of the record.
func Validate(doc *vectorstore.Document, session string) error {
	if doc.Metadata[Session] != session {
		return ErrSessionMismatch
	}
	if doc.ID == "" {
		return errors.New("memory: missing vector record ID")
	}
	stamp, _ := doc.Metadata[Timestamp].(string)
	t, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return errors.New("memory: invalid vector record timestamp")
	}
	doc.Timestamp = t
	return nil
}

// Compare orders oldest first, using ascending ID for tied timestamps.
func Compare(a, b vectorstore.Document) int {
	if n := a.Timestamp.Compare(b.Timestamp); n != 0 {
		return n
	}
	return strings.Compare(a.ID, b.ID)
}

// NewestFirst reverses both instant and ID ordering.
func NewestFirst(a, b vectorstore.Document) int { return Compare(b, a) }
