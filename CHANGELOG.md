# Changelog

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
