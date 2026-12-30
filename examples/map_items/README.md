# Process items concurrently

Convert box counts to item counts with at most four workers. Each input position has its own output, including duplicate counts.

```sh
go run ./examples/map_items
```

The program prints `[42 12 42]` for boxes `[7 2 7]`. The graph submits one ordered slice. Work can repeat before a checkpoint, so keep each callback safe to repeat.

[Source](main.go) · [Guide](../../site/content/docs/builder-api.md#process-a-list-concurrently)
