# Accumulate a transcript

A list key named `transcript` collects four lines across several nodes. The example uses
its own string list alongside the graph’s built-in messages. A long-running workflow
needs an explicit retention policy.

Run from the repository root.

```sh
go run ./examples/message_retention
```

[Source](main.go) · [Guide](../../site/content/docs/memory.md)
