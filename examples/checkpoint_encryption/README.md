# Protect stored state

Follow a local round trip, rewriting a record under a new key and deriving a key with a
random salt. The example password and temporary keys are for demonstration. Keep real
key material separate from the store and retain the salt needed to reopen data.

Run from the repository root.

```sh
go run ./examples/checkpoint_encryption
```

The encrypted wrapper rejects plaintext. The store can still see run IDs, steps and
whether a review is pending. Rewriting one sample record illustrates the operation on
that record only.

[Source](main.go) · [Guide](../../site/content/docs/checkpointing.md)
