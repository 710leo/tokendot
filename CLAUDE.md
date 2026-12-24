# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

TokenDot has three parts: a Go core (`cmd/tokendot`, `internal/`) that reads Claude Code, Codex, Antigravity, Kimi Code, OpenCode and DeepSeek Harness sessions into SQLite and serves an HTTP API; a React interface (`web/`) that the core embeds; and a Tauri shell (`desktop/`) that runs the core as a sidecar.

## Commands

- `make test`: `go vet`, `go test ./...`, then the web typecheck and vitest.
- `make core` embeds whatever is in `internal/webui/dist`. Run `make web` first (or `make build`), or the binary serves a stale or empty interface.
- `make desktop` builds the web interface, the core sidecar and the Tauri app. If TokenDot is already running, the single-instance plugin hands a new launch to the running app and the new one exits. Quit it first: `osascript -e 'tell application id "com.tokendot.desktop" to quit'`.
- `cd web && pnpm e2e` builds with `--mode e2e` and runs `e2e/check.mjs` against the mock API in headless Chrome. It is slow and prints PASS/FAIL per check (check names are in Chinese). Run it only when the user asks.
- Run the unit tests after every change: `make test`, or `cd web && pnpm typecheck && pnpm test` when only `web/` changed.
- After finishing a change and passing the unit tests, reinstall the desktop app on this Mac without being asked, so the user can try it: `make desktop`, then `osascript -e 'tell application id "com.tokendot.desktop" to quit'`, `/bin/rm -rf /Applications/TokenDot.app`, `ditto desktop/src-tauri/target/release/bundle/macos/TokenDot.app /Applications/TokenDot.app` and `open /Applications/TokenDot.app`. Build before quitting, so the app is down only while it is replaced, and check that `tokendot-desktop` and its `tokendot serve` are running afterwards.
- `cd web && pnpm build:e2e && node e2e/readme-images.mjs` re-records the README images in `docs/images/` from the sample data: a demo GIF per interface language (needs ffmpeg) and the tray, findings and speed screenshots. Run it when the interface those images show changes.
- `cd web && pnpm dev` runs the interface against the mock API (`web/mock/`). Set `TOKENDOT_API=http://127.0.0.1:<port>` to proxy a real `tokendot serve`.
- `tokendot serve` and `tokendot doctor` default to the user's real database. Pass `--data-dir <temp dir>` when experimenting.
- `tokendot usage`, `sessions`, `stats`, `findings`, `changes`, `compare`, `eval` and `guide` are the command line for the user's coding agents. They call the running core over HTTP and find it through `serve.json` in the data directory. Their `--json` output is a public contract with a `schema_version`. `internal/agentkit/SKILL.md` teaches agents to use them and has to change with them; `tokendot guide` prints it.
- Use pnpm (v11), not npm or yarn. The Makefile installs with `--frozen-lockfile`.
- Every tool version is exact and lives in one file, which CI and the release scripts read: Go in the `go` directive of `go.mod` (`go mod edit -go=<x.y.z>`), Node.js in `.node-version`, pnpm in `packageManager` of `web/package.json` and `desktop/package.json` (the same value with its `+sha512.` hash, which corepack checks; run `corepack use pnpm@<x.y.z>` in both directories), Rust in `channel` of `rust-toolchain.toml` (rustup installs it on first use; `release-macos.sh` adds the two Apple targets). `.github/actions/setup` installs them in CI. Release builds restore no cache, and cargo runs with `--locked` there.
- Workflows use no third-party actions, because the release job holds the signing secrets: only `./.github/actions/...` and GitHub's own `actions/*` pinned to a full commit SHA with the version in a comment (`@<sha> # v7.0.1`). To update one, resolve the release tag to its commit (`gh api repos/actions/<name>/git/ref/tags/<tag>`, and for an annotated tag follow `object.url` to the commit) and change every reference. `python3 tools/check-pins.py` checks all of this and runs in test.yml.
- Run `make notices` after changing `go.mod`, `desktop/src-tauri/Cargo.lock` or `web/pnpm-lock.yaml`: it regenerates `THIRD_PARTY_NOTICES` and lists on stderr any license that needs a decision.
- Releases: pushing a tag `v*` (pre-release tags like `v0.1.0-beta` work) runs `.github/workflows/release.yml`, which builds the Windows and Linux installers for x86_64 and ARM64 (each on a runner of that architecture) and writes a draft GitHub release. It builds and signs macOS too once the `APPLE_*` signing secrets exist. `tauri.conf.json` keeps a plain `MAJOR.MINOR.PATCH` that must match the tag. Running the workflow by hand builds chosen systems as artifacts only.
- Until then the macOS image is built locally with `make dmg TAG=v<version> NOTARY_PROFILE=<name>` (once the tag exists locally it refuses unless `HEAD` is the tagged commit) and added to the draft with `make dmg-upload TAG=v<version>`, in either order with CI; both merge into the release's `SHA256SUMS`. Never hand-run `tauri build` for a release: `release-macos.sh` remaps local paths and checks signatures and notarization. `MACOS_UNSIGNED=1 make dmg` skips notarization and signs ad hoc, as a build check named `-unsigned` that is never released. Never commit notary profile names or signing identities.
- In-app update: the Windows installers, the AppImages and the macOS app as a `.app.tar.gz` are also the update files, signed with the key whose public half is `plugins.updater.pubkey` in `tauri.conf.json`. `desktop/scripts/sign-update.sh` signs them in a CI step of its own (secrets `TAURI_SIGNING_PRIVATE_KEY` and `TAURI_SIGNING_PRIVATE_KEY_PASSWORD`; a tag push fails without them) and in `make dmg-upload`. `release-publish.sh` checks every `.sig` and, once the draft holds all six update files, writes `latest.json`, which the app reads from the latest published release. Losing the key leaves every installed copy unable to update in the app. `TOKENDOT_UPDATE_FEED` (core) and `TOKENDOT_UPDATER_ENDPOINT` (shell, https in release builds) point the update check and the updater elsewhere for testing; `DO_NOT_TRACK=1` makes the core skip the feed and ask GitHub.

