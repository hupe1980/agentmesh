// Package awskms protects checkpoint payloads with AWS KMS.
//
// [NewKMSCheckpointer] wraps an existing store. The wrapper encrypts each
// snapshot locally and asks KMS to protect the per-record key. The host
// supplies the KMS client, key identifier, credentials and access policy. Run
// identifiers and step numbers remain visible to the store.
package awskms
