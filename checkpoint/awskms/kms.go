package awskms

import (
	"context"
	"crypto/rand"
	"encoding/base64"

	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/hupe1980/agentmesh/checkpoint"
)

// Client is an interface for KMS operations, allowing for testing and mocking.
type Client interface {
	Encrypt(ctx context.Context, params *kms.EncryptInput, optFns ...func(*kms.Options)) (*kms.EncryptOutput, error)
	Decrypt(ctx context.Context, params *kms.DecryptInput, optFns ...func(*kms.Options)) (*kms.DecryptOutput, error)
}

// KMSCheckpointer wraps a base checkpointer with AWS KMS encryption
type KMSCheckpointer struct {
	*checkpoint.EncryptedCheckpointer
	base      checkpoint.Checkpointer
	kmsClient Client
	keyID     string
}

// NewKMSCheckpointer creates a checkpointer that uses AWS KMS for encryption.
// The kmsClient should be created from your AWS configuration, and keyID can be:
//   - Key ID: "12345678-1234-1234-1234-123456789012"
//   - Key ARN: "arn:aws:kms:us-east-1:123456789012:key/..."
//   - Alias: "alias/my-key"
//   - Alias ARN: "arn:aws:kms:us-east-1:123456789012:alias/my-key"
func NewKMSCheckpointer(base checkpoint.Checkpointer, kmsClient Client, keyID string) (*KMSCheckpointer, error) {
	if keyID == "" {
		return nil, ErrKeyIDRequired
	}

	if kmsClient == nil {
		return nil, ErrClientRequired
	}

	kc := &KMSCheckpointer{
		base:      base,
		kmsClient: kmsClient,
		keyID:     keyID,
	}
	wrapped, err := checkpoint.NewEnvelopeCheckpointer(base, kc)
	if err != nil {
		return nil, err
	}
	kc.EncryptedCheckpointer = wrapped
	return kc, nil
}

// Seal wraps a fresh data key with KMS. Snapshot size is independent of
// the KMS Encrypt request limit.
func (kc *KMSCheckpointer) Seal(ctx context.Context, data []byte) (map[string]any, error) {
	key := make([]byte, 32)
	defer clear(key)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	cipher, err := checkpoint.NewAES256GCMEncryptor(key)
	if err != nil {
		return nil, err
	}
	ciphertext, err := cipher.Encrypt(data)
	if err != nil {
		return nil, err
	}
	result, err := kc.kmsClient.Encrypt(ctx, &kms.EncryptInput{KeyId: aws.String(kc.keyID), Plaintext: key})
	if err != nil {
		return nil, fmt.Errorf("kms encryption failed: %w", err)
	}
	if result == nil || len(result.CiphertextBlob) == 0 {
		return nil, ErrMissingPayload
	}
	return map[string]any{"encrypted_kms": true, "key_id": kc.keyID, "payload": base64.StdEncoding.EncodeToString(result.CiphertextBlob), "ciphertext": base64.StdEncoding.EncodeToString(ciphertext)}, nil
}

// Open recovers a serialized checkpoint from its protected metadata.
func (kc *KMSCheckpointer) Open(ctx context.Context, meta map[string]any) ([]byte, error) {
	payload, ok := meta["payload"].(string)
	if !ok || meta["encrypted_kms"] != true {
		return nil, ErrMissingPayload
	}
	wrapped, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to decode encrypted payload: %w", err)
	}
	result, err := kc.kmsClient.Decrypt(ctx, &kms.DecryptInput{KeyId: aws.String(kc.keyID), CiphertextBlob: wrapped})
	if err != nil {
		return nil, fmt.Errorf("kms decryption failed: %w", err)
	}
	if result == nil {
		return nil, ErrMissingPayload
	}
	defer clear(result.Plaintext)
	cipher, err := checkpoint.NewAES256GCMEncryptor(result.Plaintext)
	if err != nil {
		return nil, err
	}
	text, ok := meta["ciphertext"].(string)
	if !ok {
		return nil, ErrMissingPayload
	}
	data, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, err
	}
	return cipher.Decrypt(data)
}
