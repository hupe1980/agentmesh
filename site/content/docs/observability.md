+++
title = "Observability"
description = "Watch graph and node events without coupling workflow functions to a dashboard."
weight = 190
[extra]
group = "Operations"
example = "observability"
+++

## Subscribe to a run

```go
bus := event.NewBus()
bus.Subscribe(event.HandlerFunc(func(_ context.Context, e event.Event) error {
    log.Printf("node=%q duration=%s", e.Node, e.Duration)
    return nil
}), event.EventNodeComplete)
ctx = event.WithBus(ctx, bus)
```

Pass the resulting context to `Run` or `Resume`. The [complete example](https://github.com/hupe1980/agentmesh/blob/v0.3.0/examples/observability/main.go)
subscribes to starts, completions and errors. Keep handlers short. Handle iterator errors separately. They can contain private text.

## Identify a pending review

Use `Event.RunID` to group events and `Event.Attempt` to distinguish executions
within this process. A saved review publishes one `EventInterrupt` with the phase,
pending count and `durable=true`. An interrupt without a store has `durable=false`.
A failed save emits `EventCheckpointError`. The iterator remains the source of the error.

An accepted recovery emits `EventResume`. A stale decision or redisplayed request
leaves the pause in place. A new turn emits `EventGraphStart` with `continuation=true`.
The inspector shows denied, reconciliation required and closed states. It cannot grant approval.
Use `Graph.Inspect` to read the current saved phase for an authorized job.
Before acting, stop the writer and reload the specific review from the store.
A truncated history omits earlier events, so totals cover only the retained portion.

## Diagnose latency

Compare the duration of a slow step with its longest node. A large gap can
include queueing, scheduling, persistence and slow consumers. Compare model and
tool times separately before raising concurrency.

## Protect payloads

Use safe labels for run IDs, models, nodes, tools and state keys. Built-in tool
events and spans omit provider call IDs, arguments and results. Tool and node
failures report `failed`, `canceled`, `deadline_exceeded`, `skipped` or
`outcome_unknown`. Check the original error in Go before deciding whether to retry.

`NewAuditMiddleware` in `tool/middleware` records batch size, receipt and error
counts, elapsed time and a failure category. A `mismatch` means the count,
order, ID or tool name did not match the request. Inspect protected receipts
to identify the affected calls. Keep a separate record of required decisions.

Apply access controls and retention limits to checkpoints, application events,
custom handlers and SDK logs. They can contain prompts, results or raw errors.

## Inspect retained events

The [local inspector](https://github.com/hupe1980/agentmesh/tree/v0.3.0/examples/viz_ui_demo)
listens on `127.0.0.1:8080`. A browser must use the same origin. Authenticate
access before sharing the service. State and errors can include private data.

`viz.Config.EventBufferSize` defaults to 10,000 events per run. Each new event
replaces the oldest one once the buffer fills. This limit counts events. It
does not cap payload size or the number of runs. A host managing an
`EventStore` can call `Clear(runID)` to release a run.

Use `GET /api/runs` for summaries and `GET /api/runs/{runID}` for details.
`GET /api/runs/{runID}/events` accepts comma-separated `types` and `nodes`,
a `search` substring, inclusive RFC3339 `start_time` and `end_time`, `offset`
and `limit`. The total counts matching events before pagination. Timestamp
ties preserve insertion order.

## Run a graph test in the inspector

Register a suite with `POST /api/tests` using a graph ID from `GET /api/graphs`.

```json
{"id":"orders","graph_id":"support","tests":[
  {"name":"delivery","input":{"content":"Has it shipped?"},"expected":{"content":"In transit"}}
]}
```

Send `{}` to `POST /api/tests/orders/run` or use the inspector’s Run Test
button. The response includes pass, failure and error counts. A message
compares as `{"content":"…"}`, a map compares directly and other values
use `result`. Execution errors, pauses and scheduled waits cannot pass.
A waiting job belongs to the host scheduler. Use local fixtures because
running a suite invokes the registered graph and its tools.
