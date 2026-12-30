# Count model calls across cache scopes

Run from the repository root. The model is local and needs no credentials.

```sh
go run ./examples/middleware
```

```text
north-v1  Dock 3  model calls 1
north-v1  Dock 3  model calls 1
south-v1  Dock 5  model calls 2
north-v1  Dock 3  model calls 2
```

The same question has different answers in the two warehouses. Each repeated
North request reuses the first North answer. The counter runs inside the
cache and records two model calls. Move it before the cache to count all four
requests.

In a service, authorize the caller before lookup. Resolve the scope from
trusted context and change its revision when the model, access rules or
warehouse data changes. A blank scope bypasses reuse and still runs the model.

[Source](main.go) · [Guide](../../site/content/docs/middleware.md)
