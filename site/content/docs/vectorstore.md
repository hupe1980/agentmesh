+++
title = "Vector stores"
description = "Choose a Go vector store for RAG. Compare namespace isolation, metadata filters, hybrid search and embedded Vecgo persistence."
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

Choose the namespace after authorizing the caller. Use it for every write,
query and delete, including `retrieval.WithNamespace(ns)`. The empty namespace
selects only the default partition. IDs are unique within each partition.

`vectorstore.And` combines distinct fields. Use `Eq` for one scalar and `In`
for a nonempty list. Empty field names, duplicate conditions on a field and
nonfinite values fail validation. An empty filter matches the whole partition.
Check errors before using results. Never retry by dropping a rejected predicate.

## Choose a backend

| Store | Partition | Query behavior |
| --- | --- | --- |
| Memory | Separate in-process maps | Exact top K. Scalar types must match. Scoring holds a read lock |
| Vecgo | One local directory with namespace filters | Exact cosine. Typed filters. One directory owner |
| pgvector | One table keyed by `(namespace, id)` | Exact by default. JSON numbers and strings compare separately |
| Qdrant | One collection with scoped UUIDs and a required `agentmeshScope` predicate | Dense queries. Filter strings, booleans, `int` and `int64` |
| Pinecone | One physical namespace per logical namespace on an unbound SDK handle | Dense or weighted sparse and dense. Boolean membership is unsupported |
| S3 Vectors | Scoped keys and a filterable `agentmeshScope` field | Cosine or Euclidean. Query results omit embeddings |
| Weaviate | Scoped UUIDs and a field-tokenized scope property | Dense or native hybrid. Metadata round-trips as JSON text and cannot be filtered |

For pgvector, measure recall on filtered queries before
adding an approximate index. For Qdrant, index `agentmeshScope` as a keyword.
A prebound or custom Pinecone handle accepts only the empty logical namespace.
Use string identifiers for integers beyond 53 bits in Pinecone and S3 metadata.
Only memory, Vecgo and pgvector support insert-only writes.

## How does hybrid weighting work?

`retrieval.NewHybridVectorStoreRetriever` defaults to equal weighting.
`retrieval.WithAlpha(0)` selects keywords and `WithAlpha(1)` selects dense
vectors. Direct `HybridSearchOptions` use zero for an omitted weight.
Weaviate returns its native hybrid ranking score. For Pinecone, configure
`pinecone.WithMetric(embedding.DotProduct)` and `pinecone.WithSparseEncoder`
before adding documents. The adapter indexes both representations and scales
the query vectors by `Alpha` and `1 - Alpha`. Calibrate thresholds separately
for each index, metric and encoder.

## Reopen a local Vecgo index

The [Vecgo example](https://github.com/hupe1980/agentmesh/tree/v0.2.0/examples/vecgo/)
uses two fixed vectors and a temporary directory. Run `go run github.com/hupe1980/agentmesh/examples/vecgo@v0.2.0`. It reopens the index and prints
`guide-7 (0.60) Commit before reporting success.` The closer passage has a
different topic, so it cannot take the only result slot.

Import `github.com/hupe1980/agentmesh/vectorstore/vecgo`. Give the application
a dedicated private directory. Use the same embedding model and dimension
when you reopen it.

```go
store, err := vecgo.Open(ctx, dir, 2)
if err != nil {
    return err
}
defer store.Close()
doc := vectorstore.Document{
    ID: "guide-7", Content: "Commit before reporting success.",
    Embedding: []float32{3, 4},
    Metadata: vectorstore.Metadata{"topic": "storage"},
}
err = store.Add(ctx, []vectorstore.Document{doc}, func(o *vectorstore.AddOptions) {
    o.Namespace = "guides"
})
if err != nil {
    return err
}
hits, err := store.Search(ctx, []float32{1, 0}, vectorstore.SearchOptions{
    Namespace: "guides", K: 1, Filter: vectorstore.Eq("topic", "storage"),
})
```

### What the adapter accepts

- IDs, namespaces, metadata keys and string values use UTF-8. An empty namespace
  is a separate partition. The same ID can occur in two namespaces. By default
  the last write wins within a namespace. Set `o.Upsert = false` to keep the first.
- Metadata values must be `string`, `bool`, `int64` or finite `float64`. A filter
  combines fields with AND. Use `vectorstore.Eq("edition", int64(2))` or
  `vectorstore.In("edition", int64(1), int64(2))`. The set must be nonempty and
  use one type. Missing fields never match. Invalid requests return
  `vecgo.ErrInvalidInput` before storage changes.
- Supply finite, nonzero vectors. Search uses exact cosine similarity, applies
  the namespace and predicates before ranking, and breaks ties by ascending
  internal row ID. Replacing a document assigns a new row ID. A nonpositive
  `K` selects 10. The inclusive `MinScore` defaults to 0 and clamps to [0, 1],
  so negative scores are excluded. `IncludeEmbeddings` returns unit vectors.
  Stored timestamps preserve the instant in UTC.

### Recovery and operating cost

One process owns the directory through one open handle. Searches can run
concurrently. Writers exclude readers until publication, and `Close` waits for
active calls. Successful adds and deletes are committed. A batch that fails
can leave published changes. Supply stable IDs for retries. Each empty ID
generates a different key.

If `errors.Is(err, vecgo.ErrRecoveryRequired)`, close the handle and let writes
settle. Reopen the directory and retry the intended updates with the same IDs.
On open, the adapter scans live metadata, keeps the unique newest revision per
key and commits cleanup before serving results. If the index is incompatible
or ambiguous, preserve the directory. Check the configured dimension, then
restore a verified backup or rebuild in a fresh directory from source documents.

Opening scales with the number of live rows and keeps one in-memory lookup
entry per key. A filtered search may still scan unrelated segments. Size
batches to fit memory. Run `go test ./vectorstore/vecgo -run '^$' -bench BenchmarkExact -benchmem -benchtime=40x -v`
to measure 1,000 and 100,000 rows with 32 coordinates.

Namespaces do not enforce permissions. Authorize access in the host and protect
the directory and its backups. The files are plaintext. Vecgo retains historical
versions by default, including replaced and deleted documents. The adapter
does not provide physical erasure, hybrid search or full-session memory operations.

## Connect retrieval

`retrieval.NewVectorStoreRetriever(store, embedder, retrieval.WithK(3))`
adapts the default partition for `agent.NewRAG`. For a named partition, also
pass `retrieval.WithNamespace(ns)`. [Conversation
memory](@/docs/memory.md) has additional requirements for full-session operations.
