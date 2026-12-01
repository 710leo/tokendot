#!/usr/bin/env bash
# Builds the Go core for the target Tauri is building, at the path that
# bundle.externalBin expects: src-tauri/binaries/tokendot-<rust target triple>.
set -euo pipefail

desktop="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
root="$(cd "$desktop/.." && pwd)"

# Tauri sets TAURI_ENV_TARGET_TRIPLE when it runs build hooks; a plain
# `pnpm build` runs this before Tauri starts, so fall back to the host.
triple="${TAURI_ENV_TARGET_TRIPLE:-$(rustc -vV | sed -n 's/^host: //p')}"

sidecar="$desktop/src-tauri/binaries/tokendot"
out="$sidecar-$triple"
if [[ "$triple" == universal-apple-darwin ]]; then
  # Tauri builds the Rust app for each architecture before bundling the universal app.
  TAURI_ENV_TARGET_TRIPLE=aarch64-apple-darwin bash "${BASH_SOURCE[0]}"
  TAURI_ENV_TARGET_TRIPLE=x86_64-apple-darwin bash "${BASH_SOURCE[0]}"
  lipo -create "$sidecar-aarch64-apple-darwin" "$sidecar-x86_64-apple-darwin" -output "$out"
  echo "prepare-sidecar: $out"
  exit 0
fi

case "$triple" in
  aarch64-apple-darwin)       goos=darwin  goarch=arm64 ;;
  x86_64-apple-darwin)        goos=darwin  goarch=amd64 ;;
  x86_64-pc-windows-msvc)     goos=windows goarch=amd64 ;;
  aarch64-pc-windows-msvc)    goos=windows goarch=arm64 ;;
  x86_64-unknown-linux-gnu)   goos=linux   goarch=amd64 ;;
  aarch64-unknown-linux-gnu)  goos=linux   goarch=arm64 ;;
  *) echo "prepare-sidecar: unsupported target $triple" >&2; exit 1 ;;
esac

ext=""
[ "$goos" = windows ] && ext=".exe"

version="${TOKENDOT_VERSION:-$(git -C "$root" describe --tags --always --dirty 2>/dev/null || echo dev)}"
out+="$ext"
mkdir -p "$(dirname "$out")"

# The core uses pure-Go SQLite, so it cross-compiles without cgo.
cd "$root"
CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
  go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$out" ./cmd/tokendot

echo "prepare-sidecar: $out ($version)"
