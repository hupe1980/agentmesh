package checkpoint

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"golang.org/x/crypto/pbkdf2"
)

// Encryptor defines the interface for encryption/decryption operations
type Encryptor interface {
	// Encrypt encrypts plaintext and returns ciphertext
	Encrypt(plaintext []byte) ([]byte, error)

	// Decrypt decrypts ciphertext and returns plaintext
	Decrypt(ciphertext []byte) ([]byte, error)

	// Algorithm returns the algorithm identifier
	Algorithm() string
}

// AES256GCMEncryptor implements AES-256-GCM encryption
type AES256GCMEncryptor struct {
	gcm cipher.AEAD
}

// NewAES256GCMEncryptor creates an AES-256-GCM encryptor
func NewAES256GCMEncryptor(key []byte) (*AES256GCMEncryptor, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("encryption key must be 32 bytes for AES-256, got %d bytes", len(key))
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("failed to create cipher: %w", err)
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("failed to create GCM: %w", err)
	}

	return &AES256GCMEncryptor{gcm: gcm}, nil
}

// Encrypt encrypts plaintext using AES-256-GCM.
// Returns the ciphertext with prepended nonce.
func (e *AES256GCMEncryptor) Encrypt(plaintext []byte) ([]byte, error) {
	// Generate random nonce
	nonce := make([]byte, e.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("failed to generate nonce: %w", err)
	}

	// Encrypt and authenticate
	ciphertext := e.gcm.Seal(nonce, nonce, plaintext, nil)
	return ciphertext, nil
}

// Decrypt decrypts ciphertext using AES-256-GCM.
// Expects the nonce to be prepended to the ciphertext.
func (e *AES256GCMEncryptor) Decrypt(ciphertext []byte) ([]byte, error) {
	nonceSize := e.gcm.NonceSize()
	if len(ciphertext) < nonceSize {
		return nil, ErrCiphertextTooShort
	}

	nonce, ciphertext := ciphertext[:nonceSize], ciphertext[nonceSize:]
	plaintext, err := e.gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, fmt.Errorf("decryption failed: %w", err)
	}

	return plaintext, nil
}

// Algorithm returns the encryption algorithm identifier.
func (e *AES256GCMEncryptor) Algorithm() string {
	return "aes-256-gcm"
}

// Envelope protects a serialized checkpoint and produces storage metadata.
// Implementations must authenticate the payload and reject unprotected input.
type Envelope interface {
	Seal(context.Context, []byte) (map[string]any, error)
	Open(context.Context, map[string]any) ([]byte, error)
}

// EncryptedCheckpointer uses the same validation for single, historical,
// and pending reads. Only the routing fields and pending flag remain public.
type EncryptedCheckpointer struct {
	base     Checkpointer
	envelope Envelope
}

// NewEnvelopeCheckpointer adapts a context-aware protection provider to checkpoint storage.
func NewEnvelopeCheckpointer(base Checkpointer, env Envelope) (*EncryptedCheckpointer, error) {
	if base == nil {
		return nil, fmt.Errorf("checkpoint: base store is required")
	}
	if env == nil {
		return nil, ErrEncryptorRequired
	}
	return &EncryptedCheckpointer{base: base, envelope: env}, nil
}

type localEnvelope struct {
	primary  Encryptor
	previous []Encryptor
}

// NewEncryptedCheckpointer protects snapshots with a local encryptor.
func NewEncryptedCheckpointer(base Checkpointer, encryptor Encryptor) (*EncryptedCheckpointer, error) {
	if encryptor == nil {
		return nil, ErrEncryptorRequired
	}
	return NewEnvelopeCheckpointer(base, localEnvelope{primary: encryptor})
}

func (e localEnvelope) Seal(_ context.Context, data []byte) (map[string]any, error) {
	encrypted, err := e.primary.Encrypt(data)
	if err != nil {
		return nil, err
	}
	return e.metadata(base64.StdEncoding.EncodeToString(encrypted)), nil
}

func (e localEnvelope) Open(_ context.Context, meta map[string]any) ([]byte, error) {
	if meta["encrypted"] != true {
		return nil, ErrMissingPayload
	}
	if algo := meta["algorithm"]; algo != e.primary.Algorithm() {
		return nil, fmt.Errorf("checkpoint encrypted with %v but checkpointer configured for %s", algo, e.primary.Algorithm())
	}
	payload, ok := meta["payload"].(string)
	if !ok {
		return nil, ErrMissingPayload
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, err
	}
	result, err := e.primary.Decrypt(data)
	for _, key := range e.previous {
		if err == nil {
			break
		}
		result, err = key.Decrypt(data)
	}
	return result, err
}

// Save protects the full checkpoint before handing it to the backing store.
func (ec *EncryptedCheckpointer) Save(ctx context.Context, cp *Checkpoint) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := cp.ValidateIdentity(); err != nil {
		return err
	}
	data, err := json.Marshal(cp)
	if err != nil {
		return fmt.Errorf("marshal checkpoint: %w", err)
	}
	meta, err := ec.envelope.Seal(ctx, data)
	if err != nil {
		return fmt.Errorf("encrypt checkpoint: %w", err)
	}
	if meta == nil {
		return ErrMissingPayload
	}
	return ec.base.Save(ctx, ec.wrap(cp, meta))
}
func (ec *EncryptedCheckpointer) wrap(cp *Checkpoint, meta map[string]any) *Checkpoint {
	return &Checkpoint{RunID: cp.RunID, Superstep: cp.Superstep, Timestamp: cp.Timestamp, Metadata: meta, PendingDecision: cp.HasPendingApprovals()}
}

