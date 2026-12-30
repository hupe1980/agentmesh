+++
title = "Documentation"
description = "Build a Go agent from a working example. Connect a model, validate tool calls, add retrieval and resume a workflow after approval."
sort_by = "weight"
template = "section.html"
+++

## Run your first Go tool

Use Go 1.26.10 or later. The first run downloads Go modules. The example runs locally without an API key.

```sh
go run github.com/hupe1980/agentmesh/examples/quickstart@v0.3.0
```

```text
42
Ship 42 items.
```

The tool calculates the count. The scripted model supplies the final sentence.

[Read the complete program](@/docs/getting-started.md) or open the [example source](https://github.com/hupe1980/agentmesh/tree/v0.3.0/examples/quickstart/).

## Choose an example

Run these commands from the root of the [v0.3.0 source tree](https://github.com/hupe1980/agentmesh/tree/v0.3.0/).

| I want to | Read | Try |
| --- | --- | --- |
| Call an existing Go function | [Typed tools](@/docs/tools.md) | `go run ./examples/quickstart` |
| Control each branch | [Builder API](@/docs/builder-api.md) | `go run ./examples/parallel_tasks` |
| Check a request before it runs | [Checkpointing](@/docs/checkpointing.md) | `go run ./examples/human_approval` |
| Review a model’s tool calls | [Batch approval](@/docs/checkpointing.md#review-agent-tools) | `go run ./examples/reviewed_tools` |
| Remember a conversation | [Session history](@/docs/memory.md) | `go run ./examples/conversational_agent` |
| Reuse a model answer | [Scoped caching](@/docs/middleware.md) | `go run ./examples/middleware` |
| Search a local index | [Vector stores](@/docs/vectorstore.md) | `go run ./examples/vecgo` |
| Take a value from a reviewer | [Resume with input](@/docs/checkpointing.md) | `go run ./examples/human_pause` |
| Test a failed run | [Testing](@/docs/testing.md) | `go test ./graph -run TestPauseSaveFailure` |

## Review document evidence

[Extract fields with sources](@/docs/field-review.md) in one model call. Compare competing values and translate a result back to its [original source bytes](@/docs/vectorstore.md#index-an-immutable-revision).

## What happens if a step fails?

Active nodes read the previous snapshot. After all succeed, the runtime applies
updates in node-name order. A failure prevents publication of that step's state.
Live chunks and external side effects may already have reached their destinations.
[See how execution works](@/docs/architecture.md).
