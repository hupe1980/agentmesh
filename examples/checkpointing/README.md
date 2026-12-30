# Resume at a saved frontier

Inspect saved rounds, then load a fixture whose next node is `validate`. The workflow
continues from that frontier without repeating `init` or `process`. Each independent job
needs a fresh run ID.

Run from the repository root.

```sh
go run ./examples/checkpointing
```

Use the [SQLite restart test](../../integration_test/durable_test.go) for a durable
example. It closes the database, builds another graph and verifies the continuation and
the review history.

[Source](main.go) · [Guide](../../site/content/docs/checkpointing.md)
