#!/usr/bin/env bash
# Builds the x86_64 Windows or Linux installers for a release and copies them
# to dist/ under the names the release page uses. On Windows, run it from Git
# Bash. macOS releases go through release-macos.sh (make dmg) instead.
#
# Environment:
#   TOKENDOT_VERSION  version for the core and the file names (default: tauri.conf.json)
set -euo pipefail

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

desktop="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
root="$(cd "$desktop/.." && pwd)"
# Call scripts through $BASH: on Windows a bare `bash` can resolve to WSL's.
version="${TOKENDOT_VERSION:-$("$BASH" "$desktop/scripts/release-version.sh")}"

triple="$(rustc -vV | sed -n 's/^host: //p')"
case "$triple" in
  x86_64-pc-windows-msvc) os=windows; bundles=nsis,msi; ext=.exe ;;
  x86_64-unknown-linux-gnu) os=linux; bundles=deb,rpm,appimage; ext= ;;
  *) fail "release-bundle.sh builds x86_64 Windows or Linux installers; this host is $triple." ;;
esac

# The steps of `make web`, inlined because Windows runners have no make.
(cd "$root/web" && pnpm install --frozen-lockfile && pnpm build)
webui="$root/internal/webui/dist"
shopt -s dotglob nullglob
for entry in "$webui"/*; do
  [[ "${entry##*/}" == .gitkeep ]] || rm -rf "$entry"
done
shopt -u dotglob nullglob
cp -R "$root/web/dist/." "$webui/"

TAURI_ENV_TARGET_TRIPLE="$triple" TOKENDOT_VERSION="$version" "$BASH" "$desktop/scripts/prepare-sidecar.sh"
reported="$("$desktop/src-tauri/binaries/tokendot-$triple$ext" version)"
[[ "$reported" == "$version" ]] || fail "The core reports version $reported, expected $version."

# Remove earlier bundles so each pattern below matches this build only.
bundle="$desktop/src-tauri/target/release/bundle"
rm -rf "$bundle"
(
  cd "$desktop"
  unset CARGO_TARGET_DIR CARGO_BUILD_TARGET TAURI_ENV_TARGET_TRIPLE
  pnpm install --frozen-lockfile
  pnpm tauri build --bundles "$bundles"
)

mkdir -p "$root/dist"
take() {
  local dir="$1" pattern="$2" name="$3" found
  shopt -s nullglob
  # shellcheck disable=SC2206 # the pattern is meant to glob
  found=("$dir"/$pattern)
  shopt -u nullglob
  [[ ${#found[@]} == 1 ]] || fail "Expected one $pattern in $dir, found ${#found[@]}."
  cp -f "${found[0]}" "$root/dist/$name"
  printf 'Built dist/%s\n' "$name"
}
case "$os" in
  windows)
    take "$bundle/nsis" '*-setup.exe' "TokenDot-$version-windows-x64-setup.exe"
    take "$bundle/msi" '*.msi' "TokenDot-$version-windows-x64.msi"
    ;;
  linux)
    take "$bundle/appimage" '*.AppImage' "TokenDot-$version-linux-x86_64.AppImage"
    take "$bundle/deb" '*.deb' "TokenDot-$version-linux-amd64.deb"
    take "$bundle/rpm" '*.rpm' "TokenDot-$version-linux-x86_64.rpm"
    ;;
esac
