# Highlight a verified excerpt

A scripted selector chooses words from an authorized Vecgo passage. Go checks the exact byte range and the example escapes the surrounding HTML.

```sh
go run ./examples/source_quotes
```

Expect `<mark>five business days</mark>` and an escaped ampersand. The source ID identifies one immutable revision in this example. Check access and relevance again when rendering a live document.

[Source](main.go) · [Guide](../../site/content/docs/agents.md#highlight-source-text)
