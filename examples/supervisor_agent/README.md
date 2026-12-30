# Delegate a question to a specialist

A supervisor can ask one specialist per reply. Three supervisor steps allow
a model request, one handoff and a final answer. Each worker has one step.
The handoff accepts a committed text answer and propagates worker errors.

Set `OPENAI_API_KEY` in your environment. This example makes billable model
requests. Run from the repository root.

```sh
go run ./examples/supervisor_agent "How do I reverse a slice in Go?"
```

For a local worker and a deterministic answer check, run
`go run ./examples/evaluate_draft` without credentials.

[Source](main.go) · [Guide](../../site/content/docs/agents.md)
