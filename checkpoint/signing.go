package checkpoint

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
)

var (
	// ErrInvalidSignature indicates the checkpoint signature verification failed.
	// This could mean the checkpoint was tampered with or signed with a different key.
	ErrInvalidSignature = errors.New("checkpoint: invalid signature")

	// ErrSigningKeyRequired indicates signing was expected but no key was provided.
	ErrSigningKeyRequired = errors.New("checkpoint: signing key required but not configured")

	// ErrEmptySigningKey indicates an empty signing key was provided.
	ErrEmptySigningKey = errors.New("checkpoint: signing key cannot be empty")
)

// SignCheckpoint generates an HMAC-SHA256 signature for a checkpoint using the provided key.
// The signature covers all critical checkpoint fields to detect any tampering.
//
// The same versioned encoding is used by persistence and signing.
func SignCheckpoint(cp *Checkpoint, key []byte) ([]byte, error) {
	if cp == nil {
		return nil, errors.New("checkpoint is nil")
	}

	if key == nil {
		return nil, ErrSigningKeyRequired
	}

	if len(key) == 0 {
		return nil, ErrEmptySigningKey
	}

	if cp.Superstep < 0 {
		return nil, fmt.Errorf("invalid negative superstep: %d", cp.Superstep)
	}
	unsigned := *cp
	unsigned.Signature = nil
	data, err := json.Marshal(unsigned)
	if err != nil {
		return nil, err
	}
	h := hmac.New(sha256.New, key)
	h.Write([]byte("agentmesh/checkpoint/v1\x00"))
	h.Write(data)
	return h.Sum(nil), nil
}

// VerifyCheckpoint verifies the complete serialized snapshot.
func VerifyCheckpoint(cp *Checkpoint, key []byte) error {
	if cp == nil {
		return errors.New("checkpoint is nil")
	}

	if key == nil {
		return ErrSigningKeyRequired
	}

	if len(key) == 0 {
		return ErrEmptySigningKey
	}

	if len(cp.Signature) == 0 {
		return ErrInvalidSignature
	}

	// Compute expected signature
	expectedSig, err := SignCheckpoint(cp, key)
	if err != nil {
		return fmt.Errorf("failed to compute signature: %w", err)
	}

	// Constant-time comparison to prevent timing attacks
	if !hmac.Equal(cp.Signature, expectedSig) {
		return ErrInvalidSignature
	}

	return nil
}
