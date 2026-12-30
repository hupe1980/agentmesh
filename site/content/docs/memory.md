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

## Recover an unconfirmed turn

When storage fails after the answer, use `errors.As(err, &failure)` with
`var failure *agent.ConversationStoreError`. Each `failure.Turn()` returns
a fresh copy of the attempted input and answer. Keep it private. The
unwrapped cause may include backend details. The error lives in this process.

Keep a session and turn ID in your application. After the writer settles,
compare the complete turn against an authoritative record under the session
lock. A match needs no write. Append only on proven absence. Stop on partial,
conflicting or unknown records. Recent history and similarity search cannot
prove absence. Rerunning the agent can repeat a tool effect.
[Repair a missing append](https://github.com/hupe1980/agentmesh/tree/v0.3.0/examples/recover_turn).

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

A recent read on the built-in in-memory vector store checks every session
marker and timestamp, even outside the requested window. For an unfiltered
window it keeps at most `K` candidates and copies only the winners. Filters
on type, metadata or time still use a complete scan before truncation. Tied
timestamps use descending record IDs for newest-first recall and ascending
IDs for chronological history.

## Reopen a Vecgo session

Use a dedicated [local Vecgo directory](@/docs/vectorstore.md#reopen-a-local-vecgo-index)
for messages. Open one handle at a time with the original dimension and
embedding model. Supply the session ID authorized by your application.

```go
store, err := vecgo.Open(ctx, dir, embedder.Dimensions())
if err != nil {
    return err
}
defer store.Close()
history := memory.NewVectorMemory(embedder, memory.WithStore(store))
messages, err := history.History(ctx, sessionID, 5, memory.RecallFilter{
    Query: question, K: 3, MinScore: 0.5,
})
if err != nil {
    return err
}
```

The caller owns a supplied store. Recent reads enumerate the current records
of that namespace and compare the IDs and revisions with the open index.
A missing or repeated row stops both reads and clears with `vecgo.ErrInvalidIndex`.
Keep other data in separate namespaces. After a restart,
look up a known session ID directly. `Sessions` lists only IDs written through
this memory instance.

`history.Clear(ctx, sessionID)` removes one session logically. A failed
publication may remove part of a session. On `vecgo.ErrRecoveryRequired`,
close and reopen the store, inspect its contents and retry the clear if
appropriate. Old versions and backups can retain deleted messages.
Run `go test ./integration_test -run '^TestVecgoHistory$'` offline to check
two sessions with overlapping IDs across a clear and two reopens.

## Check storage support

Vector memory uses an in-process index by default. A custom vector store
must preserve document IDs and string metadata and support scoped search.
Recent recall requires `ScanNamespace` and clearing requires `ClearNamespace`.
Unsupported operations return `memory.ErrUnsupportedNamespace`. To use
a search-only backend, disable recent recall. Semantic lookup needs metadata
filters, so the Weaviate adapter cannot back this memory.

The session marker in each vector record is checked before decoding messages.
A missing or mismatched marker returns `memory.ErrSessionMismatch`. Protect the
backing store and authorize every lookup. Use a [checkpoint](@/docs/checkpointing.md)
to restore an active graph and pending approvals.
