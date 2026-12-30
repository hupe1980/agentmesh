+++
title = "Typed tools"
description = "Expose a Go function to a model and keep permission checks inside the host."
weight = 60
[extra]
group = "Build agents"
example = "quickstart"
+++

## Define the contract

A tool has a name, a description and a JSON schema. `tool.NewFuncTool` derives
the schema from the argument type and decodes each JSON call into that type.

```go
type Order struct {
    Boxes int `json:"boxes"`
}

count, err := tool.NewFuncTool("count", "Count items in boxes of six",
    func(_ context.Context, order Order) (int, error) {
        if order.Boxes < 1 || order.Boxes > 100 {
            return 0, errors.New("expected between 1 and 100 boxes")
        }
        return order.Boxes * 6, nil
    })
```

Check the constructor error. Call ``count.Call(ctx, `{"boxes":7}`)`` directly
to test decoding, then pass the tool to `agent.WithTools(count)`.
The Go function owns business validation. Obtain user identity from trusted
host context and verify the requested action before touching external state.

## Dispatch a batch

`tool.NewSequentialExecutor(registry)` is the default choice when ordering
matters. For independent operations use `tool.NewParallelExecutor(registry,
tool.WithMaxConcurrency(4))`. The registry maps tool names to `tool.Tool`.
The parallel executor returns results in call order. Check the batch error
and each `ExecutionResult.Error`, particularly with `WithContinueOnError(true)`.

## Connect another runtime

- [MCP tools](https://github.com/hupe1980/agentmesh/tree/v0.1.0/examples/mcp_tools/) discover functions on an external server.
  Only the host should choose the executable and environment.
- [WebAssembly](@/docs/wasm-sandboxing.md) runs guest code with explicit bounds.
- [Human review](@/docs/checkpointing.md) pauses a graph before an effect.
