+++
title = "WebAssembly tools"
description = "Run a compiled tool in a fresh wazero guest for each call with a deadline, linear memory cap and bounded result."
weight = 180
[extra]
group = "Runtime"
example = "wasm_tool"
+++

## Set a budget

```go
policy := wasm.DefaultSandboxPolicy()
policy.Timeout = 2 * time.Second
policy.MaxMemory = 32 << 20
policy.MaxOutputSize = 64 << 10
calc, err := wasm.NewWASMTool(ctx, "count", "Count packed items", guest,
    wasm.WithPolicy(policy), wasm.WithSchema(schema))
```

Check `err`, then arrange `calc.Close(ctx)` when the host is done. A memory
budget smaller than the module minimum fails at compilation. The cap rounds
down to 64 KiB pages. Result JSON and redirected output streams each have
a byte limit. The timeout covers startup, input allocation, execution and
result extraction. Check `errors.Is(err, context.DeadlineExceeded)`.
Compilation is a separate host cost.

## Implement the guest interface

Export linear memory and the functions `allocate(size)`, `execute(ptr, length)`,
`get_result_ptr()` and `get_result_len()`. Input and returned data are UTF-8 JSON.
[The calculator](https://github.com/hupe1980/agentmesh/blob/v0.3.0/examples/wasm_tool/src/lib.rs) demonstrates this interface.

## Know the boundary

The host supplies no filesystem mounts or network connections. Compilation,
host-side JSON handling and external writers still consume host resources.
Set an independent limit on concurrent invocations, verify module provenance
and grant only the actions your application intends to expose.
