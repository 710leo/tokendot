#!/usr/bin/env bash
# Builds and verifies a Developer ID release for macOS: the disk image, and the
# same app as a .app.tar.gz for the in-app update.
#
# Environment:
#   NOTARY_PROFILE      notarytool keychain profile (required unless MACOS_UNSIGNED=1)
#   TOKENDOT_VERSION    version for the core and the file name (default: tauri.conf.json)
#   MACOS_ARCH          universal (default) or arm64
#   MACOS_UNSIGNED=1    ad hoc signature, no notarization: a build check that is never released
#
# Needs rustup: it installs the Rust release in rust-toolchain.toml and the
# Apple targets the build needs. pnpm comes from the packageManager field.
set -euo pipefail

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

case "${MACOS_UNSIGNED:-}" in
  '') unsigned= ;;
  1) unsigned=1 ;;
  *) fail 'MACOS_UNSIGNED must be 1 or unset.' ;;
esac

[[ -n "$unsigned" || -n "${NOTARY_PROFILE:-}" ]] ||
  fail 'Set NOTARY_PROFILE. To create a profile, run: xcrun notarytool store-credentials <name> ...'

[[ "$(uname -s)" == Darwin ]] || fail 'make dmg requires a Mac.'

arch="${MACOS_ARCH:-universal}"
case "$arch" in
  universal)
    target=universal-apple-darwin; architectures=(arm64 x86_64)
    rust_targets=(aarch64-apple-darwin x86_64-apple-darwin)
    ;;
  arm64) target=aarch64-apple-darwin; architectures=(arm64); rust_targets=(aarch64-apple-darwin) ;;
  *) fail 'MACOS_ARCH must be universal or arm64.' ;;
esac

if [[ -z "$unsigned" ]]; then
  identity="${SIGN_IDENTITY:-}"
  if [[ -z "$identity" ]]; then
    identity="$(security find-identity -v -p codesigning | awk -F'"' '/Developer ID Application/ {print $2; exit}')"
  fi
  [[ -n "$identity" ]] || fail 'No Developer ID Application signing identity found in the keychain.'
fi

desktop="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
root="$(cd "$desktop/.." && pwd)"
version="${TOKENDOT_VERSION:-$(plutil -extract version raw "$desktop/src-tauri/tauri.conf.json")}"

# Install the pinned toolchain if it is missing, with the standard library for
# each architecture, then check that it is the one cargo will run.
command -v rustup > /dev/null ||
  fail 'make dmg needs rustup to install the Rust release in rust-toolchain.toml. See https://rustup.rs'
rust_version="$(sed -n 's/^channel = "\(.*\)"$/\1/p' "$root/rust-toolchain.toml")"
(
  cd "$root"
  rustup toolchain install --no-self-update
  rustup target add "${rust_targets[@]}"
)
rustc_version="$(cd "$desktop/src-tauri" && rustc --version)"
[[ "$rustc_version" == "rustc $rust_version "* ]] ||
  fail "rust-toolchain.toml pins Rust $rust_version, but the build would use $rustc_version. Is RUSTUP_TOOLCHAIN set?"

work="$(mktemp -d /private/tmp/tokendot-release.XXXXXX)"
trap 'rm -rf "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# Use a fresh Cargo target directory so an existing local app bundle stays intact.
target_dir="$work/target"

