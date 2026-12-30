// Package wasm runs Go tools backed by WebAssembly modules using wazero.
// A compiled module is shared across calls. Each call uses a fresh guest
// instance, a deadline and a linear memory budget. The host supplies no
// network or filesystem mounts. See the calculator in examples/wasm_tool
// for the required memory, allocation, execution and result exports.
package wasm
