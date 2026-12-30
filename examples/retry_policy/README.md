# Retry transient failures

The node fails twice before succeeding. Compare the attempt counter with the final
state. A retry may repeat work done before the error. Make external writes idempotent
and pass a context deadline.

Run from the repository root.

```sh
go run ./examples/retry_policy
```

[Source](main.go) · [Guide](../../site/content/docs/middleware.md)
