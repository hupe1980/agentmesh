# Changelog

## v0.3.0 — 2026-12-30

Review tool calls, schedule follow-ups and trace extracted values to the original document. [Compare two return policies](https://hupe1980.github.io/agentmesh/returns.html) without an API key.

### Breaking changes

- **Checkpoints** — Finish format 2 jobs with v0.2.0. Use a fresh store for v0.3.0. It reads format 3 and scheduled records in format 4.
- **Reviews** — Use `Graph.Reject` instead of `ApprovalRejected` to end a job. Leave a pause pending to defer. Set `ApprovalResponse.User` to the authenticated reviewer.
- **Loading** — Replace `loader.Pipeline` with explicit loading and `loader.IndexRevision`. Use `NewCharacterSplitter` instead of `NewRecursiveCharacterSplitter`. It counts runes including overlap, preserves separators and records `int64` chunk metadata.
- **Embeddings** — Rebuild `SimpleEmbedder` indexes. Its test vectors changed. `EmbeddingStore.AddDocuments` copies inputs, so assign stable IDs first. Local cosine requires finite, nonzero vectors.
- **Retrieval** — Use keyed `retrieval.Document` literals for the optional `ID`. Replace `RecencyReranker` with `NewScoreReranker` and an explicit time policy.
- **Delegation** — Workers must return committed text. Remove worker retry and validation options. Replace `agent.NewReflection` with an explicit draft check.
- **Tools** — ReAct and supervisors allow 32 calls, 64 KiB of request data and 64 KiB of public results per batch by default. Configure `WithToolBatchLimits` and `WithToolResultLimit`. Use keyed `ToolReview` literals for `ValidateBatch`.
- **Models** — Discard previews on `*model.IncompleteResponseError`. Incomplete calls fail before review. Tool middleware receives public text or JSON on success.
- **Docker** — Pass `Args.Command` as a string slice. Allow exact argument lists with `WithAllowedCommands`. Remove `Config.AutoRemove`.
- **Diagnostics** — Tool events and spans omit call IDs. Audits report counts and receipt mismatches. `GET /api/runs` returns summaries. Fetch individual runs for events.

### Added

- `agent.AnswerWithSources` identifies supplied passages. `FindQuotes` locates excerpts and `ExtractFields` groups suggestions by field. `loader.IndexRevision` preserves source offsets.
- `graph.NewMapNode` runs items concurrently and returns results in input order. `graph.Cmd().WaitUntil` saves a deadline for the host scheduler.
- `Graph.Inspect` reports phase, step and remaining allowance. Reconcile uncertain actions using `agent.UnresolvedToolCalls` and `Graph.CloseReview`.
- `*agent.ConversationStoreError` preserves a turn after a failed append. `EnsurePendingIndex` indexes SQLite and PostgreSQL review queues.
- Vecgo v0.5.0 supports session enumeration and logical clearing. A benchmark compares dense, keyword and hybrid retrieval.

### Fixed

- OpenAI embedding batches reject empty inputs and invalid indices. Vector stores check counts before assignment. Local writes validate the batch before publication.
- Review checks reserve storage for denial or closure. Approved batches consume approval before dispatch.
- Directory loads skip symlinks. Invalid chunk windows fail early. Bedrock pagination stops on repeated tokens.
- WebAssembly preserves cancellation and deadline errors. Graph builds reject typed-nil checkpoint stores.
- Inspector suites compare committed output through `POST /api/tests/{suiteId}/run`. Corrected duration units and filters.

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
