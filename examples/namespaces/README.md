# Restrict which keys a node can see

The two agents each see their own prefixed keys. A cross-namespace lookup returns a zero
value. The merge step can also access a global key. Use separate storage and application
authorization for tenant isolation.

Run from the repository root.

```sh
go run ./examples/namespaces
```

[Source](main.go) · [Guide](../../site/content/docs/state-management.md)
