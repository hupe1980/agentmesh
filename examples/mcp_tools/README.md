# Discover a tool through MCP

A client and server communicate in memory. The server exposes a sum tool. OpenAI selects
the tool and receives its result. No separate MCP process is required. The expected sum
of 3.5 and 4.25 is 7.75.

Set `OPENAI_API_KEY` in your environment. This example makes billable model requests.
Run from the repository root.

```sh
go run ./examples/mcp_tools
```

[Source](main.go) · [Guide](../../site/content/docs/tools.md)
