// Package main demonstrates checkpoint encryption for secure state storage.
//
// This example shows:
//   - AES-256-GCM encryption for checkpoints
//   - Key rotation for security
//   - Password-derived encryption keys
package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"log"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
)

// State keys for sensitive data
var (
	creditCardKey = graph.NewKey[string]("credit_card")
	ssnKey        = graph.NewKey[string]("ssn")
	passwordKey   = graph.NewKey[string]("password")
)

func main() {
	ctx := context.Background()

	fmt.Println("=== Checkpoint Encryption Example ===")

	// Example 1: Basic AES-256-GCM Encryption
	fmt.Println("\n1. Basic Encryption with AES-256-GCM")
	basicEncryptionExample(ctx)

	// Example 2: Key Rotation
	fmt.Println("\n2. Key Rotation Example")
	keyRotationExample(ctx)

	// Example 3: Password-Derived Key
	fmt.Println("\n3. Password-Derived Encryption Key")
	passwordBasedExample(ctx)
}

func basicEncryptionExample(ctx context.Context) {
	// Generate a secure 32-byte encryption key
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		log.Fatal(err)
	}

	// Create base checkpointer (in-memory for demo)
	baseCheckpointer := checkpoint.NewInMemoryCheckpointer()

	// Create encryptor
	encryptor, err := checkpoint.NewAES256GCMEncryptor(key)
	if err != nil {
		log.Fatal(err)
	}

	// Wrap with encryption
	encryptedCheckpointer, err := checkpoint.NewEncryptedCheckpointer(baseCheckpointer, encryptor)
	if err != nil {
		log.Fatal(err)
	}

	// Build graph with sensitive data
	g := graph.New(creditCardKey, ssnKey, passwordKey)

	g.Node("secure_node", func(ctx context.Context, scope graph.Scope) (*graph.Command, error) {
		fmt.Println("  Processing sensitive data...")
		return graph.Set(creditCardKey, "4111-1111-1111-1111").
			With(graph.SetValue(ssnKey, "123-45-6789")).
			With(graph.SetValue(passwordKey, "super-secret")).
			End()
	}, graph.END)

	g.Start("secure_node")
	g.WithWorkflow("checkpoint-encryption", 1).WithCheckpointer(encryptedCheckpointer, "encrypted-run-001")

	compiled, err := g.Build()
	if err != nil {
		log.Fatal(err)
	}

	// Run - sensitive data is encrypted when checkpointed
	for _, err := range compiled.Run(ctx, nil) {
		if err != nil {
			log.Fatal(err)
		}
	}

	fmt.Println("  ✓ Sensitive data encrypted in checkpoint")

	// Verify we can load it back
	cp, err := encryptedCheckpointer.Load(ctx, "encrypted-run-001")
	if err != nil {
		log.Fatal(err)
	}

	if cp == nil || len(cp.State) == 0 {
		log.Fatal("missing encrypted state")
	}
}

func keyRotationExample(ctx context.Context) {
	// Old key
	oldKey := make([]byte, 32)
	if _, err := rand.Read(oldKey); err != nil {
		log.Fatal(err)
	}

	// New key for rotation
	newKey := make([]byte, 32)
	if _, err := rand.Read(newKey); err != nil {
		log.Fatal(err)
	}

	fmt.Println("  Key rotation allows updating encryption keys without data loss")

	// Create checkpointer with old key
	baseCheckpointer := checkpoint.NewInMemoryCheckpointer()
	oldEncryptor, err := checkpoint.NewAES256GCMEncryptor(oldKey)
	if err != nil {
		log.Fatal(err)
	}
	encryptedCheckpointer, err := checkpoint.NewEncryptedCheckpointer(baseCheckpointer, oldEncryptor)
	if err != nil {
		log.Fatal(err)
	}

	// Save checkpoint with old key
	cp := &checkpoint.Checkpoint{
		RunID:     "rotation-test",
		Superstep: 1,
		State:     map[string]any{"secret": "my-secret-data"},
	}
	if err := encryptedCheckpointer.Save(ctx, cp); err != nil {
		log.Fatal(err)
	}
	fmt.Println("  Saved checkpoint with old key")

	// Load and re-save with new key
	loaded, err := encryptedCheckpointer.Load(ctx, "rotation-test")
	if err != nil {
		log.Fatal(err)
	}
	newEncryptor, err := checkpoint.NewAES256GCMEncryptor(newKey)
	if err != nil {
		log.Fatal(err)
	}
	newCheckpointer, err := checkpoint.NewEncryptedCheckpointer(baseCheckpointer, newEncryptor)
	if err != nil {
		log.Fatal(err)
	}
	if err := newCheckpointer.Save(ctx, loaded); err != nil {
		log.Fatal(err)
	}

	fmt.Println("  ✓ Key rotated successfully")
}

func passwordBasedExample(ctx context.Context) {
	password := "my-secure-password"
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		log.Fatal(err)
	}

	fmt.Println("  Deriving encryption key from password...")

	// Derive key from password using PBKDF2
	key := checkpoint.DeriveKeyFromPassword(password, salt)

	// Use derived key for encryption
	baseCheckpointer := checkpoint.NewInMemoryCheckpointer()
	encryptor, err := checkpoint.NewAES256GCMEncryptor(key)
	if err != nil {
		log.Fatal(err)
	}
	encryptedCheckpointer, err := checkpoint.NewEncryptedCheckpointer(baseCheckpointer, encryptor)
	if err != nil {
		log.Fatal(err)
	}

	// Save encrypted checkpoint
	cp := &checkpoint.Checkpoint{
		RunID:     "password-derived",
		Superstep: 1,
		State:     map[string]any{"sensitive": "password-protected-data"},
	}
	if err := encryptedCheckpointer.Save(ctx, cp); err != nil {
		log.Fatal(err)
	}

	// Verify decryption works
	loaded, err := encryptedCheckpointer.Load(ctx, "password-derived")
	if err != nil || loaded == nil {
		log.Fatal("failed to restore encrypted record")
	}

	fmt.Println("  ✓ Password-based encryption working")
}
