# Compose two child graphs

Validation and transformation run as child graphs. The parent passes its latest message
to each child, appends the child reply and explicitly routes to the next stage. Look for
both completed stages and the enriched result in the final summary.

Run from the repository root.

```sh
go run ./examples/subgraph
```

[Source](main.go) · [Guide](../../site/content/docs/advanced.md)
