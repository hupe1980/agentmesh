# AgentMesh

AgentMesh is a Go library for AI agents and durable workflows. Call typed Go
tools, run independent steps in parallel and pause for human approval. A saved
checkpoint lets another process resume the same job with its remaining steps.

[Documentation](https://hupe1980.github.io/agentmesh/docs/) · [Go API](https://pkg.go.dev/github.com/hupe1980/agentmesh) · [Examples](examples/) · [Changelog](CHANGELOG.md) · [Apache 2.0](LICENSE)

## Try a tool call

Use Go 1.26.10 or later. The first run downloads Go modules. The example runs locally without an API key.

```sh
go run github.com/hupe1980/agentmesh/examples/quickstart@v0.3.0
```

```text
42
Ship 42 items.
```

The Go tool computes `42`. The scripted model supplies the closing sentence.
Change `boxes` to `8` and only the tool result changes to `48`.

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

In another Go module, install with `go get github.com/hupe1980/agentmesh/agent@v0.3.0`.
See [basic_agent](examples/basic_agent/) for a provider-backed version. Keep keys in the host environment.

## Compare two policies offline

[Try the interactive comparison](https://hupe1980.github.io/agentmesh/returns.html) or generate it locally and open `comparison.html`.

```sh
go run github.com/hupe1980/agentmesh/examples/compare_policies@v0.3.0 > comparison.html
```

Switch from mail to in-store return. The highlighted clause and the affected order line change together. Go rules calculate eligibility. A scripted model selects the wording. [See the code](examples/compare_policies/).

## Choose a starting point

Run these offline examples from the repository root.

```sh
go run ./examples/reviewed_tools reconcile
go run ./examples/rag_sources
go run ./examples/evaluate_draft
```

| Goal | Start here | What to watch |
| --- | --- | --- |
| Route work without a model | [Builder](examples/builder_api/) | Declare possible targets and return the actual route |
| Join parallel results | [Parallel tasks](examples/parallel_tasks/) | Siblings read the same snapshot. Node names determine merge order |
| Review a tool batch | [Reviewed tools](examples/reviewed_tools/) | Display all calls. Recheck access and tool revision before dispatch |
| Pause before an effect | [Approval](examples/human_approval/) | Pass the original `PauseID` with each decision. Authorize the reviewer in your host |
| Ask for a missing value | [Human input](examples/human_pause/) | Declare the answer key with `WithInputKey` |
| Reopen a workflow | [SQLite restart test](integration_test/durable_test.go) | Keep the workflow name and revision compatible |
| Diagnose a lost response | [SQLite recovery](examples/recovery/) | Inspect the job, match the receiver’s receipt and close the case without sending again |
| Check a draft | [Evaluate text](examples/evaluate_draft/) | Check the committed reply without invoking the worker again |
| Validate a final answer | [Structured output](examples/structured_output/) | A response tool must be the only call in its turn |
| Keep conversation history | [Conversation](examples/conversational_agent/) | Send only new human messages. Authorize the session before each turn |
| Reuse text responses | [Middleware](examples/middleware/) | Partition by caller, model and policy revision. Choose a capacity |
| Add retrieval | [RAG](examples/basic_rag/) | Bound passage count and bytes. Use strict mode to require evidence |
| Extract form fields | [Field review](examples/field_review/) | Inspect exact candidates, conflicting offers and unanswered fields |
| Index a revision | [Document loader](examples/document_loader/) | Reopen Vecgo and map an excerpt to the original source bytes |
| Choose a smaller tool set | [Tool bundles](examples/tool_bundles/) | Keep every required operation together and recheck permission |
| Highlight an exact excerpt | [Source quotes](examples/source_quotes/) | Locate the original UTF-8 bytes in a Vecgo passage |
| Process a list | [Map items](examples/map_items/) | Keep input order with a fixed number of workers |
| Schedule a follow-up | [Wait on SQLite](examples/scheduled_followup/) | Reopen a saved job and resume at its deadline |
| Repair missing history | [Recover a turn](examples/recover_turn/) | Confirm the write before retrying the append |
| Inspect model evidence | [Answer with sources](examples/rag_sources/) | Source numbers identify passages in the prompt. Verify claims separately |
| Search local vectors | [Vecgo](examples/vecgo/) | Use one owner per directory and pass a namespace on every operation |

## Execution contract

- `Run`, `Resume` and `Continue` return lazy iterators. Range over them or use `graph.Collect`.
  `graph.Last` returns `graph.ErrEmptySequence` on a successful run with no messages.
  Check the error even after receiving partial output.
- One active node runs once per step. A successful step reduces its writes in node-name
  order. Live chunks can interleave. Treat values read from state as immutable.
- A ReAct turn defaults to ten graph steps. A model request, a tool batch and a
  final model request use three. Resume spends the remaining steps. Only a
  new turn gets a fresh allowance.
  Set a context deadline for wall time. Tools must observe cancellation.
- For shared stores, select the namespace from authorized application state.
  Use the same namespace for writes, queries and deletes. The empty namespace
  is its own partition. See the [backend guide](https://hupe1980.github.io/agentmesh/docs/vectorstore/).
- Supervisors invoke a worker once per handoff and require a committed text answer.
  A model can still request another handoff.
- ReAct and supervisor tool batches default to 32 calls and 64 KiB of IDs, names and arguments.
  Set both limits with `agent.WithToolBatchLimits`. Use `ToolReview.ValidateBatch` for group rules.
  Tool result bodies have a separate 64 KiB group limit. Return only public text or JSON.
- Keep incompatible checkpoint formats in separate stores. See the [upgrade notes](CHANGELOG.md#breaking-changes) before opening existing jobs.
- Assign a fresh run ID and one writer per job. Save a separate business key
  and request before calling an external service. If the result is uncertain,
  check the service receipt before retrying. See the [recovery guide](https://hupe1980.github.io/agentmesh/docs/checkpointing/).

## Verify a checkout

Run `go test -short ./...` for a quick check or `just check` for the full suite.
The [testing guide](https://hupe1980.github.io/agentmesh/docs/testing/) covers
Docker, SQLite, WebAssembly fixtures and the Zola site.
