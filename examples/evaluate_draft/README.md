# Check a draft against a receipt

Run this offline example from the repository root.

```sh
go run ./examples/evaluate_draft
go test ./examples/evaluate_draft
```

A worker drafts an update once. The evaluator checks the resulting text
for a line matching the tracking ID in a trusted local receipt. It cannot
call the worker or send the update. A missing ID leads to feedback for the
operator. A preview followed by a failure leaves no draft to evaluate.

[Source](main.go) · [Guide](../../site/content/docs/agents.md)
