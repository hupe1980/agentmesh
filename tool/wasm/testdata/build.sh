#!/usr/bin/env bash
# Build the six guest fixtures used by the WASM integration tests.
set -euo pipefail
cd "$(dirname "$0")"
rustup target add wasm32-unknown-unknown
cargo build --locked --workspace --release --target wasm32-unknown-unknown --target-dir "$PWD/target"
for module in simple_math network_attempt timeout_bomb memory_bomb filesystem_escape non_deterministic; do
  cp "target/wasm32-unknown-unknown/release/$module.wasm" "$module.wasm"
done
