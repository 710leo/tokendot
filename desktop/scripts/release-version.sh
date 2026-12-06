#!/usr/bin/env bash
# Prints the release version for a tag: v1.2.3 gives 1.2.3, v1.2.3-beta gives
# 1.2.3-beta. Fails unless the tag's MAJOR.MINOR.PATCH equals the version in
# tauri.conf.json, which stays plain MAJOR.MINOR.PATCH because the MSI bundler
# rejects pre-release parts. Without a tag it prints the tauri.conf.json version.
set -euo pipefail

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

conf="$(cd "$(dirname "${BASH_SOURCE[0]}")/../src-tauri" && pwd)/tauri.conf.json"
core="$(node -p 'require(process.argv[1]).version' "$conf")"
[[ "$core" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] ||
  fail "tauri.conf.json has version $core; it must be MAJOR.MINOR.PATCH with no pre-release part."

if [[ $# == 0 ]]; then
  printf '%s\n' "$core"
  exit 0
fi

tag="$1"
version="${tag#v}"
[[ "$tag" == v* && "$version" =~ ^([0-9]+\.[0-9]+\.[0-9]+)(-[0-9A-Za-z.-]+)?$ ]] ||
  fail "Tag $tag is not v<MAJOR>.<MINOR>.<PATCH>, optionally followed by -<pre-release>."
[[ "${BASH_REMATCH[1]}" == "$core" ]] ||
  fail "Tag $tag is version ${BASH_REMATCH[1]}, but tauri.conf.json says $core."
printf '%s\n' "$version"
