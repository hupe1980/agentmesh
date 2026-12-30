#!/usr/bin/env bash
# Install the same Linux build in CI and the development container.
set -euo pipefail

version=0.23.6
arch=$(uname -m)
case "$arch" in
  x86_64) digest=8f5132b3522412d04e395e0b25f6d68613ad272a873e54a2b3ebf664873024a4 ;;
  aarch64) digest=266448fffbf7c7004ca399d0e76dd699541771096d8a42aede98cebe2a029d02 ;;
  *) echo "Unsupported Linux architecture $arch" >&2; exit 1 ;;
esac
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
archive="zola-v${version}-${arch}-unknown-linux-gnu.tar.gz"
curl --fail --silent --show-error --location --retry 3 \
  "https://github.com/getzola/zola/releases/download/v$version/$archive" -o "$work/zola.tar.gz"
echo "$digest  $work/zola.tar.gz" | sha256sum --check
tar -xzf "$work/zola.tar.gz" -C "$work" zola
install -Dm755 "$work/zola" "${1:-/usr/local/bin}/zola"
