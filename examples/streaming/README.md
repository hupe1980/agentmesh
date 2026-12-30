# Consume incremental text

The model node emits partial text while generation proceeds. Handle an error even after
displaying text. Use only a completed reply for later conversation history. Stopping
iteration cancels cooperative work.

Set `OPENAI_API_KEY` in your environment. This example makes billable model requests.
Run from the repository root.

```sh
go run ./examples/streaming
```

[Source](main.go) · [Guide](../../site/content/docs/streaming.md)
