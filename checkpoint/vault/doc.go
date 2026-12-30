// Package vault protects stored snapshots using Vault Transit.
//
// [NewVaultCheckpointer] accepts a store, an authenticated client and a
// Transit key name. Configure authorization and token renewal on the client. A
// failed encryption or decryption operation returns an error to the caller.
package vault
