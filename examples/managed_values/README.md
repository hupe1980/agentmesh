# Supply runtime resources

Compare a static configuration value, a counter and a time value with a cache lifetime.
Only descriptors belong in a checkpoint. Supply required resources again after restart
and keep their values out of state updates, messages and logs.

Run from the repository root.

```sh
go run ./examples/managed_values
```

[Source](main.go) · [Guide](../../site/content/docs/state-management.md)
