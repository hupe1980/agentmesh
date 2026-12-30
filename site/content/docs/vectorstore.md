+++
title = "Vector stores"
description = "Index documents, search by similarity and pass a retriever to a Go agent."
weight = 130
[extra]
group = "Data and state"
example = "vectorstore"
+++

## Run a local search

```sh
go run ./examples/vectorstore
```

The example uses a 384-dimensional local embedder. The store holds documents
in memory and compares embeddings directly. Ties are ordered by document ID.
The following fragment imports `vectorstore/memory` as `vsmemory`.

```go
embedder := embedding.NewSimpleEmbedder(384)
store := vsmemory.New()
index := vectorstore.NewEmbeddingStore(store, embedder)
if err := index.AddTexts(ctx, texts, metadata); err != nil {
    return err
}
matches, err := index.SearchText(ctx, query, vectorstore.SearchOptions{K: 3})
```

## Keep searches scoped

Use the same namespace when adding, reading and deleting documents. Resolve
the namespace through the host's authorization checks. Metadata filters narrow
matches. Verify the backend's filter support with your actual data and metric.

## Connect retrieval

`retrieval.NewVectorStoreRetriever(store, embedder, retrieval.WithK(3))`
adapts a store for `agent.NewRAG`. The repository includes adapters for
pgvector, Pinecone, Qdrant, S3 Vectors and Weaviate. Test dimensions, score
semantics and namespace isolation on the chosen service. [Conversation
memory](@/docs/memory.md) has additional requirements for full-session operations.
