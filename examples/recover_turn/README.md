# Repair a missing conversation turn

A simulated shipment finishes before the conversation store fails. An independent ledger proves the turn is absent. Only the memory append is retried.

```sh
go run ./examples/recover_turn
```

Expect `Shipments 1, memory write attempts 2`. Run `go test ./examples/recover_turn` for the matching, conflicting and uncertain cases. A recent-history window cannot prove absence.

[Source](main.go) · [Guide](../../site/content/docs/memory.md#recover-an-unconfirmed-turn)
