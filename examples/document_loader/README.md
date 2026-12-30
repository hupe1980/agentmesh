# Highlight a clause after reopening Vecgo

Run from the repository root. The example uses a temporary directory, a local test embedder and a scripted selector.

```sh
go run ./examples/document_loader
```

```text
R2 [66,89) "By mail within 14 days."
```

`loader.IndexRevision` records the start and end of each passage in the original UTF-8 text. After reopening Vecgo, the example checks every staged passage against that manifest before searching. Adding the passage start to the quote offsets gives the range shown above.

[Source](main.go) · [Index a revision](../../site/content/docs/vectorstore.md#index-an-immutable-revision)
