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
One tool node may dispatch several calls. Set separate
limits on individual operations and a deadline on the enclosing context.
The constructor rejects nil or duplicate static tools. Dynamic tool names are checked on each turn.

## Review before dispatch

With `agent.WithToolReview`, the graph saves each batch and pauses before its
first tool call. Use `agent.PendingToolCalls` to show the full request to an
authorized reviewer. Set a run ID and keep one writer per job. Follow the
[review guide](@/docs/checkpointing.md#review-agent-tools) to recheck access on resume.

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

Run `go test ./agent -run '^TestRAG'` without credentials. The
[basic RAG example](https://github.com/hupe1980/agentmesh/tree/v0.2.0/examples/basic_rag/)
uses OpenAI for both embeddings and answers.

## Delegate to a worker

Use [supervisor_agent](https://github.com/hupe1980/agentmesh/tree/v0.2.0/examples/supervisor_agent/) for model-selected workers.
Give each worker a limited tool set and propagate its caller's deadline.

## Limit worker retries

A handoff makes one attempt by default. For a repeatable worker,
`agent.WithWorkerMaxAttempts(2)` allows the initial call and one retry.
Use `tool.WithMaxAttempts` for a standalone handoff. Cancellation, deadline
errors and interrupts stop the handoff. The model can still request another
handoff. Bind external writes to [business keys](@/docs/checkpointing.md#recover-a-shipment-after-a-process-exit).
