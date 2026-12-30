+++
title = "Middleware"
description = "Separate run validation, node instrumentation, model retries and tool authorization."
weight = 80
[extra]
group = "Build agents"
example = "middleware"
+++

## Choose a boundary

| Scope | Agent option | Example use |
| --- | --- | --- |
| Whole run | `WithRunMiddleware` | Establish a request trace |
| Node | `WithNodeMiddleware` | Measure step latency |
| Model | `WithModelMiddleware` | Retry a transient provider failure |
| Tool | `WithToolMiddleware` | Authorize or meter an action |

Wrap the iterator itself when measuring a run. Timing just the call to `Run`
measures construction of a lazy iterator.

## Retry before output

Model retry middleware can retry failures before output. Once any response has
been yielded, a later error is terminal. Honor the context during backoff.
Only retry external actions with an explicit idempotency strategy.

## Scope caches

Model caching uses serialized message content and a distinct namespace per
wrapped executor. Streaming, schema and tool-enabled requests bypass this
cache. Keep a separate cache per authorization scope. A context-only identity
is outside the cache key. Cache only pure tool calls and clear the cache as
part of its host-managed lifecycle.
