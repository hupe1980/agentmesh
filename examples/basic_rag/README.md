# Answer from a small knowledge base

The example embeds a local set of short documents, indexes them in memory and retrieves
passages for generation. Both embeddings and generation use OpenAI. Inspect the
retrieved text before attributing an answer to a source.

Set `OPENAI_API_KEY` in your environment. This example makes billable model requests.
Run from the repository root.

```sh
go run ./examples/basic_rag
```

[Source](main.go) · [Guide](../../site/content/docs/agents.md)
