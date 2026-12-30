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

Pass the resulting context to `Run` or `Resume`. The [complete example](https://github.com/hupe1980/agentmesh/blob/v0.1.0/examples/observability/main.go)
subscribes to starts, completions and errors. Keep handlers short. Record the
iterator error even if you also process events.

## Diagnose latency

Compare the duration of a slow step with its longest node. A large gap can
include queueing, scheduling, persistence and slow consumers. Compare model and
tool times separately before raising concurrency.

## Protect payloads

State updates and errors can contain private text. Export only approved fields,
bound label cardinality and apply your retention policy. Events help explain
execution. Use a checkpointer for restart state and a dedicated audit log for
required decisions.

## Inspect retained events

The [local inspector](https://github.com/hupe1980/agentmesh/tree/v0.1.0/examples/viz_ui_demo)
listens on `127.0.0.1:8080`. A browser must use the same origin. Authenticate
access before sharing the service. State and errors can include private data.

`viz.Config.EventBufferSize` defaults to 10,000 events per run. Each new event
replaces the oldest one once the buffer fills. This limit counts events. It
does not cap payload size or the number of runs. A host managing an
`EventStore` can call `Clear(runID)` to release a run.

`GET /api/runs/{runID}/events` accepts comma-separated `types` and `nodes`,
a `search` substring, inclusive RFC3339 `start_time` and `end_time`, `offset`
and `limit`. The total counts matching events before pagination. Timestamp
ties preserve insertion order.
