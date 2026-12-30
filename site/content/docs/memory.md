+++
title = "Memory"
description = "Choose a bounded history for recent turns or an embedding index for semantic retrieval."
weight = 110
[extra]
group = "Data and state"
example = "vectorstore"
+++

## Choose a memory

`memory.NewSimpleMemory(20)` keeps up to twenty messages per session.
`memory.NewVectorMemory(embedding.NewSimpleEmbedder(64))` uses a local index
with a lightweight embedder suitable for tests. Use a domain-appropriate
embedder and consistent dimensions for real retrieval.

## Recall a conversation

```go
history := memory.NewSimpleMemory(20)
if err := history.Store(ctx, sessionID, input); err != nil {
    return err
}
recent, err := history.Recall(ctx, sessionID, memory.RecallFilter{K: 5})
```

Without a query the newest matching messages come first. Reverse them before
building a chronological prompt. A vector query ranks by similarity instead.
Filter by type, time or string metadata. A session ID partitions data. The
application must authorize each lookup.

## Clear a session

The built-in vector store supports complete `ScanNamespace` and `ClearNamespace`
operations. A custom store needs the corresponding method for query-free recall
or deletion. If it is absent, the operation returns `memory.ErrUnsupportedNamespace`.
`Sessions` reports sessions observed by this memory instance. Use a checkpointer
to restore an active graph and its pending work.
