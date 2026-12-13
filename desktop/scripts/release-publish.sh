#!/usr/bin/env bash
# Adds files to the draft GitHub release for a tag and merges their lines into
# the release's SHA256SUMS, creating the draft first if there is none. The CI
# release job and `make dmg-upload` both call it, so either can run first; do
# not run them at the same moment, since each rewrites SHA256SUMS.
#
# Usage: release-publish.sh <tag> <file>...
# Needs an authenticated gh. Set GH_REPO=<owner>/<repo> to pick the repository.
set -euo pipefail

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

[[ $# -ge 2 ]] || fail 'Usage: release-publish.sh <tag> <file>...'
tag="$1"
shift
scripts="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
version="$("$BASH" "$scripts/release-version.sh" "$tag")"
for file in "$@"; do
  [[ -f "$file" ]] || fail "No such file: $file"
  [[ "${file##*/}" != SHA256SUMS ]] || fail 'SHA256SUMS is written by this script.'
done
command -v gh >/dev/null || fail 'Install the GitHub CLI (gh) and run gh auth login.'

tmp="${TMPDIR:-/tmp}"
work="$(mktemp -d "${tmp%/}/tokendot-publish.XXXXXX")"
trap 'rm -rf "$work"' EXIT

# The release body, used only when this script creates the draft. A body the
# maintainer has edited is kept on later runs.
# shellcheck disable=SC1111 # the Chinese text uses Chinese quotation marks
notes() {
  local v="$version"
  cat <<EOF
## What's changed

- (Fill this in before publishing.)

## Download

| System | File |
| --- | --- |
| macOS 12 or later, Apple silicon or Intel | \`TokenDot-$v-universal.dmg\` |
| Windows, x64 | \`TokenDot-$v-windows-x64-setup.exe\` |
| Windows, ARM64 | \`TokenDot-$v-windows-arm64-setup.exe\` |
| Linux, x86_64 | \`TokenDot-$v-linux-x86_64.AppImage\` |
| Linux, ARM64 | \`TokenDot-$v-linux-aarch64.AppImage\` |

The same app in other formats:

| For | File |
| --- | --- |
| Tools that deploy MSI packages on Windows | \`TokenDot-$v-windows-x64.msi\`, \`TokenDot-$v-windows-arm64.msi\` |
| Debian, Ubuntu and derivatives | \`TokenDot-$v-linux-amd64.deb\`, \`TokenDot-$v-linux-arm64.deb\` |
| Fedora and other RPM-based systems | \`TokenDot-$v-linux-x86_64.rpm\`, \`TokenDot-$v-linux-aarch64.rpm\` |

The macOS image is signed and notarized by Apple. The Windows installers are not code-signed, so Microsoft Defender SmartScreen may say "Windows protected your PC": click **More info**, then **Run anyway**. Make the AppImage executable (\`chmod +x\`) before running it. The Linux files need glibc 2.35 or later (Ubuntu 22.04 or newer).

\`SHA256SUMS\` lists the checksum of every file: \`shasum -a 256 -c SHA256SUMS --ignore-missing\`.

---

## 更新内容

- （发布前填写。）

## 下载

| 系统 | 文件 |
| --- | --- |
| macOS 12 及以上，Apple 芯片或 Intel 芯片 | \`TokenDot-$v-universal.dmg\` |
| Windows，x64 | \`TokenDot-$v-windows-x64-setup.exe\` |
| Windows，ARM64 | \`TokenDot-$v-windows-arm64-setup.exe\` |
| Linux，x86_64 | \`TokenDot-$v-linux-x86_64.AppImage\` |
| Linux，ARM64 | \`TokenDot-$v-linux-aarch64.AppImage\` |

同一个应用的其他格式：

| 用途 | 文件 |
| --- | --- |
| Windows 上用部署工具批量安装 | \`TokenDot-$v-windows-x64.msi\`、\`TokenDot-$v-windows-arm64.msi\` |
| Debian、Ubuntu 及衍生版 | \`TokenDot-$v-linux-amd64.deb\`、\`TokenDot-$v-linux-arm64.deb\` |
| Fedora 等用 RPM 的发行版 | \`TokenDot-$v-linux-x86_64.rpm\`、\`TokenDot-$v-linux-aarch64.rpm\` |

macOS 安装包已签名并通过 Apple 公证。Windows 安装程序没有代码签名，SmartScreen 可能提示“Windows 已保护你的电脑”，点 **更多信息**，再点 **仍要运行** 即可。AppImage 下载后先用 \`chmod +x\` 加上可执行权限再运行。Linux 的文件需要 glibc 2.35 及以上（Ubuntu 22.04 或更新版本）。

\`SHA256SUMS\` 列出了每个文件的校验和，可以用 \`shasum -a 256 -c SHA256SUMS --ignore-missing\` 核对。
EOF
}

# Only "release not found" means there is no release yet; other errors stop here.
if is_draft="$(gh release view "$tag" --json isDraft --jq .isDraft 2>"$work/view.err")"; then
  [[ "$is_draft" == true ]] ||
    fail "Release $tag is already published. Turn it back into a draft on GitHub to change its files."
  printf 'Updating the draft release %s.\n' "$tag"
elif grep -q 'release not found' "$work/view.err"; then
  notes > "$work/notes.md"
  prerelease=false
  [[ "$version" != *-* ]] || prerelease=true
  gh release create "$tag" --draft --verify-tag --title "TokenDot $version" \
    --notes-file "$work/notes.md" --prerelease="$prerelease"
else
  cat "$work/view.err" >&2
  fail "Could not look up the release for $tag."
fi

gh release upload "$tag" "$@" --clobber

sha256() {
  if command -v sha256sum >/dev/null; then sha256sum "$@"; else shasum -a 256 "$@"; fi
}

# Replace the lines of the files just uploaded and keep the others, such as the
# macOS image's line when CI runs after `make dmg-upload`.
touch "$work/old"
assets="$(gh release view "$tag" --json assets --jq '.assets[].name')"
if grep -Fxq SHA256SUMS <<<"$assets"; then
  gh release download "$tag" --pattern SHA256SUMS --dir "$work/download"
  mv -f "$work/download/SHA256SUMS" "$work/old"
fi
for file in "$@"; do printf '%s\n' "${file##*/}"; done > "$work/names"
{
  awk 'NR == FNR { skip[$0] = 1; next } NF && !($2 in skip)' "$work/names" "$work/old"
  for file in "$@"; do (cd "$(dirname "$file")" && sha256 "${file##*/}"); done
} | LC_ALL=C sort -k 2 > "$work/SHA256SUMS"
gh release upload "$tag" "$work/SHA256SUMS" --clobber
printf 'SHA256SUMS for %s:\n' "$tag"
cat "$work/SHA256SUMS"
