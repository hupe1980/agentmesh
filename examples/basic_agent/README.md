# Call a Go tool from a model

An OpenAI model can ask for weather through a typed function. The weather is a fixture.
Inspect the requested arguments, tool reply and final answer. The model decides whether
to use the tool, so its transcript can vary.

Set `OPENAI_API_KEY` in your environment. This example makes billable model requests.
Run from the repository root.

```sh
go run ./examples/basic_agent
```

[Source](main.go) · [Guide](../../site/content/docs/agents.md)
