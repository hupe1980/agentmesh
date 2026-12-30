+++
title = "Agents"
description = "A ReAct agent alternates between model requests and tool calls. Set a step limit, review actions and ground answers in retrieved documents."
weight = 40
[extra]
group = "Build agents"
example = "quickstart"
+++

## Budget the loop

`agent.NewReAct(mdl, agent.WithTools(count), agent.WithMaxIterations(3))`
allows a model request, one tool node, and a final model request. The default
budget is ten graph steps per turn. Pausing spends no extra step. Resuming
uses the [remaining allowance](@/docs/checkpointing.md#how-many-steps-remain-after-resume).
One tool node may dispatch several calls. Set a deadline on the enclosing
context and limits on individual operations. The constructor rejects nil or
duplicate static tools. Dynamic tool names are checked on each turn.

### Bound a tool batch

ReAct and supervisor agents accept up to **32 actions and 64 KiB** per
completed model reply by default. Both limits apply to the whole group.
The byte count includes every call ID, tool name and original argument
string in UTF-8. A single structured final answer is exempt.

```go
workflow, err := agent.NewReAct(mdl,
    agent.WithTools(lookup),
    agent.WithToolBatchLimits(4, 8<<10),
    agent.WithMaxIterations(3),
)
if err != nil {
    return err
}
_, err = graph.Last(workflow.Run(ctx, input))
var limit *agent.ToolBatchLimitError
if errors.As(err, &limit) {
    fmt.Printf("Batch exceeds the %s limit of %d.\n", limit.Dimension, limit.Limit)
}
return err
```

Set both bounds to positive values. An oversized group fails in full before
review or dispatch. The agent checks again on resume, so tightening a limit
can leave a proposal pending. Size checks happen after provider decoding.
Control model output size, request volume, tool results and checkpoint
storage separately. Direct model and tool nodes use the defaults. Callers
using a standalone tool executor set their own limits.

### Bound tool results

ReAct and supervisors accept 64 KiB of [public result bodies](@/docs/tools.md#choose-what-the-model-sees)
per group by default. Change that with `agent.WithToolResultLimit(n)`.
A `*agent.ToolResultError` can arrive **after** tools ran. Check external
receipts before retrying. For a consumed approval, follow the
[reconciliation steps](@/docs/checkpointing.md#resolve-a-stopped-batch).

## Review before dispatch

With `agent.WithToolReview`, the graph saves each accepted batch and pauses
before its first tool call. Use `agent.PendingToolCalls` to show the full
request to an authorized reviewer. Set a run ID and keep one writer per job.
Follow the [review guide](@/docs/checkpointing.md#review-agent-tools) to recheck access on resume.

Use `ToolReview.ValidateBatch` for rules that depend on the whole group.
For a shipping workflow, check the business key across requests even when
the model assigns different call IDs.

```go
func checkShipments(_ context.Context, calls []tool.Call) error {
    seen := make(map[string]bool, len(calls))
    for _, call := range calls {
        var order struct {
            Key string `json:"key"`
        }
        if err := json.Unmarshal([]byte(call.Arguments), &order); err != nil {
            return err
        }
        if order.Key == "" || seen[order.Key] {
            return errors.New("missing or repeated shipment key")
        }
        seen[order.Key] = true
    }
    return nil
}
```

Assign `ValidateBatch: checkShipments` alongside the required `Store`,
`Workflow` and `Authorize` fields. The callback receives a detached copy in
proposal order after schema validation and before individual grants. Keep it
free of side effects. It runs once at proposal time and again before approval
is consumed. An error on that second check leaves the review pending.
The receiving service still needs to enforce its own key and payload checks.

## Return a structured answer

Create a schema with `schema.NewOutputSchema` and pass its address to
`agent.WithOutputSchema`. For native output, set a validation policy when local
validation is required. With a tool-capable model lacking native structure, the
agent provides `set_model_response`. Its arguments are validated and become the
final message. A mixed answer and action batch fails before dispatch.

Use `graph.LastStructured[Order](workflow.Run(ctx, input))` to decode the result.
Treat all model-proposed actions as untrusted. Validate business rules in the
tool even when schema validation succeeds.

## Answer from retrieved evidence

Scope the [retriever](@/docs/vectorstore.md#connect-retrieval) to documents
the caller may read. Limit search at the source.
`WithEvidenceLimits` sets a separate budget for what reaches the answer model.

```go
rag, err := agent.NewRAG(mdl, retriever, agent.WithEvidenceLimits(4, 8<<10))
if err != nil {
    return err
}
answer, err := graph.Last(rag.Run(ctx, input))
if errors.Is(err, agent.ErrNoEvidence) {
    fmt.Println("No eligible sources. Try a more specific question.")
    return nil
}
if err != nil {
    return err
}
fmt.Println(answer.String())
```

By default the agent selects up to eight whole passages in retrieval order
within 16 KiB, counting labels, JSON quoting and separators. Blank passages,
invalid UTF-8 and passages too large for the remaining space are skipped.
The model sees numbered, untrusted user data before the original question.
The agent keeps these extra messages out of conversation history. Node
middleware can read the selected texts in order with
`graph.Get(scope, agent.DocumentsKey)`. Treat graph state, model requests
and traces as sensitive. A generated answer can repeat source text.

Strict mode and `agent.GroundingCitation` return `agent.ErrNoEvidence` before
asking for an answer when nothing fits. Use
`agent.WithGroundingMode(agent.GroundingGuided)` to allow a general answer
in that case. `agent.WithoutGrounding()` also permits an empty result.
Retrieval errors still stop the run. Check claims and citations independently.

A conversational follow-up may use a model call to rewrite the search query
before retrieval. Both model calls use the configured model middleware and
the caller's deadline. A failed rewrite stops the run. To search the
original question directly, use `agent.WithSkipRephrasing()`.

### Inspect sources

Use `agent.AnswerWithSources` with a graph built by `agent.NewRAG` when you
need the final text and references to the passages supplied to the model. The helper
runs the graph once and waits for completion. An error or cancellation returns
a zero result. For live previews, keep using `rag.Run`.

```go
answer, err := agent.AnswerWithSources(ctx, rag, input)
if err != nil {
    return err
}
fmt.Println(answer.Text)
for _, s := range answer.Sources {
    if title, allowed := authorizedTitles[s.ID]; s.ID != "" && allowed {
        fmt.Printf("[%d] %s (rank %d)\n", s.Number, title, s.Rank)
    }
}
```

Run `go run ./examples/rag_sources` offline. The second result exceeds the
byte limit, so the third result becomes passage `[2]`. Both `Number` and
`Rank` start at 1. This list includes uncited passages. A generated `[99]`
cannot add an entry, and even a valid number cannot prove that a passage
supports the answer.

Build `authorizedTitles` from records the caller may still read. Treat IDs as
private and opaque. IDs may repeat or be empty. Use the rank within this
retrieval for disambiguation and versioned IDs for later lookup. Never follow
links from model output to locate sources. A selected ID must contain valid
UTF-8, no control characters and at most 1024 bytes. Invalid IDs fail the
helper before answer generation. Plain `Run` ignores IDs.

Source details stay out of prompts and conversation history. A permitted
answer cache hit uses the current search results. Use one trusted RAG graph
with middleware that preserves context, evidence and output. Wrapping other
workflows can run them before the helper detects a missing or ambiguous
selection.

Run `go test ./agent -run '^TestRAG'` without credentials. The
[basic RAG example](https://github.com/hupe1980/agentmesh/tree/v0.3.0/examples/basic_rag/)
uses OpenAI for both embeddings and answers.

## Highlight source text

Use `agent.FindQuotes` when a reader needs the original words. Give it a
retriever scoped to documents the caller can read.

```go
quotes, err := agent.FindQuotes(ctx, mdl, search, "When can I return an item?",
    agent.WithQuoteLimits(8, 16<<10))
if err != nil {
    return err
}
for _, q := range quotes {
    fmt.Printf("Passage %d, bytes [%d, %d)\n", q.Source.Number, q.Start, q.End)
}
```

The defaults allow eight passages and 16 KiB of encoded evidence. No evidence
skips generation. Otherwise one request selects up to five excerpts in a reply
of at most 16 KiB. An empty selection means abstention. An unknown number,
duplicate selection, ambiguous match or replacement character in the excerpt
rejects the group with `agent.ErrInvalidQuote`.

Offsets index the original `PageContent` in UTF-8 bytes. Confirm access and
check `body[q.Start:q.End] == q.Text` against the same version after checking
bounds. Escape text for the display context. A match proves that the excerpt
occurs in the passage. Assess relevance and support separately.
[Highlight a Vecgo passage](https://github.com/hupe1980/agentmesh/tree/v0.3.0/examples/source_quotes).

For a review form, [extract several fields together](@/docs/field-review.md). The caller receives a row for every key, including fields with no suggestion.

## Delegate to a worker

Use [supervisor_agent](https://github.com/hupe1980/agentmesh/tree/v0.3.0/examples/supervisor_agent/) for model-selected workers.
Give each worker a limited tool set and propagate its caller's deadline.

Each valid `tool.HandoffToAgent` call runs the worker once with the task as
user text. A supervisor uses the same path. Workers may take multiple steps
inside that invocation. On success the handoff returns the last committed
assistant answer, preserving literal text such as `failed`. A preview alone,
a pending tool request, blank text or a non-text reply yields
`tool.ErrInvalidAgentResult`. A later worker failure overrides an earlier draft.
Use `errors.Is` and `errors.As` to inspect errors and interruptions.

A model may still request another handoff. Bind external writes to
[business keys](@/docs/checkpointing.md#recover-a-shipment-after-a-process-exit)
and reconcile uncertain effects before authorizing a repeat.

### Evaluate an existing draft

Run `go run ./examples/evaluate_draft` offline. One worker drafts a shipping
update. A separate function checks its text against a trusted tracking ID.
The evaluator receives no worker handle and cannot repeat the shipment.

If a model checks the answer, pass the draft in a user message and give the
evaluator only the permissions it needs.
