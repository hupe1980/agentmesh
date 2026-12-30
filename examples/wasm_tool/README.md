# Run a Rust calculator in WebAssembly

The Go host loads `calculator.wasm` and calls it with valid expressions and invalid
input. Check for 4, 53, 25 and a guest error. Set `OPENAI_API_KEY` to also let a model
call the same tool. The direct calls run offline.

Run from the repository root.

```sh
go run ./examples/wasm_tool
```

To rebuild the included guest from [Rust source](src/lib.rs), run `(cd
examples/wasm_tool && bash build.sh)` with Docker or a Rust toolchain and rustup. The
guest exports allocation, execution and result functions. Each call gets fresh linear
memory. Configure deadline, memory and output limits according to the workload.

[Source](main.go) · [Guide](../../site/content/docs/wasm-sandboxing.md)
