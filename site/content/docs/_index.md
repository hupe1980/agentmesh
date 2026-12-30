+++
title = "Documentation"
description = "Start a Go workflow, connect a model and add checkpoints. Choose a guide by the task you want to complete."
sort_by = "weight"
template = "section.html"
+++

## Start with a visible result

Use Go 1.26.10 or later. The first run downloads Go modules. The example runs locally without an API key.

```sh
go run github.com/hupe1980/agentmesh/examples/quickstart@v0.1.0
```

```text
42
Ship 42 items.
```

The first line comes from a real Go function. The second comes from a scripted model.
Change the number of boxes in the tool arguments and only the first line changes.
This makes it easy to check whether the tool actually ran. No API key is required.

[Read the complete program](@/docs/getting-started.md) or open the [compiled example](https://github.com/hupe1980/agentmesh/tree/v0.1.0/examples/quickstart/).

## Pick the next step

Run these commands from a checkout of the repository.

| I want to | Read | Try |
| --- | --- | --- |
| Call an existing Go function | [Typed tools](@/docs/tools.md) | `go run ./examples/quickstart` |
| Control each branch | [Builder API](@/docs/builder-api.md) | `go run ./examples/parallel_tasks` |
| Check a request before it runs | [Checkpointing](@/docs/checkpointing.md) | `go run ./examples/human_approval` |
| Take a value from a reviewer | [Resume with input](@/docs/checkpointing.md) | `go run ./examples/human_pause` |
| Test a failed run | [Testing](@/docs/testing.md) | `go test ./graph -run TestPauseSaveFailure` |

## What a step guarantees

Active nodes read the previous snapshot. After all succeed, the runtime applies
updates in node-name order. A failure prevents publication of that step's state.
Live chunks and external side effects may already have reached their destinations.
[See how execution works](@/docs/architecture.md).
