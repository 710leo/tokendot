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

## System libraries in the Linux AppImage

The `.deb` and `.rpm` hold only TokenDot's own files, but Tauri's AppImage
bundler (linuxdeploy and its GTK plugin) copies GTK, WebKitGTK and about two
hundred other libraries, modules and data files from the build machine into the
AppImage. `appimage.py` accounts for them.

Before either build, `desktop/scripts/release-bundle.sh` downloads Tauri's
AppRun, checks its SHA-256 and installs it in `target/.tauri/` with mode
`0755`. Tauri's default `0770` can leave ordinary users unable to run the
root-owned `AppRun.wrapped` in the mounted image. The Linux job then runs:

1. `appimage.py collect <first AppImage> <dir>` puts every file of the image in
   one of three groups: TokenDot's own (`OURS`), written by the bundling tools
   (`TOOLING`, each entry with what writes it), or copied from an installed
   Ubuntu package, found by name and place in the dpkg database and, for ELF
   files, by build ID. It writes the packages' copyright files, the license
   texts they refer to under `/usr/share/common-licenses`, the list
   `SYSTEM_LIBRARIES`, and a Tauri configuration that adds these through
   `bundle.linux.appimage.files`.
2. `tauri bundle --bundles appimage --config <dir>/tauri.conf.json` bundles the
   AppImage again with them.
3. `appimage.py check <AppImage in dist/> --same-files <dir>/files.tsv` opens
   the released file and fails unless every file is accounted for, every
   listed package has its copyright file, every license text those refer to is
   there, and the image holds the same files as the first one. It also checks
   that everyone can read and execute both launchers and both TokenDot binaries.

Both commands fail on a file in no group, on one that two installed files
could have supplied, and on a copy that differs from the installed file in more
than the tools are known to change (the RUNPATH, and `/usr` in WebKitGTK's
library). Run them only on the Ubuntu machine that built the image: they read
its dpkg database. A new file that a tool writes goes in `TOOLING` with what
writes it and, if it is code, the project and license in `PROJECTS`.
