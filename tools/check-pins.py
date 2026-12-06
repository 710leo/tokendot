#!/usr/bin/env python3
"""Fails when a CI build could run something that is not pinned.

The rules, each a plain text match:

- Every `uses:` under .github/ is a local action (./...) or one of GitHub's
  own actions/* pinned to a 40-character commit SHA, with the version in a
  comment: `uses: actions/checkout@<sha> # v7.0.1`.
- No workflow or action names a tool version: no `node-version:`,
  `go-version:`, `version:` or `toolchain:` with a literal value, no
  `@stable`-style ref, no `rustup default` or `rustup toolchain install <name>`.
  Versions live in the files below.
- .node-version, the channel in rust-toolchain.toml and the go directive in
  go.mod are exact MAJOR.MINOR.PATCH versions.
- web/package.json and desktop/package.json name the same exact pnpm, with
  its sha512 hash, in packageManager.

Run from anywhere: python3 tools/check-pins.py
"""

import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent

USES = re.compile(r"^\s*(?:-\s+)?uses:\s*(\S+)(.*)$")
PINNED = re.compile(r"actions/[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_./-]+)?@[0-9a-f]{40}")
VERSION_COMMENT = re.compile(r"\s+# v\d+(\.\d+)*\s*")
FLOATING = [
    (re.compile(r"^\s*(?:-\s+)?(?:node-version|go-version|version|toolchain):\s*(?!\$\{\{)\S"),
     "a tool version belongs in .node-version, go.mod, packageManager or rust-toolchain.toml"),
    (re.compile(r"@(?:stable|beta|nightly|latest|main|master)\b"), "a floating ref"),
    (re.compile(r"\brustup\s+(?:default|update)\b|\brustup\s+toolchain\s+install\s+[a-z0-9]"),
     "rustup picks a toolchain; rust-toolchain.toml names it"),
    (re.compile(r"^\s*check-latest:\s*true"), "check-latest resolves the newest version"),
]
EXACT = re.compile(r"\d+\.\d+\.\d+")
PACKAGE_MANAGER = re.compile(r"pnpm@\d+\.\d+\.\d+\+sha512\.[0-9a-f]{128}")


def main():
    errors = []

    files = sorted(p for p in (ROOT / ".github").rglob("*") if p.suffix in (".yml", ".yaml"))
    for path in files:
        rel = path.relative_to(ROOT)
        for number, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
            where = f"{rel}:{number}"
            if line.lstrip().startswith("#"):
                continue
            m = USES.match(line)
            if m:
                ref, rest = m.group(1).strip("'\""), m.group(2)
                if ref.startswith("./"):
                    pass
                elif not PINNED.fullmatch(ref):
                    errors.append(f"{where}: {ref}: use a local action or actions/*@<commit SHA>")
                elif not VERSION_COMMENT.fullmatch(rest):
                    errors.append(f"{where}: {ref}: add the version as a comment, like '# v1.2.3'")
            for pattern, reason in FLOATING:
                if pattern.search(line):
                    errors.append(f"{where}: {line.strip()}: {reason}")

    node = (ROOT / ".node-version").read_text(encoding="utf-8").strip()
    if not EXACT.fullmatch(node):
        errors.append(f".node-version: {node!r} is not an exact version")

    toolchain = (ROOT / "rust-toolchain.toml").read_text(encoding="utf-8")
    m = re.search(r'^channel\s*=\s*"([^"]*)"', toolchain, re.M)
    if not m or not EXACT.fullmatch(m.group(1)):
        errors.append("rust-toolchain.toml: channel is not an exact version")

    gomod = (ROOT / "go.mod").read_text(encoding="utf-8")
    m = re.search(r"^go\s+(\S+)", gomod, re.M)
    if not m or not EXACT.fullmatch(m.group(1)):
        errors.append("go.mod: the go directive is not an exact version")

    managers = {}
    for project in ("web", "desktop"):
        data = json.loads((ROOT / project / "package.json").read_text(encoding="utf-8"))
        managers[project] = value = data.get("packageManager", "")
        if not PACKAGE_MANAGER.fullmatch(value):
            errors.append(f"{project}/package.json: packageManager {value!r} is not pnpm@<x.y.z>+sha512.<hash>")
    if managers["web"] != managers["desktop"]:
        errors.append("web/package.json and desktop/package.json name different packageManager values")

    for error in errors:
        print(error, file=sys.stderr)
    if errors:
        sys.exit(1)
    print(f"check-pins: {len(files)} workflow and action files, the version files and packageManager are pinned.")


if __name__ == "__main__":
    main()
