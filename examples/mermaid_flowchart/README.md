# Generate workflow diagrams

Copy a block starting at `graph LR` or `graph TD` into a Mermaid renderer. The diagrams
show possible routes for linear, conditional and parallel workflows. Use events to
determine the route taken by one run.

Run from the repository root.

```sh
go run ./examples/mermaid_flowchart
```

[Source](main.go) · [Guide](../../site/content/docs/architecture.md)
