# Delegate to worker agents

The supervisor chooses workers through tool calls. Trace each task to the corresponding
result. A worker can make several model requests, so set budgets for both the supervisor
and the workers.

Set `OPENAI_API_KEY` in your environment. This example makes billable model requests.
Run from the repository root.

```sh
go run ./examples/supervisor_agent
```

[Source](main.go) · [Guide](../../site/content/docs/agents.md)
