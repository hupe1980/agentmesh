package vault

import "github.com/hupe1980/agentmesh/checkpoint"

var (
	// ErrClientRequired is an alias for checkpoint.ErrVaultClientRequired.
	ErrClientRequired = checkpoint.ErrVaultClientRequired

	// ErrKeyNameRequired is an alias for checkpoint.ErrVaultKeyNameRequired.
	ErrKeyNameRequired = checkpoint.ErrVaultKeyNameRequired

	// ErrMissingCiphertext is an alias for checkpoint.ErrVaultMissingCiphertext.
	ErrMissingCiphertext = checkpoint.ErrVaultMissingCiphertext

	// ErrMissingPlaintext is an alias for checkpoint.ErrVaultMissingPlaintext.
	ErrMissingPlaintext = checkpoint.ErrVaultMissingPlaintext
)
