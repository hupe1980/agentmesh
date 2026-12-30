# Changelog

## v0.2.0 — 2026-12-30

Review tool calls before execution, resume with the original step limit and search local documents with Vecgo.

```sh
go run github.com/hupe1980/agentmesh/examples/reviewed_tools@v0.2.0
```

### Breaking changes

- **Checkpoints** — Use fresh storage for format 2 and finish existing runs with their original binary. Set `WithWorkflow(name, revision)`. Declare answer keys with `WithInputKey`. Replace `WithStateUpdates` with `Continue` on a finished run.
- **Conversation memory** — Pass only new human messages to `NewConversational`. It stores the completed answer before yielding it and propagates write failures. Rebuild vector history with session markers. Removed `WithFailOnStoreError` and `memory.MessageEntry`.
- **Caching** — Removed semantic answer caching and generic tool-result caching. For exact text answers, use `model/middleware.NewCacheMiddleware(capacity, scope)` with a trusted scope.
- **Vector stores** — Rebuild pgvector, Qdrant, Pinecone, S3 Vectors and Weaviate indexes in fresh storage. Operations isolate namespaces, including the default partition. Unsupported filters return errors. pgvector uses exact search by default.
- **Hybrid search** — Removed `WithFusionAlgorithm` and Qdrant’s dense-only hybrid method. Pinecone requires a sparse encoder and a dot-product index for keyword weighting. Weaviate returns the hybrid ranking score.
- **Retrieval and streaming** — Removed `WithContextPrompt` and the unused LangChainGo streaming option. Strict and citation modes return `ErrNoEvidence` when no sources qualify.

### Added

- Review an ordered batch with `agent.WithToolReview`. Recheck tool definitions, arguments and host permissions before dispatch.
- Open an embedded Vecgo index with namespace filters and restart recovery.
- Limit retrieved passages and encoded bytes with `agent.WithEvidenceLimits`. Hide live previews with `graph.WithCommittedOnly()`.

### Fixed

- Preserve the turn’s remaining steps across approval and restart. Save exhausted turns even between scheduled checkpoints.
- Validate a whole tool batch before dispatch. Preserve call identities, skipped calls and uncertain outcomes. Forward MCP credentials.
- Stop retries after visible output and reject incomplete streams. The inspector distinguishes pending reviews, continuation and truncated event history.
- Bound in-memory ranking storage by the requested result count and isolate nested metadata.

## v0.1.0 — 2026-12-30

First public release of AgentMesh, a Go library for agents and typed workflows.
Requires Go 1.26.10 or later.

```sh
go run github.com/hupe1980/agentmesh/examples/quickstart@v0.1.0
```

### Highlights

- Compose Go nodes with typed state, parallel branches and deterministic reducers.
- Call typed tools from a model loop. Test a workflow with a scripted model before connecting a provider.
- Pause for human approval and resume the saved group. Checkpoint to memory, SQLite, PostgreSQL, MySQL or DynamoDB.
- Use encrypted checkpoints with local keys, AWS KMS or Vault. Inspect execution through a local event viewer.
- Combine retrieval, vector search and session memory. Run tools in Go, WebAssembly or Docker.

### Operating limits

Use one writer per run and a separate business key for each external action.
A failed checkpoint cannot undo an accepted request. A worker handoff makes
one attempt by default.

### For early source users

Import packages directly under `github.com/hupe1980/agentmesh`. Start with
fresh checkpoint tables or namespaces. Supply the saved `PauseID` with each
approval. Configure total attempts with `agent.WithWorkerMaxAttempts` or
`tool.WithMaxAttempts`. The Ollama adapter accepts a base URL and HTTP client.

[Getting started](https://hupe1980.github.io/agentmesh/docs/getting-started/) · [Recovery](https://hupe1980.github.io/agentmesh/docs/checkpointing/)
