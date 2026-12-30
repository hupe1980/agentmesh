# Reopen a local passage index

From the repository root, run `go run ./examples/vecgo`. The example uses
fixed vectors, writes to a private temporary directory and reopens the index
before searching. It prints the one passage eligible for the topic filter.

```text
guide-7 (0.60) Commit before reporting success.
```

The example removes the directory at exit. For persistent use, supply a
dedicated private path to `vecgo.Open(ctx, dir, dimension)`. Give each directory
one owner. Use stable IDs to retry after an interrupted write and reopen after
`vecgo.ErrRecoveryRequired`. Old versions can retain deleted records.
See the [vector store guide](../../site/content/docs/vectorstore.md) for
supported metadata types and recovery steps.

The adapter uses exact cosine search. The [ranking benchmark](../../benchmark_test/hybrid/README.md) compares native dense ranking with keyword and hybrid retrieval on synthetic data.
