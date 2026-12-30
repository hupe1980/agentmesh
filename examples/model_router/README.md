# Choose a model per request

Trace how routing rules select a provider model. Inspect the model names in the source
and verify access before running. Difficulty estimates and cost rules are application
heuristics.

Set `OPENAI_API_KEY` in your environment. This example makes billable model requests.
Run from the repository root.

```sh
go run ./examples/model_router
```

[Source](main.go) · [Guide](../../site/content/docs/models.md)
