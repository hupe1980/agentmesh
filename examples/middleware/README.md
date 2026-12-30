# Compose execution middleware

Compare the model and tool chains. Wrapping order decides which calls reach counters,
caches and rate limits. The example constructs several middleware options locally. Put
authorization before any cache shared by callers.

From the repository root.

```sh
go run ./examples/middleware
```

[Source](main.go) · [Guide](../../site/content/docs/middleware.md)
