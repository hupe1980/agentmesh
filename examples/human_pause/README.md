# Collect missing input

The workflow pauses for a city and resumes with Paris. `WithResumeValue` supplies the
original pause ID, the waiting node, the state key and the answer. It also approves that
node. Use separate decisions for other pending siblings.

From the repository root.

```sh
go run ./examples/human_pause
```

The store is in memory. Persist the original pause ID with the question in a real UI.
Fetching the latest ID when the user replies could attach the answer to a later request.

[Source](main.go) · [Guide](../../site/content/docs/checkpointing.md)
