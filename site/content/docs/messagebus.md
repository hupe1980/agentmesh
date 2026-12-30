+++
title = "Message bus"
description = "Use the generic Pregel layer when your algorithm needs explicit messages between vertices."
weight = 150
[extra]
group = "Runtime"
example = "custom_scheduler"
+++

## Send and receive

`VertexContext.Send` stages a delivery for the next superstep. A destination
already active in the current round still receives it next round. The runtime
runs each scheduled destination once, even with multiple incoming messages.
`Runtime.Deliver` seeds the runtime between runs. Concurrent seeding while a
run is active returns an error.

## Bound memory

The in-memory bus creates queues only for active destinations. A full destination
wakes blocked senders when drained or closed. The runtime rejects an oversized
batch when no combiner is configured. A combiner can collapse deliveries under
pressure. Only use one if combining preserves your algorithm's semantics.

## Choose a backend

The [Redis adapter](https://github.com/hupe1980/agentmesh/tree/v0.3.0/pregel/redis/) supplies mailbox operations.
Provide unique namespaces and test failure behavior. A backend can fail after
accepting part of a batch. Cleanup, redelivery and idempotent application
operations remain deployment concerns. For ordinary graph workflows, start
with the local bus.
