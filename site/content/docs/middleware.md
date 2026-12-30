+++
title = "Middleware"
description = "Add retries, tracing and scoped response caching to a Go agent. Choose where to wrap the run, node, model or tool."
weight = 80
[extra]
group = "Build agents"
example = "middleware"
+++

## Choose a boundary

| Scope | Agent option | Example use |
| --- | --- | --- |
| Whole run | `WithRunMiddleware` | Establish a request trace |
| Node | `WithNodeMiddleware` | Measure step latency |
| Model | `WithModelMiddleware` | Retry a transient provider failure |
| Tool | `WithToolMiddleware` | Authorize or meter an action |

Wrap the iterator itself when measuring a run. Timing just the call to `Run`
measures construction of a lazy iterator.

## Retry before output

Model retry middleware can retry failures before output. Once any response has
been yielded, a later error is terminal. Honor the context during backoff.
Only retry external actions with an explicit idempotency strategy.

## Reuse a completed answer

Run `go run ./examples/middleware` in the current checkout. Two warehouses ask
the same question about returns. North gets Dock 3, South gets Dock 5, and
four requests make two calls to the local model.

Authorize each request **before** lookup. The host chooses who may share an
answer and sets a trusted value in the context. Include a revision that changes
when the policy, model route or underlying data changes. Never use a prompt or
model-proposed identifier as authorization. An empty scope skips caching and
still calls the model.

```go
type scopeKey struct{}

scope := func(ctx context.Context) string {
    value, _ := ctx.Value(scopeKey{}).(string)
    return value
}
cache := middleware.NewCacheMiddleware(128, scope)
calls := middleware.NewTokenCounterMiddleware()
workflow, err := agent.NewReAct(mdl, agent.WithModelMiddleware(cache, calls))
if err != nil {
    return err
}
ctx = context.WithValue(ctx, scopeKey{}, authorizedScope)
answer, err := graph.Last(workflow.Run(ctx, input))
```

Import `github.com/hupe1980/agentmesh/model/middleware`. Here the counter
runs only on misses and requests that bypass the cache. Put middleware that
changes the request before the cache so the key reflects the actual prompt.
Each wrapped executor has its own partition. Within that partition, the scope,
instructions, message roles, order and text must all match.

- Use plain human, system or assistant messages with one text part each.
  Requests with tools, an output schema, metadata or streaming bypass reuse.
- Only a complete, nonblank assistant answer of at most 64 KiB is eligible.
  Previews, failures, truncated output, tool calls, metadata, reasoning and
  log probabilities prevent storage. A hit returns a fresh message with
  `response.Metadata["cache_hit"] == true` and no token usage.
- Capacity counts entries across all partitions. The least recently used
  entry is evicted first. A nonpositive capacity or nil resolver disables
  caching. Entries remain until eviction or `cache.Clear()`. Clearing also
  prevents outstanding misses from refilling the cache with old answers.

Use [similarity search](@/docs/vectorstore.md) to retrieve evidence. Similar
questions can require different answers. For pure tool calculations, put
domain-specific reuse inside the authorized tool body. Every tool request
still goes through [validation and dispatch](@/docs/tools.md#dispatch-a-batch).
