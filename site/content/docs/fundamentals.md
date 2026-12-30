+++
title = "Core concepts"
description = "A graph is a set of named Go functions. Each invocation returns a command that carries state updates and routes."
weight = 20
[extra]
group = "Start here"
example = "parallel_tasks"
+++

## Follow one round

Imagine `prepare` sends work to `inventory` and `pricing`.

| Step | Active nodes | Data each can read | Next nodes |
| --- | --- | --- | --- |
| 1 | prepare | Input | inventory, pricing |
| 2 | inventory, pricing | Prepared order | summarize |
| 3 | summarize | Both results | None |

A node that finishes first cannot make its result visible to its sibling.
Both branches select `summarize` in step two, so it runs once in step three.
If they arrive in different steps it can run twice. Use an explicit readiness
check for unequal branch lengths.

## Pick the right data

- Put conversational messages in `scope.Messages()` and return new messages with `graph.Reply`.
- Put workflow values under keys declared in `graph.New`. Read them with `graph.Get`.
- Send partial progress with `scope.Stream`. Only a returned update changes state.
- Keep credentials, clients and database handles in host-owned resources.

## Finish or pause

`graph.END` ends a branch. A run finishes when no active nodes remain. The host can
cancel with a context, stop iteration, or supply a step limit. A configured
interrupt yields a `*graph.InterruptError`. To survive a restart, configure a
checkpointer and a unique run ID before executing.
