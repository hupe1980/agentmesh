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

## Select tools for one task

A tracking request might need both order lookup and parcel tracking. The [tool bundle example](https://github.com/hupe1980/agentmesh/tree/v0.3.0/examples/tool_bundles/) chooses one complete group from an authorized catalog before building the agent. Ties prompt for a task. Missing permissions remove a group. Check the current permission again inside the operation.

Run `go run github.com/hupe1980/agentmesh/examples/tool_bundles@v0.3.0`. The example measures JSON bytes. Token counts depend on the model.

## Dispatch a batch

ReAct and supervisor agents accept up to 32 calls and 64 KiB per batch by
default. [Set batch limits](@/docs/agents.md#bound-a-tool-batch) separately
from execution concurrency. When using an executor directly, check the batch
size and permissions in your application first.

Use `tool.Registry` to catch duplicate names and missing definitions.
Give every call a distinct, nonblank ID. Use `{}` for an empty argument
object. The built-in executors check **every call before the first tool runs**.
One bad call rejects the batch with an error and no results.

```go
registry, err := tool.Registry([]tool.Tool{count})
if err != nil {
    return err
}
executor := tool.NewParallelExecutor(registry, tool.WithMaxConcurrency(4))
results, batchErr := executor.Execute(ctx, []tool.Call{
    {ID: "boxes-7", Name: "count", Arguments: `{"boxes":7}`},
    {ID: "boxes-2", Name: "count", Arguments: `{"boxes":2}`},
})
for _, result := range results {
    fmt.Println(result.ToolName, result.Error == nil)
}
return batchErr
```

Arguments must be one UTF-8 JSON object with unique member names at every
level. The executor checks the registered JSON Schema and, for a typed
function, whether Go can decode each field. Keep schemas self-contained.
The validator does not load external files or URLs. Custom JSON decoders
can run during validation and must have no side effects.

Use `tool.NewSequentialExecutor(registry)` when operations depend on one
another. Parallel execution suits independent work. Set a limit explicitly
to bound the number of active calls. Results stay in request order.

## Choose what the model sees

Return a plain UTF-8 string or a small public value such as
``struct { Order string `json:"order"` }``. Agent tool nodes use Go JSON
encoding for other values. Unexported fields and fields tagged `json:"-"`
stay out of ordinary struct encoding. Custom marshalers control their own
output. Keep credentials and internal diagnostics out of every public field.

The default group budget counts 65,536 bytes across result bodies, excluding
call IDs, message framing and request arguments. Set `agent.WithNodeToolResultLimit`
on a direct tool node. The limit applies after serialization. Bound upstream
reads and allocations separately. An encoding error or overflow prevents
the entire group from reaching the model.

Direct tool calls and standalone executors keep typed results. Agent tool
middleware receives serialized success bodies and must preserve receipts.
Continued failures send the fixed text `Tool failed.` to the model. Protect
the original errors visible to application code.

## Handle interrupted work

Check both the batch error and the individual results. By default the first
failure stops queued work and cancels running siblings. Use
`tool.WithContinueOnError(true)` to continue after ordinary errors.
Cancellation and deadlines still stop the batch.

| Check with `errors.Is` | What to do |
| --- | --- |
| `tool.ErrSkipped` | The executor never invoked this call. Check the batch error before scheduling more work. |
| `tool.ErrOutcomeUnknown` | A write might have reached the service. Check the downstream receipt before retrying. |

`middleware.NewTimeoutMiddleware` sets one deadline for the batch and waits
for local cleanup. Pass the supplied context to downstream clients. A tool
that ignores cancellation can delay return indefinitely. An open circuit
returns `middleware.ErrCircuitBreakerOpen` and one skipped result per call.
After the cooldown one batch can test recovery. The circuit reopens on
failure and closes on success.

With `agent.WithToolReview`, middleware must forward the approved calls
unchanged in one invocation. A cache hit, split batch or automatic replay
cannot satisfy the review. The host still controls authorization and any
side effects performed by middleware itself.

A reviewed batch consumes approval before the first send. On
`graph.ErrReconciliationRequired`, [check the receiver](@/docs/checkpointing.md#resolve-a-stopped-batch).
Check `tool.ErrOutcomeUnknown` before `tool.ErrSkipped` when inspecting wrapped
errors. An invoked tool can return an error that itself wraps the skipped marker.

## Run a fixed Docker command

Give `docker.NewTool` a trusted image and an explicit list such as
`docker.WithAllowedCommands([]string{"echo", "ready"})`. A call must
match the complete array `{"command":["echo","ready"]}`. The image
controls how its entrypoint handles these arguments. Review both together.
Keep the daemon and mounts under application control. Use `docker.Runner`
for commands constructed entirely by the host.
[Try the local example](https://github.com/hupe1980/agentmesh/tree/v0.3.0/examples/docker_tool).

## Connect another runtime

- [MCP tools](https://github.com/hupe1980/agentmesh/tree/v0.3.0/examples/mcp_tools/) discover functions on an external server.
  Only the host should choose the executable, environment and credentials.
  `mcp.WithHeaders` establishes one authority for discovery and execution.
  Create a separate toolset for each tenant. A server-declared tool failure
  stops the default executor.
- [WebAssembly](@/docs/wasm-sandboxing.md) runs guest code with explicit bounds.
- [Human review](@/docs/checkpointing.md) pauses a graph before an effect.
