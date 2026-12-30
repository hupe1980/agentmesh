+++
title = "Builder API"
description = "Build once, check construction errors, then consume a run iterator for each input."
weight = 30
[extra]
group = "Start here"
example = "builder_api"
+++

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

## Compose a child

`graph.Subgraph(child, inputMapper, outputMapper, "next")` adapts a child graph
to a node. Declare `"next"` in the parent node's target list too. A child has
its own state. The output mapper receives its last message, which can be nil.
[Run the complete chain](https://github.com/hupe1980/agentmesh/blob/v0.1.0/examples/subgraph/main.go).
