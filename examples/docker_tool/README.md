# Run a container-backed tool

A model requests HTTP headers using a containerized curl command. This requires a Docker
daemon, image access and outbound access to httpbin.org. Use a disposable development
environment. The model can influence the URL and arguments. Restrict destinations and
privileges before adapting this tool.

Set `OPENAI_API_KEY` in your environment. This example makes billable model requests.
Run from the repository root.

```sh
go run ./examples/docker_tool
```

[Source](main.go) · [Guide](../../site/content/docs/tools.md)