func (ec *EncryptedCheckpointer) decode(ctx context.Context, id string, raw *Checkpoint, err error) (*Checkpoint, error) {
	if err != nil || raw == nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	data, err := ec.envelope.Open(ctx, raw.Metadata)
	if err != nil {
		return nil, fmt.Errorf("decrypt checkpoint: %w", err)
	}
	var cp Checkpoint
	if err = json.Unmarshal(data, &cp); err != nil {
		return nil, fmt.Errorf("decode checkpoint: %w", err)
	}
	if cp.RunID != id || cp.RunID != raw.RunID || cp.Superstep != raw.Superstep || cp.HasPendingApprovals() != raw.PendingDecision {
		return nil, fmt.Errorf("checkpoint envelope does not match stored record")
	}
	return &cp, nil
}

// Load reads the latest snapshot, returning nil for a missing run.
func (ec *EncryptedCheckpointer) Load(ctx context.Context, id string) (*Checkpoint, error) {
	raw, err := ec.base.Load(ctx, id)
	return ec.decode(ctx, id, raw, err)
}

// LoadAtSuperstep reads one saved round.
func (ec *EncryptedCheckpointer) LoadAtSuperstep(ctx context.Context, id string, step int64) (*Checkpoint, error) {
	raw, err := ec.base.LoadAtSuperstep(ctx, id, step)
	if err == nil && raw != nil && raw.Superstep != step {
		return nil, fmt.Errorf("unexpected checkpoint step %d", raw.Superstep)
	}
	return ec.decode(ctx, id, raw, err)
}

// List returns the run history, newest step first.
func (ec *EncryptedCheckpointer) List(ctx context.Context, id string) ([]*Checkpoint, error) {
	records, err := ec.base.List(ctx, id)
	if err != nil {
		return nil, err
	}
	return ec.decodeAll(ctx, id, records)
}

// ListPendingApprovals returns current pauses, excluding superseded steps.
func (ec *EncryptedCheckpointer) ListPendingApprovals(ctx context.Context) ([]*Checkpoint, error) {
	records, err := ec.base.ListPendingApprovals(ctx)
	if err != nil {
		return nil, err
	}
	queue, err := ec.decodeAll(ctx, "", records)
	SortPendingApprovals(queue)
	return queue, err
}

func (ec *EncryptedCheckpointer) decodeAll(ctx context.Context, id string, records []*Checkpoint) ([]*Checkpoint, error) {
	out := make([]*Checkpoint, len(records))
	for i, raw := range records {
		if raw == nil {
			return nil, ErrNilCheckpoint
		}
		expected := id
		if expected == "" {
			expected = raw.RunID
		}
		cp, err := ec.decode(ctx, expected, raw, nil)
		if err != nil {
			return nil, err
		}
		out[i] = cp
	}
	return out, nil
}

// GetApprovalHistory returns recorded decisions in execution order.
func (ec *EncryptedCheckpointer) GetApprovalHistory(ctx context.Context, id string) ([]ApprovalRecord, error) {
	return History(ec.List(ctx, id))
}

// Delete removes the history of one run.
func (ec *EncryptedCheckpointer) Delete(ctx context.Context, id string) error {
	return ec.base.Delete(ctx, id)
}

// DeriveKeyFromPassword derives a 32-byte key from a password
// Use this to generate keys from user-provided passwords
func DeriveKeyFromPassword(password string, salt []byte) []byte {
	if salt == nil {
		salt = []byte("agentmesh-checkpoint-salt") // Default salt
	}
	return pbkdf2.Key([]byte(password), salt, 100000, 32, sha256.New)
}

// MultiKeyCheckpointer writes with the current key and reads older records
// without reloading them for each previous key.
type MultiKeyCheckpointer struct{ *EncryptedCheckpointer }

// NewMultiKeyCheckpointer encrypts with the current key and also accepts older read keys.
func NewMultiKeyCheckpointer(base Checkpointer, currentKey []byte, oldKeys ...[]byte) (*MultiKeyCheckpointer, error) {
	primary, err := NewAES256GCMEncryptor(currentKey)
	if err != nil {
		return nil, ErrInvalidKeySize
	}
	env := localEnvelope{primary: primary}
	for i, raw := range oldKeys {
		key, err := NewAES256GCMEncryptor(raw)
		if err != nil {
			return nil, fmt.Errorf("old key %d: %w", i, err)
		}
		env.previous = append(env.previous, key)
	}
	cp, err := NewEnvelopeCheckpointer(base, env)
	if err != nil {
		return nil, err
	}
	return &MultiKeyCheckpointer{cp}, nil
}

// CheckSize accounts for a local envelope without using the encryption key or
// contacting a remote service. Unknown expansion cannot certify a bounded item.
func (ec *EncryptedCheckpointer) CheckSize(ctx context.Context, cp *Checkpoint) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	base := SizeChecker(ec.base)
	if base == nil {
		return nil
	}
	env, ok := ec.envelope.(localEnvelope)
	if !ok {
		return ErrSizeUnknown
	}
	cipher, ok := env.primary.(*AES256GCMEncryptor)
	if !ok {
		return ErrSizeUnknown
	}
	data, err := json.Marshal(cp)
	if err != nil {
		return ErrSizeUnknown
	}
	size := len(data) + cipher.gcm.NonceSize() + cipher.gcm.Overhead()
	// Every base64 character occupies one unescaped JSON byte.
	return base.CheckSize(ctx, ec.wrap(cp, env.metadata(strings.Repeat("A", base64.StdEncoding.EncodedLen(size)))))
}
func (e localEnvelope) metadata(payload string) map[string]any {
	return map[string]any{"encrypted": true, "algorithm": e.primary.Algorithm(), "payload": payload}
}
