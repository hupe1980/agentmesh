+++
title = "Agents"
description = "Start with ReAct, then choose direct routing when your application already knows the next step."
weight = 40
[extra]
group = "Build agents"
example = "quickstart"
+++

## Budget the loop

`agent.NewReAct(mdl, agent.WithTools(count), agent.WithMaxIterations(3))`
allows a model request, one tool node, and a final model request. The default
budget is ten graph steps. One tool node may dispatch several calls. Set separate
limits on individual operations and a deadline on the enclosing context.

## Return a structured answer

Create a schema with `schema.NewOutputSchema` and pass its address to
`agent.WithOutputSchema`. For native output, set a validation policy when local
validation is required. With a tool-capable model lacking native structure, the
agent provides `set_model_response`. Its arguments are validated and become the
final message. A mixed answer and action batch fails before dispatch.

Use `graph.LastStructured[Order](workflow.Run(ctx, input))` to decode the result.
Treat all model-proposed actions as untrusted. Validate business rules in the
tool even when schema validation succeeds.

## Delegate or retrieve

Use [supervisor_agent](https://github.com/hupe1980/agentmesh/tree/v0.1.0/examples/supervisor_agent/) for model-selected workers.
Use [basic_rag](https://github.com/hupe1980/agentmesh/tree/v0.1.0/examples/basic_rag/) when the response needs retrieved
evidence. Give each worker a limited tool set and propagate its caller's deadline.

## Limit worker retries

A handoff makes one attempt by default. For a repeatable worker,
`agent.WithWorkerMaxAttempts(2)` allows the initial call and one retry.
Use `tool.WithMaxAttempts` for a standalone handoff. Cancellation, deadline
errors and interrupts stop the handoff. The model can still request another
handoff. Bind external writes to [business keys](@/docs/checkpointing.md#recover-a-shipment-after-a-process-exit).
