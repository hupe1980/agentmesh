# Load and split documents

Compare strings and readers as document sources. The splitter produces overlapping
chunks and the pipeline indexes them with a mock embedder. Inspect metadata and chunk
boundaries. Mock scores do not measure relevance.

Run from the repository root.

```sh
go run ./examples/document_loader
```

[Source](main.go) · [Guide](../../site/content/docs/vectorstore.md)
