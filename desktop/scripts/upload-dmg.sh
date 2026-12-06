#!/usr/bin/env bash
# Adds the signed and notarized macOS image built by `make dmg TAG=<tag>` to the
# draft GitHub release for the tag, creating the draft if CI has not yet.
# Usage: make dmg-upload TAG=v1.2.3
set -euo pipefail

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

tag="${1:-}"
[[ -n "$tag" ]] || fail 'Usage: make dmg-upload TAG=v<version>'
scripts="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$scripts/../.." && pwd)"
version="$("$BASH" "$scripts/release-version.sh" "$tag")"
dmg="$root/dist/TokenDot-$version-universal.dmg"

[[ -f "$dmg" ]] ||
  fail "dist/${dmg##*/} is missing. Build it first: make dmg TAG=$tag NOTARY_PROFILE=<name>"
# Only the notarized image goes on the release page; MACOS_UNSIGNED builds are
# named differently, and this also catches a copied or renamed file.
xcrun stapler validate "$dmg" >/dev/null ||
  fail "dist/${dmg##*/} has no notarization ticket. Rebuild it: make dmg TAG=$tag NOTARY_PROFILE=<name>"

exec "$BASH" "$scripts/release-publish.sh" "$tag" "$dmg"
