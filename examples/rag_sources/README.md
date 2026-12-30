# Resolve the sources of a RAG answer

```sh
go run ./examples/rag_sources
```

The second retrieved passage exceeds the prompt budget. The refund policy at retrieval rank 3 becomes source `[2]` in the scripted answer.

Use `agent.AnswerWithSources` to map a source number to a document ID. Check access before resolving the ID to a title, then verify the claim against the passage.

[Source](main.go) · [Agent guide](../../site/content/docs/agents.md)
