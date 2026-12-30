# Compare scheduling policies

This low-level runtime example uses a single worker so dispatch order is visible.
Compare the default order with priorities and resource costs. With concurrent workers, a
scheduler cannot predict which call finishes first.

Run from the repository root.

```sh
go run ./examples/custom_scheduler
```

[Source](main.go) · [Guide](../../site/content/docs/messagebus.md)
