+++
title = "Conversation memory"
description = "Keep earlier turns in order, scope history by session and combine recent messages with semantic matches."
weight = 110
[extra]
group = "Data and state"
example = "conversational_agent"
+++

## Try two sessions

From a checkout, run `go run ./examples/conversational_agent`. A local graph
remembers Alice in the first session. The second session asks the same question
and receives no name. No provider or API key is required.

```text
first → I'll remember that.
first → Your name is Alice.
second → I don't know your name yet.
```

## Wrap a graph

Create the wrapper once around a graph such as the result of `agent.NewReAct`.
On each call, authorize the caller, select a nonempty UTF-8 session ID and
pass only **new human messages**. Serialize turns within each session.
The same compiled graph can serve different sessions.

```go
history := memory.NewSimpleMemory(20)
chat, err := agent.NewConversational(base, history, agent.WithShortTermMessages(6))
if err != nil {
    return err
}
input := []message.Message{message.NewHumanMessageFromText("What is my name?")}
answer, err := graph.Last(chat.Run(ctx, input,
    graph.WithInitialValue(agent.SessionIDKey, sessionID),
))
```

The graph sees the selected history in chronological order followed by the
new inputs. The wrapper stores those inputs and the last committed AI reply,
then yields that reply once. It ignores transient progress. A missing reply,
a chunk or an unresolved tool call cannot complete a conversation. Keep system
instructions in the wrapped agent's configuration.

Recall, execution and storage errors reach the caller. On a storage failure,
a tool
may already have run and a backend may have accepted the write. Inspect
the stored turn and reconcile external effects before retrying.

## Choose a history window

`memory.NewSimpleMemory(20)` retains up to twenty messages per session.
The wrapper uses the five newest by default. Direct `Recall` without a query
returns the newest matching messages first. It supports type, time and string
metadata filters. Call `Clear` when an in-process session expires.

For semantic retrieval, use a consistent embedding model for storing and
querying messages. The following local embedder is intended for tests.

```go
history := memory.NewVectorMemory(embedding.NewSimpleEmbedder(64))
defer history.Close()
chat, err := agent.NewConversational(base, history,
    agent.WithShortTermMessages(6),
    agent.WithLongTermMessages(3),
    agent.WithMinSimilarityScore(0.7),
)
```

Vector memory implements `memory.HistoryReader`. This example selects six
recent messages and up to three semantic matches. It merges by stored ID,
so overlap counts once and separate messages with identical text survive.
The wrapper defaults to five semantic matches at a minimum score of 0.5
when supported. Set either count to zero to disable that selection.
Requesting semantic history from a memory without `HistoryReader` fails at
construction. Direct vector `Recall` with a query returns matches by similarity.

## Check storage support

Vector memory uses an in-process index by default. A custom vector store
must preserve document IDs and string metadata and support scoped search.
Recent recall requires `ScanNamespace` and clearing requires `ClearNamespace`.
Unsupported operations return `memory.ErrUnsupportedNamespace`. To use
a search-only backend, disable recent recall. Semantic lookup needs metadata
filters, so the Weaviate adapter cannot back this memory. `Sessions` lists IDs observed
by the current memory instance.

The session marker in each vector record is checked before decoding messages.
A missing or mismatched marker returns `memory.ErrSessionMismatch`. Protect the
backing store and authorize every lookup. Use a [checkpoint](@/docs/checkpointing.md)
to restore an active graph and pending approvals.
