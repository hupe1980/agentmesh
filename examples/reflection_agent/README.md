# Review a generated answer

A second model pass critiques the answer from a wrapped agent. Compare the initial
answer, feedback and revision. Bound the number of passes and verify the result
independently.

Set `OPENAI_API_KEY` in your environment. This example makes billable model requests.
Run from the repository root.

```sh
go run ./examples/reflection_agent
```

[Source](main.go) · [Guide](../../site/content/docs/agents.md)
