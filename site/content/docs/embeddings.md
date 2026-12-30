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

Check `err` and verify that each input has a matching vector. The local
embedder hashes text for repeatable tests. Its scores have no semantic meaning.
Use representative queries and labeled matches to evaluate retrieval quality.

## Choose a model

The [RAG example](https://github.com/hupe1980/agentmesh/blob/v0.3.0/examples/basic_rag/main.go) uses the OpenAI
embedder for document and query text. Provider calls can incur cost and send
data outside the host. Filter sensitive fields before embedding.

## Match vectors to inputs

`EmbedBatch` returns one vector for each input in order. With OpenAI, remove blank inputs before batching and retain the original positions. The adapter rejects empty strings and checks response indices. If you need stable IDs when using `EmbeddingStore.AddDocuments`, assign them before calling it.

## Change an index

A vector's coordinates depend on the embedding model. When you change models, re-embed
the documents. If the dimension changes, create an index with that dimension.
A namespace inside a fixed-dimension index cannot change the vector size.
Compare top results on held-out queries before switching readers.
