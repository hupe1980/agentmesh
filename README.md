# AgentMesh

AgentMesh is a Go library for building AI agents and workflows. Connect models
to typed Go functions, run independent steps in parallel and pause before a
sensitive action. Resume from a saved checkpoint after approval or restart.

[Documentation](https://hupe1980.github.io/agentmesh/docs/) · [Go API](https://pkg.go.dev/github.com/hupe1980/agentmesh) · [Examples](examples/) · [Changelog](CHANGELOG.md) · [Apache 2.0](LICENSE)

## Try a tool call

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

```go
// Package main runs one model turn, one local tool, and a final model turn.
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
)

type Order struct {
	Boxes int `json:"boxes"`
}

func main() {
	count, err := tool.NewFuncTool("count", "Count items in boxes of six",
		func(_ context.Context, order Order) (int, error) {
			return order.Boxes * 6, nil
		})
	if err != nil {
		log.Fatal(err)
	}

	mdl := testutil.NewModelBuilder().
		WithToolCalls(message.ToolCall{ID: "1", Name: "count", Arguments: `{"boxes":7}`}).
		WithResponse("Ship 42 items.").Build()
	workflow, err := agent.NewReAct(mdl, agent.WithTools(count), agent.WithMaxIterations(3))
	if err != nil {
		log.Fatal(err)
	}

	input := []message.Message{message.NewHumanMessageFromText("Pack seven boxes.")}
	for msg, err := range workflow.Run(context.Background(), input) {
		if err != nil {
			log.Fatal(err)
		}
		if !message.HasToolCalls(msg) {
			fmt.Println(msg.String())
		}
	}
}
```

In another Go module, install with `go get github.com/hupe1980/agentmesh/agent@v0.1.0`.
See [basic_agent](examples/basic_agent/) for a provider-backed version. Keep keys in the host environment.

## Choose a starting point

| Goal | Start here | What to watch |
| --- | --- | --- |
| Route work without a model | [Builder](examples/builder_api/) | Declare possible targets and return the actual route |
| Join parallel results | [Parallel tasks](examples/parallel_tasks/) | Siblings read the same snapshot. Node names determine merge order |
| Pause before an effect | [Approval](examples/human_approval/) | Pass the original `PauseID` with each decision. Authorize the reviewer in your host |
| Ask for a missing value | [Human input](examples/human_pause/) | `WithResumeValue` also approves the named pause |
| Reopen a workflow | [SQLite restart test](integration_test/durable_test.go) | Rebuild the graph with identical state keys and node names |
| Recover an external action | [Process exit test](integration_test/process_recovery_test.go) | Compare request attempts with distinct shipments after a crash |
| Validate a final answer | [Structured output](examples/structured_output/) | A response tool must be the only call in its turn |
| Add retrieval | [RAG](examples/basic_rag/) | Keep retrieved text separate from permissions |

## Execution contract

- `Run` and `Resume` return lazy iterators. Range over them or use `graph.Collect`.
  `graph.Last` returns `graph.ErrEmptySequence` on a successful run with no messages.
  Check the error even after receiving partial output.
- One active node runs once per step. A successful step reduces its writes in node-name
  order. Live chunks can interleave. Treat values read from state as immutable.
- A ReAct agent defaults to ten graph steps. Model and tool nodes each count as one.
  Set a context deadline for wall time. Tools must observe cancellation.
- Supervisors attempt each handoff once by default. Give workers that can safely
  repeat an explicit budget with `agent.WithWorkerMaxAttempts(n)`.
- Assign a fresh run ID and one writer per job. Save a separate business key
  and request before calling an external service. If the result is uncertain,
  check the service receipt before retrying. See the [recovery guide](https://hupe1980.github.io/agentmesh/docs/checkpointing/).

## Verify a checkout

```sh
bash tool/wasm/testdata/build.sh
go test -tags=storage -race ./...
go vet -tags=storage ./...
golangci-lint run --build-tags=storage ./...
go test -run '^$' -bench '^BenchmarkGraph_(Build|PrebuiltExecution|ParallelNodes)$' -benchmem ./benchmark_test
```

Build the guest fixtures with Cargo and rustup. SQLite tests use cgo. `just test-storage` checks the same pause and restart on
memory, SQLite, PostgreSQL, MySQL and DynamoDB Local. Docker integration tests
need a running daemon and image access.
Use `go test -short ./...` for a shorter local pass. [Testing guide](https://hupe1980.github.io/agentmesh/docs/testing/).

Preview the [Zola site](site/) with `just site-serve`. Run `just site-check` to validate links and render the production build.
