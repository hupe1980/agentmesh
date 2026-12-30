# Compare exact and semantic caching

The offline portion constructs exact-match middleware. Set `OPENAI_API_KEY` for the
optional similarity demo. It sends sample queries to OpenAI for embeddings and caches
synthetic responses locally.

From the repository root.

```sh
go run ./examples/semantic_caching
```

Similarity scores vary. Test paraphrases alongside queries whose meaning changes with a
date, number or negation. Scope each cache to callers who can share answers.

[Source](main.go) · [Guide](../../site/content/docs/middleware.md)
