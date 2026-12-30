+++
title = "Streaming"
description = "Run is lazy. Iteration starts execution and gives the caller control over cancellation."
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

Here `showPreview` and `showMessage` are application callbacks.
Enable provider streaming with `agent.WithStreaming(true)`. Partial output
from different nodes may interleave. Replace a preview with the completed
message to avoid duplicating text.

## Stop early

Breaking the loop cancels the producer and joins cooperative work. Pass the
received context to your network client. An operation that ignores cancellation
can delay shutdown. Check errors after chunks. Retry middleware propagates a
failure once output has begun.

## Pick a collector

`graph.Collect` retains all yielded messages and returns partial results with an
error. `graph.Last` returns the last value on success. A state-only workflow may
finish without a message, so use `Collect` or a range loop for that case.