make -C "$root" web
(
  cd "$desktop"
  pnpm install --frozen-lockfile
  # The release uses the login keychain and performs notarization below.
  unset APPLE_CERTIFICATE APPLE_CERTIFICATE_PASSWORD APPLE_SIGNING_IDENTITY
  unset APPLE_ID APPLE_PASSWORD APPLE_TEAM_ID APPLE_API_KEY APPLE_API_ISSUER APPLE_API_KEY_PATH
  unset CARGO_BUILD_TARGET TAURI_ENV_TARGET_TRIPLE
  # The update signing key stays out of the build; sign-update.sh signs afterwards.
  unset TAURI_SIGNING_PRIVATE_KEY TAURI_SIGNING_PRIVATE_KEY_PATH TAURI_SIGNING_PRIVATE_KEY_PASSWORD
  # rustc embeds source paths in panic messages. Remap the ones under the home
  # directory so the binary does not carry the builder's user name.
  # CARGO_ENCODED_RUSTFLAGS separates flags with 0x1f, so paths may contain spaces.
  cargo_home="${CARGO_HOME:-$HOME/.cargo}"
  rustup_home="${RUSTUP_HOME:-$HOME/.rustup}"
  sep=$'\x1f'
  rustflags="--remap-path-prefix=$cargo_home=/cargo${sep}--remap-path-prefix=$rustup_home=/rustup"
  rustflags+="${sep}--remap-path-prefix=$work=/build${sep}--remap-path-prefix=$root=/tokendot"
  unset RUSTFLAGS
  TAURI_ENV_TARGET_TRIPLE="$target" TOKENDOT_VERSION="$version" pnpm prepare-sidecar
  # Unsigned builds give Tauri no identity; the bundle is signed ad hoc below.
  [[ -n "$unsigned" ]] || export APPLE_SIGNING_IDENTITY="$identity"
  # Tauri passes what follows `--` to each cargo build (both architectures of a
  # universal build); --locked fails instead of updating Cargo.lock.
  CARGO_ENCODED_RUSTFLAGS="$rustflags" CARGO_TARGET_DIR="$target_dir" \
    pnpm tauri build --target "$target" --bundles app -- --locked
)

app="$target_dir/$target/release/bundle/macos/TokenDot.app"
shell_binary="$app/Contents/MacOS/tokendot-desktop"
sidecar="$app/Contents/MacOS/tokendot"
bundle_id=com.tokendot.desktop

for binary in "$shell_binary" "$sidecar"; do
  if grep -aFq "$HOME/" "$binary"; then
    fail "${binary##*/} contains paths under $HOME."
  fi
done

signature_ok() {
  local details
  details="$(codesign -dv --verbose=4 --arch "$2" "$1" 2>&1)" || return 1
  grep -q '^Authority=Developer ID Application:' <<<"$details" &&
    grep -Eq '^TeamIdentifier=[A-Z0-9]+$' <<<"$details" &&
    grep -Eq '^CodeDirectory .*flags=[^ ]*[(,]runtime[,)]' <<<"$details" &&
    grep -q '^Timestamp=.' <<<"$details"
}

signatures_ok() {
  local cpu
  for cpu in "${architectures[@]}"; do
    signature_ok "$sidecar" "$cpu" && signature_ok "$shell_binary" "$cpu" || return 1
  done
}

app_identifier_ok() {
  local details
  details="$(codesign -dv --verbose=4 "$app" 2>&1)" || return 1
  grep -Fxq "Identifier=$bundle_id" <<<"$details"
}

if [[ -n "$unsigned" ]]; then
  # Apple silicon runs only signed code, so sign ad hoc: the sidecar first,
  # then the app around it. Gatekeeper still blocks a downloaded copy.
  codesign --force --sign - "$sidecar"
  codesign --force --sign - --identifier "$bundle_id" "$app"
  for binary in "$shell_binary" "$sidecar"; do
    for cpu in "${architectures[@]}"; do
      lipo "$binary" -verify_arch "$cpu" || fail "Missing architecture in ${binary##*/} ($cpu)."
    done
  done
else
  if signatures_ok && app_identifier_ok; then
    printf '%s\n' 'Tauri signing passed the Developer ID and hardened runtime checks.'
  else
    printf '%s\n' 'Tauri signing did not pass all checks. Re-signing the sidecar and app.'
    codesign --force --options runtime --timestamp --sign "$identity" "$sidecar"
    codesign --force --options runtime --timestamp --sign "$identity" --identifier "$bundle_id" "$app"
  fi

  for binary in "$shell_binary" "$sidecar"; do
    for cpu in "${architectures[@]}"; do
      lipo "$binary" -verify_arch "$cpu" || fail "Missing architecture in ${binary##*/} ($cpu)."
      signature_ok "$binary" "$cpu" || fail "Developer ID signature check failed for ${binary##*/} ($cpu)."
      printf '%s (%s)\n' "${binary##*/}" "$cpu"
      codesign -dv --verbose=4 --arch "$cpu" "$binary" 2>&1 |
        grep -E '^(Authority=Developer ID Application:|TeamIdentifier=|CodeDirectory |Timestamp=)'
    done
  done
