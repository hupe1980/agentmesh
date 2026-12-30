+++
title = "Architecture"
description = "AgentMesh runs Go nodes in parallel steps. Each node reads the same snapshot. Successful writes merge in node-name order."
weight = 140
[extra]
group = "Runtime"
example = "parallel_tasks"
+++

## From command to snapshot

1. At the start of a step the scheduler receives the active node names. Before
   guards can pause the entire group before any sibling starts.
2. Workers read a shared snapshot. Each node stages a command in its own slot.
   The runtime retains outgoing messages until the workers succeed.
3. At the barrier the graph stages writes and collects unique successors.
   A configured store saves prepared work before an after-guard.
4. The graph commits writes in node-name order and evaluates after-guards.
   The store saves scheduled checkpoints, pauses, exhausted turns and terminal steps.
5. The next group drains its mailboxes. With no remaining nodes the run ends.

## Where ordering stops

The order applies to state and committed replies. It says nothing about network
completion, live chunks, timestamps or model output. Use a separate sequential
step when two effects require ordering. The graph coordinates work within one
process. An external message bus alone supplies no leader election, atomic
multi-service transaction or worker failover.

## Measure your workload

Benchmark construction separately from a prebuilt run. For tiny local tasks,
goroutine overhead can dominate. Increase `graph.WithMaxConcurrency` for independent
operations that spend time waiting on I/O. Compare latency, allocations and
provider limits using realistic input sizes.
