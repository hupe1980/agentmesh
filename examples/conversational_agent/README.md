# Recall earlier turns

The program seeds a session with preferences, then asks related questions over multiple
turns. It uses OpenAI for generation and embeddings. Compare immediate history with
semantic recall. Keep each session tied to an authorized caller.

Set `OPENAI_API_KEY` in your environment. This example makes billable model requests.
Run from the repository root.

```sh
go run ./examples/conversational_agent
```

[Source](main.go) · [Guide](../../site/content/docs/memory.md)
