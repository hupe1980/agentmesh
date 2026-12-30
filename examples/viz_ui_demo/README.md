# Inspect a running graph

Open [the local inspector](http://127.0.0.1:8080) after startup. Stop with Ctrl+C. Use
test data because events can include application state and model responses. Protect
access before sharing this service.

Set `OPENAI_API_KEY` in your environment. This example makes billable model requests.
Run from the repository root.

```sh
go run ./examples/viz_ui_demo
```

[Source](main.go) · [Guide](../../site/content/docs/observability.md)
