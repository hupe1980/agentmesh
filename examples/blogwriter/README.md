# Draft an article with a supervisor

Workers handle keywords, headlines, writing and editorial review. The supervisor can
delegate more than once. Expect several model calls. Fact-check the generated copy
before publishing.

Set `OPENAI_API_KEY` in your environment. This example makes billable model requests.
Run from the repository root.

```sh
go run ./examples/blogwriter
```

[Source](main.go) · [Guide](../../site/content/docs/agents.md)