## Specs and contracts

- `design/` (gitignored, local only; in Chinese) holds the design specs: `implementation-plan.md` covers the data model, parsing rules and APIs, `ui-design.md` covers the interface and `design-spec.md` its colors, sizes and components, and `usage-redesign.md` covers the statistics page. Code comments do not cite them: the repository is public and `design/` is not in it. When a change alters a documented rule or interface, update the doc when present locally.
- Contract files: `internal/model`, `internal/store/schema.sql` plus `migrate_NNN.sql`, `internal/store/contract.go` and `internal/ingest/contract.go`. `web/src/lib/api-types.ts` mirrors the Go contract types field for field.
- A new API endpoint or field also needs the mock in `web/mock/`, which serves both `pnpm dev` and e2e. Chinese text in the mock's sample data needs an English version in `web/mock/english.ts` and a version in each `web/mock/samples/<lang>.json` (Traditional Chinese, Japanese, Korean), used when the interface is in that language; `english.test.ts` checks that none is missed.
- Schema change: add the next `migrate_NNN.sql` and append it to `migrations` in `internal/store/store.go`. Never edit an existing migration.
- Parsing change: bump the adapter's `Version()` (`internal/adapter/*/`), so stored files are re-read.
- Codex compresses its older sessions to `.jsonl.zst` in place. `internal/ingest` treats that as a rename, and offsets count uncompressed bytes. Open a Codex file with `codex.Open`, never `os.Open`.
- `internal/changes` notes when instruction files (`AGENTS.md`, `CLAUDE.md`, `GEMINI.md`) change. It stores a hash and times, never the content, and skips the folders macOS guards.
- Dependencies point one way. `adapter/*`, `pricing` and `project` depend only on `model` within the repo. Adapters never touch TokenDot's database, and `store` knows no agent's file format.
- The database stores numbers, titles and paths, never prompt or response text, except that model analysis reviews and reports may quote prompt excerpts of up to 120 characters. Session content is read from the agent's file on request, masked and not kept. Eval sets are the exception on disk: requests, code snapshots, diffs and judge reasons are files under `evals/` in the data directory, and the user can delete them in the settings.
- The command line has its own token, which opens only routes marked `cli: true` in `internal/api`; everything else answers `user_only`. Approving tasks, blind votes, allowing re-runs and deleting stay with the user, so never mark those. The one write about findings it has, `POST /findings/{id}/adopt`, refuses once the user decided.
- An eval contestant must not reach the answer: the original repository, TokenDot's data directory and the agents' session folders are denied in `internal/evals/contestant.go`, and the snapshot is a new repository with one commit. Keep it that way when adding a command line.
- `tokendot serve` reserves the first stdout line for the listening notice, which the desktop shell parses. Logs go to stderr. The shell writes the interface's token to stdin (`--token-stdin`): never put it in the arguments, where every program of the user can read it.

## Store performance (modernc SQLite, pure Go)

- Over about 100k rows, reading rows and aggregating in Go beats `GROUP BY` in SQL.
- `requests` and `tool_calls` have no `turn_id` index. To get a turn's spans, scan by `ts` range and match `turn_id` in Go instead of joining on `turn_id`.

## Frontend

- No component, chart, router or i18n libraries. Styles are plain CSS (`styles/tokens.css`, `styles/app.css`) whose values follow `design/design-spec.md`. Class names come from the first mockup (`design/mockups/tokendot-ui.html`), and rules it did not have are marked `Added:`. Clay (`--clay`) is a shape mark only, never text, a number, a button fill or a chart mark. Charts are hand-written SVG.
- The interface languages are English, Simplified Chinese (`zh`), Traditional Chinese (`zh-Hant`), Japanese (`ja`) and Korean (`ko`): `LANGS` in `src/lib/format.ts`, `Languages` in `internal/insight`, `LANGS` in the desktop shell. Every user-visible string goes in every file in `src/locales/`, with the same keys and placeholders (`locales.test.ts` checks this). The website has a folder per language and the README a file per language; keep their facts in step.
- Page state lives in the URL hash. Default values are left out of it.
- No formatter is configured. Match the surrounding code: 2-space indent, single quotes, long lines.
- `window.scrollTo` returns a Promise in recent Chrome. In a `useEffect`, write `() => { window.scrollTo(0, 0); }` with braces, or React calls the result as a cleanup and the page unmounts.
- macOS is case-insensitive: never add files whose names differ only in case (e.g. `shell.ts` next to `Shell.tsx`).

## Tests

- `testdata/` holds redacted real sessions, and `testdata/expected.json` comes from an independent Python reference (`make fixtures`). Before committing fixtures, run the three leak checks in `tools/fixtures/README.md`.
- Tests of the `internal/insight` runner must never use the real `$SHELL`. A login shell finds the real `claude`/`codex` and sends real requests, so swap in a fake script. The same goes for `internal/evals`: its tests use the fake `Runner` in `helpers_test.go`.

## Repository

- The repository is public. Never commit absolute home-directory paths, private repository names, or personal usage numbers. Docs state measured results as ratios.
- Commit messages are in English: a subject line, then a body that describes the user-visible change.