fi
app_identifier_ok || fail "Expected signing identifier $bundle_id."
codesign --verify --deep --strict --all-architectures "$app"

notarize() {
  local artifact="$1" id status result=0
  # Keep the output, including the submission ID, if the wait times out.
  xcrun notarytool submit "$artifact" --keychain-profile "$NOTARY_PROFILE" \
    --wait --timeout 20m --no-progress 2>&1 | tee "$work/notary.out" || result=$?
  id="$(awk '/^[[:space:]]*id: / {print $2; exit}' "$work/notary.out")"
  status="$(sed -n 's/^[[:space:]]*status: //p' "$work/notary.out" | tail -n 1)"
  if [[ "$result" == 0 && "$status" == Accepted ]]; then
    printf '%s: %s (%s)\n' "${artifact##*/}" "$status" "$id"
    return
  fi
  if [[ -n "$id" ]]; then
    if [[ "$status" != 'In Progress' ]]; then
      xcrun notarytool log "$id" --keychain-profile "$NOTARY_PROFILE" || true
    fi
    fail "Notarization did not finish with Accepted for ${artifact##*/}. Submission ID: $id"
  fi
  fail "Notarization failed for ${artifact##*/} before a submission ID was returned."
}

if [[ -z "$unsigned" ]]; then
  ditto -c -k --keepParent "$app" "$work/TokenDot.zip"
  notarize "$work/TokenDot.zip"
  xcrun stapler staple "$app"
fi

mkdir "$work/staging"
ditto "$app" "$work/staging/TokenDot.app"
ln -s /Applications "$work/staging/Applications"
filename="TokenDot-$version-$arch${unsigned:+-unsigned}.dmg"
dmg="$work/$filename"
hdiutil create -volname TokenDot -srcfolder "$work/staging" -format UDZO "$dmg"
if [[ -z "$unsigned" ]]; then
  codesign --force --timestamp --sign "$identity" "$dmg"
  notarize "$dmg"
  xcrun stapler staple "$dmg"
fi

gatekeeper_check() {
  local output result=0
  output="$(spctl -a -vv "$@" 2>&1)" || result=$?
  printf '%s\n' "$output"
  [[ "$result" == 0 ]] &&
    grep -q ': accepted$' <<<"$output" &&
    grep -Fxq 'source=Notarized Developer ID' <<<"$output"
}

if [[ -z "$unsigned" ]]; then
  xcrun stapler validate "$app"
  xcrun stapler validate "$dmg"
fi
hdiutil verify "$dmg"
if [[ -z "$unsigned" ]]; then
  gatekeeper_check -t exec "$app" || fail 'Gatekeeper rejected the notarized app.'
  gatekeeper_check -t open --context context:primary-signature "$dmg" ||
    fail 'Gatekeeper rejected the notarized disk image.'
fi

# The in-app update gets the same stapled app, packed with TokenDot.app as the
# one top-level entry, which is how the updater unpacks it. Extended attributes
# and AppleDouble files stay out. sign-update.sh signs it: `make dmg-upload`
# locally, a step of its own in CI.
update="TokenDot-$version-$arch.app.tar.gz"
if [[ -z "$unsigned" ]]; then
  COPYFILE_DISABLE=1 tar --no-xattrs --no-mac-metadata -czf "$work/$update" -C "$(dirname "$app")" TokenDot.app
fi

# Publish the verified image and write the checksum for the stapled bytes. An
# earlier build's update file goes first, so it is never left beside this image.
mkdir -p "$root/dist"
[[ -n "$unsigned" ]] || rm -f "$root/dist/$update" "$root/dist/$update.sig"
(cd "$work" && shasum -a 256 "$filename" > "$filename.sha256")
mv -f "$dmg" "$root/dist/$filename"
mv -f "$work/$filename.sha256" "$root/dist/$filename.sha256"
printf 'Built %s and %s.sha256\n' "$root/dist/$filename" "$root/dist/$filename"
if [[ -z "$unsigned" ]]; then
  mv -f "$work/$update" "$root/dist/$update"
  printf 'Built %s\n' "$root/dist/$update"
fi
