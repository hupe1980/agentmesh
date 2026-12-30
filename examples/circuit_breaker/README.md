# Stop repeated calls to a failing tool

The tool fails on purpose. Look for the first open-circuit error and watch the call
counter stop increasing. The cooldown introduces a deliberate wait before another trial.

Run from the repository root.

```sh
go run ./examples/circuit_breaker
```

[Source](main.go) · [Guide](../../site/content/docs/middleware.md)
