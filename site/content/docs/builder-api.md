+++
title = "Builder API"
description = "Declare Go nodes and routes with graph.New, compile the graph once with Build and iterate over each run."
weight = 30
[extra]
group = "Start here"
example = "builder_api"
+++

For durable graphs, set `WithWorkflow(name, revision)` and
`WithCheckpointer(store, runID)` before `Build`. See
[checkpointing](@/docs/checkpointing.md) for restart and review.

## Build a graph

The following fragment uses `context`, `graph` and `message`. It belongs inside a Go function returning an error.

```go
g, err := graph.New().
    Node("reply", func(_ context.Context, s graph.Scope) (*graph.Command, error) {
        last := graph.LastMessage(s)
        if last == nil {
            return graph.To(graph.END)
        }
        return graph.Reply(message.NewAIMessageFromText(last.String())).End()
    }, graph.END).
    Start("reply").Build()
if err != nil {
    return err
}
_, err = graph.Collect(g.Run(ctx, input))
return err
```

## Understand validation

`Node(name, fn, targets...)` declares possible successors. The command returned by `fn`
selects the actual route. `graph.To("a", "b")` schedules both. `graph.Cmd().With(...).End()`
updates state and ends the branch. A nonempty target list restricts named routes.
A missing destination produces `graph.ErrInvalidTarget`.

`Build` rejects duplicate definitions, missing entry points and unknown interrupt
names. Use `builder.Validate()` to see multiple findings. `graph.WithStrictValidation()`
also rejects cycles and disconnected nodes. Use the default mode for agent loops.

## Process a list concurrently

`graph.NewMapNode` maps a slice in one step. Register both keys with
`graph.New` and declare `report` as the successor of the map node.

```go
boxes := graph.NewKey[[]int]("boxes")
items := graph.NewKey[[]int]("items")
count, err := graph.NewMapNode(boxes, items, "report",
    graph.MapLimits{MaxItems: 64, Concurrency: 4},
    func(_ context.Context, n int) (int, error) { return n * 6, nil })
if err != nil {
    return err
}
```

The node rejects an oversized list before starting workers. It submits one
slice in input order to the output reducer. `NewKey[[]int]` replaces the
previous slice. `NewListKey[int]` appends the batch. Each node has its own
concurrency limit. Workers share immutable inputs and must honor cancellation.

The first observed worker error cancels siblings. The node waits for them,
publishes no partial results and reports the zero-based `graph.MapError.Index`.
Work can repeat before the next checkpoint. Use repeatable operations.
[Run the map example](https://github.com/hupe1980/agentmesh/tree/v0.3.0/examples/map_items).

## Compose a child

`graph.Subgraph(child, inputMapper, outputMapper, "next")` adapts a child graph
to a node. Declare `"next"` in the parent node's target list too. A child has
its own state. The output mapper receives its last message, which can be nil.
[Run the complete chain](https://github.com/hupe1980/agentmesh/blob/v0.3.0/examples/subgraph/main.go).
