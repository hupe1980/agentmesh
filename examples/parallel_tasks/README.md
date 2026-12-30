# Join parallel results

Independent workers read one snapshot. Their updates appear together at the next
barrier, ordered by node name. Compare the worker print order with the list seen at the
join. The elapsed time includes artificial waits and depends on concurrency.

Run from the repository root.

```sh
go run ./examples/parallel_tasks
```

[Source](main.go) · [Guide](../../site/content/docs/state-management.md)
