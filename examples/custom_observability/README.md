# Collect application metrics

A custom collector consumes lifecycle events. Inspect the counts and timings at the end
of the run. Aggregate by a small, known set of labels to keep time-series cardinality
bounded.

Run from the repository root.

```sh
go run ./examples/custom_observability
```

[Source](main.go) · [Guide](../../site/content/docs/observability.md)
