# Third-party notices

`THIRD_PARTY_NOTICES` at the repository root lists the third-party code that
TokenDot's installers contain, with each component's version, license and
license text. `notices.py` generates it. Run `make notices` after changing
`go.mod`, `desktop/src-tauri/Cargo.lock` or `web/pnpm-lock.yaml`, and commit
the result. Without dependency changes, regenerating gives the same file.

## What it covers

- Go modules linked into `./cmd/tokendot` for darwin, linux and windows on
  amd64 and arm64 (`go list -deps`, with `CGO_ENABLED=0` as in the release
  build), and the Go standard library.
- Rust crates in the desktop shell's dependency graph for the six targets in
  `about.toml`, found by cargo-about. Build dependencies count, because build
  scripts and proc macros generate code that ends up in the binary;
  dev-dependencies do not.
- npm packages bundled into the web interface: the production dependencies of
  `web/` (`pnpm licenses list --prod`).

License texts are the license files at the root of each module, package or
crate. For a crate offered under several licenses, cargo-about takes the first
one in `accepted` in `about.toml`. When a crate has no file for that license,
`notices.py` uses the crate's other license files, and if it has none, keeps
the license's standard text and reports the crate. Texts that differ only in
whitespace are printed once.

## Requirements

Go, a Rust toolchain with cargo, pnpm 11 and Python 3. On the first run the
script installs two pinned tools into `~/.cache/tokendot/tools` (or
`$XDG_CACHE_HOME/tokendot/tools`), so it needs network access then:

- cargo-about 0.9.3
- `identify_license` from github.com/google/licenseclassifier/v2 v2.0.0, which
  names the license of each text that no package metadata declares

The versions are set at the top of `notices.py`. A new version can change the
output, so bump them on purpose and read the diff.

## Review

The script writes the file and then lists on stderr the components that need
a decision before a release:

- a license that is not on the `PERMISSIVE` list in `notices.py` (MPL, LGPL,
  GPL and the like);
- a license text the classifier cannot identify;
- a component that ships no license file, so only the standard text is shown.

`SKIP_FILES` in `notices.py` lists license files left out on purpose, each with
the reason.
