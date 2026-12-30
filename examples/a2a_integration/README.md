# Connect two agents over A2A

The [server](server/main.go) exposes an agent through gRPC on 127.0.0.1:9000
and serves its agent card over HTTP on port 9001. Set `OPENAI_API_KEY` in
the server environment. Start it from the repository root.

```sh
go run ./examples/a2a_integration/server
```

In a second terminal, run the [client](client/main.go). It discovers the
agent card and calls the server.

```sh
go run ./examples/a2a_integration/client -card-url=http://127.0.0.1:9001
```

To expose that agent as a [tool](tool_usage/main.go), set `OPENAI_API_KEY`
in the second terminal and run `go run ./examples/a2a_integration/tool_usage`.
Model requests can incur charges. Stop the server with Ctrl+C.

This local demo uses plaintext transport. Configure transport credentials
and authorize requests before sharing it. See the [A2A guide](../../site/content/docs/a2a.md).
