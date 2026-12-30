+++
title = "Embeddings"
description = "Turn text into vectors for similarity search. Use the same model and dimensions during indexing and retrieval."
weight = 120
[extra]
group = "Data and state"
example = "vectorstore"
+++

## Try the local embedder

```go
embedder := embedding.NewSimpleEmbedder(384)
vectors, err := embedder.EmbedBatch(ctx, []string{"a red box", "a blue bag"})
```

Check `err` and verify that each input has a matching vector. The simple
embedder is useful for deterministic tests and for trying the storage API.
Use representative queries and labeled matches to evaluate retrieval quality.

## Choose a model

The [RAG example](https://github.com/hupe1980/agentmesh/blob/v0.1.0/examples/basic_rag/main.go) uses the OpenAI
embedder for document and query text. Provider calls can incur cost and send
data outside the host. Filter sensitive fields before embedding.

## Change an index

A vector's coordinates depend on the embedding model. When the model or
dimensions change, re-embed the source documents into a fresh namespace.
Compare top results on held-out queries before switching readers.
