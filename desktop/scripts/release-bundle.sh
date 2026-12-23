#!/usr/bin/env bash
# Builds the Windows or Linux installers for a release, for the architecture
# of the machine it runs on (x86_64 or ARM64), and copies them to dist/ under
# the names the release page uses. On Windows, run it from Git Bash. macOS
# releases go through release-macos.sh (make dmg) instead.
#
# On Linux it bundles the AppImage twice: the second time with the notices of
# the system libraries the first one holds (tools/licenses/appimage.py), and
# then checks the AppImage in dist/.
#
# The installer (Windows) and the AppImage (Linux) are also the in-app update
# files; sign them with sign-update.sh after this script.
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

# rustup installs the release rust-toolchain.toml pins on first use; check
# that nothing overrides it.
rust_version="$(sed -n 's/^channel = "\(.*\)"$/\1/p' "$root/rust-toolchain.toml")"
rustc_version="$(cd "$desktop/src-tauri" && rustc --version)"
[[ "$rustc_version" == "rustc $rust_version "* ]] ||
  fail "rust-toolchain.toml pins Rust $rust_version, but the build would use $rustc_version."

triple="$(rustc -vV | sed -n 's/^host: //p')"
# Each file name carries the architecture the way its format spells it: x64
# and arm64 on Windows, x86_64 and aarch64 for AppImage and rpm, amd64 and
# arm64 for deb.
case "$triple" in
  x86_64-pc-windows-msvc) os=windows; arch=x64 ;;
  aarch64-pc-windows-msvc) os=windows; arch=arm64 ;;
  x86_64-unknown-linux-gnu) os=linux; arch=x86_64; deb_arch=amd64 ;;
  aarch64-unknown-linux-gnu) os=linux; arch=aarch64; deb_arch=arm64 ;;
  *) fail "release-bundle.sh builds Windows or Linux installers on x86_64 or ARM64; this host is $triple." ;;
esac
case "$os" in
  windows) bundles=nsis; ext=.exe ;;
  linux) bundles=deb,rpm,appimage; ext= ;;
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
if [[ "$os" == linux ]]; then
  # Tauri downloads AppRun with mode 0770. linuxdeploy can preserve it as
  # AppRun.wrapped, which ordinary users cannot run on a root-owned mount.
  # Seed the project-local tools directory (tauri.linux.conf.json) with
  # the same launcher at 0755 before either AppImage is built.
  case "$arch" in
    x86_64) sha256=f30140a43a0a59e46db21bdefdf749b9e9f2c6946e92afabbacf98b8ae73fb4f ;;
    aarch64) sha256=072f17c0895a85c490282fe5395c5007e5fc75da727e553b3b8fb680feb11578 ;;
  esac
  mkdir -p "$bundle"
  launcher="AppRun-$arch"
  curl -fsSL --retry 3 "https://github.com/tauri-apps/binary-releases/releases/download/apprun-old/$launcher" -o "$bundle/$launcher"
  printf '%s  %s\n' "$sha256" "$bundle/$launcher" | sha256sum -c -
  install -Dm755 "$bundle/$launcher" "$desktop/src-tauri/target/.tauri/$launcher"
fi
# The update signing key stays out of the build: sign-update.sh signs the
# files in dist/ afterwards.
unset TAURI_SIGNING_PRIVATE_KEY TAURI_SIGNING_PRIVATE_KEY_PATH TAURI_SIGNING_PRIVATE_KEY_PASSWORD
(
  cd "$desktop"
  unset CARGO_TARGET_DIR CARGO_BUILD_TARGET TAURI_ENV_TARGET_TRIPLE
  pnpm install --frozen-lockfile
  # Tauri passes what follows `--` to cargo build; --locked fails instead of
  # updating Cargo.lock.
  pnpm tauri build --bundles "$bundles" -- --locked
)

# Prints the one file in directory $1 that matches the glob $2.
only() {
  local found
  shopt -s nullglob
  # shellcheck disable=SC2206 # the pattern is meant to glob
  found=("$1"/$2)
  shopt -u nullglob
  [[ ${#found[@]} == 1 ]] || fail "Expected one $2 in $1, found ${#found[@]}."
  printf '%s\n' "${found[0]}"
}

if [[ "$os" == linux ]]; then
  # The bundler copies GTK, WebKitGTK and other system libraries from this
  # machine into the AppImage. Find the Ubuntu packages they come from, then
  # bundle the AppImage again with those packages' copyright files and license
  # texts and a list of the packages. The app is built, so this only bundles:
  # `tauri bundle` runs no cargo build and takes no cargo arguments.
  notices="$desktop/src-tauri/target/release/appimage-notices"
  rm -rf "$notices"
  first="$(only "$bundle/appimage" '*.AppImage')"
  python3 "$root/tools/licenses/appimage.py" collect "$first" "$notices"
  (
    cd "$desktop"
    unset CARGO_TARGET_DIR CARGO_BUILD_TARGET TAURI_ENV_TARGET_TRIPLE
    pnpm tauri bundle --bundles appimage --config "$notices/tauri.conf.json"
  )
fi

mkdir -p "$root/dist"
take() {
  local file
  file="$(only "$1" "$2")"
  cp -f "$file" "$root/dist/$3"
  printf 'Built dist/%s\n' "$3"
}
case "$os" in
  windows)
    take "$bundle/nsis" '*-setup.exe' "TokenDot-$version-windows-$arch-setup.exe"
    ;;
  linux)
    take "$bundle/appimage" '*.AppImage' "TokenDot-$version-linux-$arch.AppImage"
    take "$bundle/deb" '*.deb' "TokenDot-$version-linux-$deb_arch.deb"
    take "$bundle/rpm" '*.rpm' "TokenDot-$version-linux-$arch.rpm"
    # Open the AppImage that is released and fail unless every file in it is
    # accounted for, the notices are in, and it holds the same files as the
    # first one apart from them.
    python3 "$root/tools/licenses/appimage.py" check "$root/dist/TokenDot-$version-linux-$arch.AppImage" \
      --same-files "$notices/files.tsv"
    ;;
esac
