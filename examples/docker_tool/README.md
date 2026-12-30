# Run a fixed command in Docker

Start Docker and make sure `alpine:3.24` is available locally. Run from the repository root.

```sh
docker pull alpine:3.24
go run ./examples/docker_tool
```

The tool accepts one argument vector and prints `order ready`. It needs no model key or container network access. Review the image entrypoint and pin the image digest in production.

[Source](main.go) · [Guide](../../site/content/docs/tools.md)
