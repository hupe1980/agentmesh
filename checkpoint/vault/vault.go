package vault

import (
	"context"
	"encoding/base64"

	"fmt"

	vault "github.com/hashicorp/vault/api"
	"github.com/hupe1980/agentmesh/checkpoint"
)

// Client is an interface for Vault logical operations, allowing for testing and mocking.
type Client interface {
	Logical() LogicalClient
}

// LogicalClient is an interface for Vault logical backend operations.
type LogicalClient interface {
	WriteWithContext(ctx context.Context, path string, data map[string]interface{}) (*vault.Secret, error)
}

// VaultCheckpointer wraps a base checkpointer with HashiCorp Vault transit encryption.
// Note: The name VaultCheckpointer is intentionally used (despite stuttering) for consistency
// with KMSCheckpointer and to clearly distinguish from the base checkpoint.Checkpointer.
//
//nolint:revive // Intentional naming for API consistency
type VaultCheckpointer struct {
	*checkpoint.EncryptedCheckpointer
	base      checkpoint.Checkpointer
	client    Client
	mountPath string
	keyName   string
}

// Options configures optional parameters for VaultCheckpointer
type Options struct {
	// MountPath is the transit secrets engine mount path (default: "transit")
	MountPath string
}

// Option is a functional option for configuring VaultCheckpointer
type Option func(*Options)

// WithMountPath sets the transit secrets engine mount path
func WithMountPath(mountPath string) Option {
	return func(o *Options) {
		o.MountPath = mountPath
	}
}

// NewVaultCheckpointer creates a new Vault-based checkpointer.
// It wraps an existing checkpointer with Vault transit encryption.
//
// Parameters:
//   - base: The underlying checkpointer to wrap
//   - client: Vault client interface for transit operations
//   - keyName: Name of the transit encryption key in Vault
//   - opts: Optional configuration (e.g., WithMountPath)
//
// Example:
//
//	client, _ := vault.NewClient(vault.DefaultConfig())
//	vc, err := NewVaultCheckpointer(
//	    memoryCheckpointer,
//	    client,
//	    "my-encryption-key",
//	    WithMountPath("transit"),
//	)
func NewVaultCheckpointer(base checkpoint.Checkpointer, client Client, keyName string, opts ...Option) (*VaultCheckpointer, error) {
	if client == nil {
		return nil, ErrClientRequired
	}

	if keyName == "" {
		return nil, ErrKeyNameRequired
	}

	// Apply default options
	options := &Options{
		MountPath: "transit",
	}

	// Apply user options
	for _, opt := range opts {
		opt(options)
	}

	vc := &VaultCheckpointer{
		base:      base,
		client:    client,
		mountPath: options.MountPath,
		keyName:   keyName,
	}
	wrapped, err := checkpoint.NewEnvelopeCheckpointer(base, vc)
	if err != nil {
		return nil, err
	}
	vc.EncryptedCheckpointer = wrapped
	return vc, nil
}

// APIClient adapts the official Vault SDK to Client.
type APIClient struct{ *vault.Client }

// Logical exposes the SDK logical client.
func (c APIClient) Logical() LogicalClient { return c.Client.Logical() }

// Seal uses Vault transit to protect a serialized checkpoint.
func (vc *VaultCheckpointer) Seal(ctx context.Context, data []byte) (map[string]any, error) {
	path := fmt.Sprintf("%s/encrypt/%s", vc.mountPath, vc.keyName)
	secret, err := vc.client.Logical().WriteWithContext(ctx, path, map[string]any{"plaintext": base64.StdEncoding.EncodeToString(data)})
	if err != nil {
		return nil, fmt.Errorf("vault encryption failed: %w", err)
	}
	if secret == nil {
		return nil, ErrMissingCiphertext
	}
	ciphertext, ok := secret.Data["ciphertext"].(string)
	if !ok || ciphertext == "" {
		return nil, ErrMissingCiphertext
	}
	return map[string]any{"encrypted_vault": true, "mount_path": vc.mountPath, "key_name": vc.keyName, "ciphertext": ciphertext}, nil
}

// Open recovers a serialized checkpoint from its protected metadata.
func (vc *VaultCheckpointer) Open(ctx context.Context, meta map[string]any) ([]byte, error) {
	ciphertext, ok := meta["ciphertext"].(string)
	if !ok || meta["encrypted_vault"] != true {
		return nil, ErrMissingCiphertext
	}
	path := fmt.Sprintf("%s/decrypt/%s", vc.mountPath, vc.keyName)
	secret, err := vc.client.Logical().WriteWithContext(ctx, path, map[string]any{"ciphertext": ciphertext})
	if err != nil {
		return nil, fmt.Errorf("vault decryption failed: %w", err)
	}
	if secret == nil {
		return nil, ErrMissingPlaintext
	}
	plaintext, ok := secret.Data["plaintext"].(string)
	if !ok {
		return nil, ErrMissingPlaintext
	}
	data, err := base64.StdEncoding.DecodeString(plaintext)
	if err != nil {
		return nil, fmt.Errorf("failed to decode plaintext: %w", err)
	}
	return data, nil
}
