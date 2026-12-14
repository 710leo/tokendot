#!/usr/bin/env bash
# Signs update files for the app's in-app update: `tauri signer sign` writes
# <file>.sig next to each file, and each signature is then checked against the
# public key in src-tauri/tauri.conf.json, the key the app checks updates with.
#
# The private key is TAURI_SIGNING_PRIVATE_KEY (the key itself, as the release
# workflow passes it from a secret) or else the file TOKENDOT_UPDATER_KEY
# (default ~/.tauri/tokendot-updater.key). Its password is
# TAURI_SIGNING_PRIVATE_KEY_PASSWORD or else, on a Mac, the password of the
# keychain item TOKENDOT_UPDATER_KEYCHAIN (default tokendot-updater-key).
#
# Usage: sign-update.sh <file>...
set -euo pipefail

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

[[ $# -ge 1 ]] || fail 'Usage: sign-update.sh <file>...'
scripts="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
desktop="$(cd "$scripts/.." && pwd)"

# Native paths for the Windows programs below when this runs in Git Bash.
native() {
  if command -v cygpath >/dev/null; then cygpath -w "$1"; else printf '%s\n' "$1"; fi
}

files=()
for file in "$@"; do
  [[ -f "$file" ]] || fail "No such file: $file"
  files+=("$(cd "$(dirname "$file")" && pwd)/${file##*/}")
done

unset TAURI_SIGNING_PRIVATE_KEY_PATH
if [[ -z "${TAURI_SIGNING_PRIVATE_KEY:-}" ]]; then
  unset TAURI_SIGNING_PRIVATE_KEY
  key="${TOKENDOT_UPDATER_KEY:-$HOME/.tauri/tokendot-updater.key}"
  [[ -f "$key" ]] || fail "No update signing key: set TAURI_SIGNING_PRIVATE_KEY, or put the key in $key."
  export TAURI_SIGNING_PRIVATE_KEY_PATH="$key"
fi
if [[ -z "${TAURI_SIGNING_PRIVATE_KEY_PASSWORD:-}" ]]; then
  item="${TOKENDOT_UPDATER_KEYCHAIN:-tokendot-updater-key}"
  command -v security >/dev/null ||
    fail 'Set TAURI_SIGNING_PRIVATE_KEY_PASSWORD to the password of the update signing key.'
  TAURI_SIGNING_PRIVATE_KEY_PASSWORD="$(security find-generic-password -s "$item" -w)" ||
    fail "No keychain item $item holds the update signing key's password. Set TAURI_SIGNING_PRIVATE_KEY_PASSWORD instead."
  export TAURI_SIGNING_PRIVATE_KEY_PASSWORD
fi

for file in "${files[@]}"; do
  rm -f "$file.sig"
  (cd "$desktop" && pnpm -s tauri signer sign "$(native "$file")" > /dev/null)
  [[ -s "$file.sig" ]] || fail "tauri signer wrote no signature for $file."
  node "$(native "$scripts/update-manifest.mjs")" verify "$(native "$file")" "$(native "$file.sig")"
done
