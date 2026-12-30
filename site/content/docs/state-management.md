+++
title = "State management"
description = "A typed key defines a value and a reducer. The same reducer runs during a live commit and when restoring pending writes."
weight = 90
[extra]
group = "Data and state"
example = "parallel_tasks"
+++

## Choose a reducer

| Constructor | Combined value | Good for |
| --- | --- | --- |
| `graph.NewKey[string]("status")` | Last write | One owner of a status |
| `graph.NewListKey[string]("log")` | Appended values | Branch results |
| `graph.NewCounterKey("items")` | Sum of increments | Counting work |
| `graph.NewMapKey[string, int]("stock")` | Merged map | Results keyed by product |

For a minimum, register `graph.WithReducer[int](graph.MinReducer[int]{})`.
Minimum and maximum start with the first observation. An explicitly stored
zero counts as a real observation.

## Write one update

```go
items := graph.NewCounterKey("items")
builder := graph.New(items)
builder.Node("pack", func(_ context.Context, s graph.Scope) (*graph.Command, error) {
    return graph.Set(items, 6).End()
}, graph.END).Start("pack")
```

A second visit adds another six. Read with `graph.Get(s, items)`. Avoid mutating
values retrieved from a scope. A custom reducer must leave previous snapshots
intact, including nested mutable values.

## Restore typed state

Use JSON-compatible types with exported fields. Restore into the same declared
key types. The wire format preserves message kinds and decodes numbers at the
registered key. In untyped message data, restored numbers use `json.Number`.
Call `Int64()` for an integer ID and handle the conversion error. Unknown
keys and incompatible values fail restoration.
Use `WithManagedValues` for runtime resources. Recreate required resources when
resuming, as shown in [managed_values](https://github.com/hupe1980/agentmesh/tree/v0.2.0/examples/managed_values/).
