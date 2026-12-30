+++
title = "Streaming"
description = "Iterate over a Go workflow to receive live previews and committed replies. Check the final error before saving an answer."
weight = 70
[extra]
group = "Build agents"
example = "streaming"
+++

## Consume a run

```go
for msg, err := range workflow.Run(ctx, input) {
    if err != nil {
        return err
    }
    switch m := msg.(type) {
    case *message.AIMessageChunk:
        showPreview(m.String())
    default:
        showMessage(m)
    }
}
```

To consume only messages from successful graph steps, use
`workflow.Run(ctx, input, graph.WithCommittedOnly())`. This suppresses
`Scope.Stream` previews. A later step can still fail, so check the final error
before treating the turn as complete.

Here `showPreview` and `showMessage` are application callbacks.
Enable provider streaming with `agent.WithStreaming(true)`. Partial output
from different nodes may interleave. Replace a preview with the completed
message to avoid duplicating text. Some providers return only a final
message. The LangChainGo adapter always does so.

## Handle an interrupted answer

Treat every chunk as a preview. Never run a tool from partial arguments.
The built-in model middleware stops retrying a request once it yields a
preview. If the run then fails, mark that preview incomplete. A new run
starts a separate answer. Preserve any completed work from earlier nodes.

- Use `errors.Is(err, model.ErrNoResponse)` for a stream ending without
  a complete response. A provider can also return its own error.
- To recognize a rejected answer, declare
  `var rejected *middleware.SchemaValidationError` and check
  `errors.As(err, &rejected)`. The error reports the number of schema
  attempts. Import `github.com/hupe1980/agentmesh/model/middleware`.

## Budget retries

For native structured output, enable validation with
`schema.WithValidationPolicy(schema.ValidationWithRetry(1))` when creating
the output schema. A rejected answer can be corrected once if no preview
has escaped. An invalid streamed answer fails even under a warning or ignore
policy. Those policies can pass an invalid answer through only for a
nonstreaming request without previews.

Transport retries are separate. Passing
`agent.WithModelMiddleware(middleware.NewRetryMiddleware(middleware.WithMaxRetries(1)))`
allows one retry per schema attempt. Together these settings allow up to
four calls to the model adapter before a visible chunk. SDKs can have their
own retry policies. Set an overall deadline on the run.

## Stop early

Breaking the loop cancels the producer and joins cooperative work. Pass the
received context to your network client. An operation that ignores cancellation
can delay shutdown. Check errors after chunks. Retry middleware propagates a
failure once output has begun.

## Pick a collector

`graph.Collect` retains all yielded messages and returns partial results with an
error. `graph.Last` returns the last value on success. A state-only workflow may
finish without a message, so use `Collect` or a range loop for that case.
