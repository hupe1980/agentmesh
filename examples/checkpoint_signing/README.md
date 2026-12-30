# Check snapshot integrity

The in-memory store signs snapshots and verifies them on read. Inspect the final round
and its verification result. Keep the signing key outside the store. A valid signature
alone cannot establish that the reader is authorized or that a record is current.

Run from the repository root.

```sh
go run ./examples/checkpoint_signing
```

[Source](main.go) · [Guide](../../site/content/docs/checkpointing.md)
