# Inspect past state

Compare the counter and status saved at different steps of the same run. Reading an
earlier snapshot leaves the current run unchanged. Restoring application state cannot
undo an external operation.

Run from the repository root.

```sh
go run ./examples/time_travel
```

[Source](main.go) · [Guide](../../site/content/docs/checkpointing.md)
