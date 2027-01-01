<div align="center">

<img src="desktop/src-tauri/icons/128x128@2x.png" width="96" alt="">

# TokenDot

### X-ray your coding agents.

[![Release](https://img.shields.io/github/v/release/710leo/tokendot?include_prereleases&label=release&color=141413)](https://github.com/710leo/tokendot/releases) [![Test](https://img.shields.io/github/actions/workflow/status/710leo/tokendot/test.yml?branch=main&label=test)](https://github.com/710leo/tokendot/actions/workflows/test.yml) [![License](https://img.shields.io/badge/license-Apache--2.0-141413)](LICENSE) [![Platforms](https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux-141413)](#install)

**[What it shows](#what-it-shows)** · **[Supported agents](#supported-agents)** · **[Install](#install)** · **[How it compares](#how-it-compares)** · **[Your data](#your-data)**

English | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md) | [日本語](README.ja.md) | [한국어](README.ko.md)

</div>

See how many tokens 1% of your weekly limit buys with each model, and whether it buys less than it did in the last cycle. TokenDot also shows where your tokens go, which model is slow, and where turns fail or get interrupted, across Claude Code, Codex, Antigravity, Kimi Code, OpenCode and DeepSeek Harness. It is for you if you use these agents every day, especially on a subscription plan.

TokenDot only reads the session files those agents already write on your machine, so there is nothing to put between you and them: no proxy, no hooks, no wrapper commands, no API keys. It needs no account.

![What 1% of weekly quota buys, on the Stats page: each model's total tokens, tokens without cache reads, output and cost per 1% of the weekly limit, and a chart across quota cycles](site/assets/shots/en/limit-yield.webp)

<sub>The screenshots and the animation use the built-in sample data.</sub>

▶ [Watch the 1-minute film](https://tokendot.app/#film), with sound.

TokenDot is a desktop app for macOS, Windows and Linux:

| System | What you get | Install |
| --- | --- | --- |
| macOS 12 or later | A menu bar item with today's tokens, a tray panel and a main window | [Disk image](#macos) |
| Windows 10 or later | A system tray icon, a tray panel and a main window | [Installer](#windows) |
| Linux | A main window and a tray menu | [AppImage](#linux) |

## What it shows

- **What 1% of a weekly limit buys.** For each model, the tokens and the cost at API prices that 1% of the weekly limit bought, compared from one quota cycle to the next: the picture at the top. Codex writes its limits to its session files, so past cycles are there as soon as you install. Claude Code needs [one setup step](#claude-code-plan-limits), and its history starts from then. Only usage on this machine counts, so if the account is also used on other machines or on the web, the numbers come out low. If you often switch models, there may be too few samples to go by. **Share** turns the table into an image: tick the models to include, then save or copy it.

- **Plan limits.** How close you are to the 5-hour and weekly limits, with history, for Codex, Claude Code, Gemini through Antigravity, and Kimi Code; [Supported agents](#supported-agents) says what each needs. A note appears when a global reset of Codex or Gemini limits is announced or has landed, so you know whether to save what is left or use it.

- **Usage and cost.** Where your tokens go: by agent, model, project and origin (interactive use, automation, subagents), with estimated cost at API prices. TokenDot keeps its own history, so charts go back further than the agents' session files.

- **Findings.** Rules flag habits that cost tokens or cause rework, such as using the most expensive model for turns that only read files. Each finding names its sessions and tracks a number for weeks, so you can see whether a change helped.

  ![The Findings page: a prompt cache rebuilt after an idle gap, and a top-tier model used for read-only turns](docs/images/findings.png)

- **Sessions.** What happened inside a session: its turns, requests and tool calls on one timeline. Prompts and replies are read from the agent's own file when you open it, and are not stored.

- **Insights** (optional, off by default). What slows you down, and what to try instead. Each suggestion cites its sessions, and the next report checks whether it helped. Generating a report sends summaries of your last 7 days of sessions to the provider of the `claude` or `codex` command line you pick: see [Your data](#your-data).

- **Speed.** Which model is slow, and since when: turn time, model request time, tool call time and time to first token, as P50 and P90 over time.

  ![The speed section: turn time P50 by model over 30 days](docs/images/speed.png)

- **Quality.** Where things went wrong: interrupted turns, API errors and tool failures, each linked back to the session it happened in.

![A 30-second tour: tokens per day by model, cost, turn time by model, interrupted turns and errors, a session's turns and tool calls, findings, and the tray panel](docs/images/demo.gif)

## Tray panel

<img src="docs/images/tray.png" width="300" align="right" alt="The tray panel: today's tokens and cost, tokens by model, and the Codex and Claude Code plan limits">

Click TokenDot in the menu bar or system tray to see where today stands without opening the main window:

- **Today's usage.** Tokens and estimated cost so far, split by model.
- **Plan limits.** For each agent, the share of the 5-hour and weekly limits used, and the time until each resets.
- **Global resets.** When a global reset of Codex or Gemini limits is announced or has landed, a note appears beside that agent's name. Hover over it for the details.

Claude Code limits need [one setup step](#claude-code-plan-limits), and Kimi Code limits are off by default. Linux has no tray panel: the tray icon opens a menu instead.

<br clear="right">

## Supported agents

TokenDot reads these folders. If you moved an agent's data, set its variable. The last column is where its plan limits come from:

| Agent | Folder | Variable | Plan limits |
| --- | --- | --- | --- |
| Claude Code | `~/.claude/projects/` | `CLAUDE_CONFIG_DIR` | After [one setup step](#claude-code-plan-limits) |
| Codex | `~/.codex/sessions/` | `CODEX_HOME` | From its session files |
| Antigravity | `~/.gemini/antigravity-cli/conversations/` (CLI) and `~/.gemini/antigravity/conversations/` (App) | `AGY_HOME` | Gemini limits, through the installed `agy` command |
| Kimi Code | `~/.kimi-code/sessions/` | `KIMI_CODE_HOME` | Off by default. Turn them on under **Settings → Kimi Code limits** and TokenDot asks Kimi with your Kimi Code login |
| OpenCode | `~/.local/share/opencode/opencode.db` | `XDG_DATA_HOME`, `OPENCODE_DB` | — |
| DeepSeek Harness | `~/.dsh/sessions/` | `DSH_HOME` | — |

Plan limits are the only thing that needs setup. Everything else comes from the files above.

OpenCode is read from version 2.0 on. Sessions kept by OpenCode 1.x appear once OpenCode 2 has started and moved them to its new format.

On first launch TokenDot reads the session files already on disk, which usually takes a few seconds. After that it follows new sessions as the agents write them.

TokenDot only reads these files. It does not change them and does not install hooks. Ideas for other agents are welcome in [Discussions](https://github.com/710leo/tokendot/discussions).

## Install

Each release on the [Releases](https://github.com/710leo/tokendot/releases) page has installers for macOS, Windows and Linux, and a `SHA256SUMS` file to check them against.

### macOS

Requires macOS 12 or later, on Apple silicon or Intel.

1. Download `TokenDot-<version>-universal.dmg` from [Releases](https://github.com/710leo/tokendot/releases). The app is signed and notarized.
2. Open the disk image and drag TokenDot to Applications.
3. Open TokenDot. It appears in the menu bar with today's token count. Click it for the tray panel; right-click it for **Open TokenDot** and **Quit**.

Or install it with [Homebrew](https://brew.sh), in place of steps 1 and 2:

```sh
brew install --cask 710leo/tap/tokendot
```

### Windows

Requires Windows 10 or later, on x64 or ARM64.

1. Download `TokenDot-<version>-windows-x64-setup.exe` from [Releases](https://github.com/710leo/tokendot/releases), or `TokenDot-<version>-windows-arm64-setup.exe` for an ARM64 PC.
2. Run the installer. The installers are not code-signed, so Microsoft Defender SmartScreen may say "Windows protected your PC": click **More info**, then **Run anyway**.
3. Open TokenDot from the Start menu. Click its tray icon for the tray panel; right-click it for **Open TokenDot** and **Quit**.

### Linux

TokenDot for Linux is an AppImage, for x86_64 or ARM64. It is built on Ubuntu 22.04 and needs a distribution at least as recent (glibc 2.35 or later).

1. Download `TokenDot-<version>-linux-x86_64.AppImage` from [Releases](https://github.com/710leo/tokendot/releases), or `TokenDot-<version>-linux-aarch64.AppImage` for ARM64.
2. Make it executable with `chmod +x` and run it. It needs `fusermount` to start, which desktop systems usually have; if it reports that it found none, install the `fuse3` package.

The same page has `.deb` and `.rpm` packages for both architectures. They add TokenDot to the application menu and use the system's WebKitGTK: install one with `sudo apt install ./TokenDot-<version>-linux-amd64.deb` on Debian, Ubuntu and their derivatives, or `sudo dnf install ./TokenDot-<version>-linux-x86_64.rpm` on Fedora.

Linux has no tray panel: the tray icon opens a menu with **Open TokenDot** and **Quit**.

## Command line and Skill (development builds)

The first time you open the desktop app, TokenDot sets up the `tokendot` command. Keep the app open and run `tokendot usage --days 7 --json` to see the last seven days of usage. If your terminal cannot find the command, check **Settings → Command line and Skill** for its full path and PATH instructions.

On a finding or session, click **Copy for agent** and paste the question into Claude Code, Codex or another coding agent. The prompt points to `skills/tokendot/SKILL.md` in TokenDot’s data directory. TokenDot leaves your agent’s settings alone. You can also read the instructions with `tokendot guide`. Anything the agent reads, including session titles and prompts, goes to its provider with the conversation.

## Claude Code plan limits

Claude Code does not write its plan limits to its session files. It passes them to your status line command instead: each time the status line refreshes, the command receives a JSON payload on standard input with how much of the 5-hour and weekly limits is used and when they reset. This is only there for subscription logins, not API keys.

To let TokenDot read it, the status line has to save that payload to a file. The easiest way is to let Claude Code do it: paste this into Claude Code.

```text
Set up my Claude Code status line so that it also saves its input for TokenDot.
1. Find the statusLine setting in ~/.claude/settings.json (or in $CLAUDE_CONFIG_DIR/settings.json if that variable is set).
2. If there is no status line, create ~/.claude/statusline.sh that saves standard input to /tmp/claude-statusline-last.json and prints "Claude Code", make it executable, and set "statusLine": {"type": "command", "command": "~/.claude/statusline.sh"}.
3. If the status line runs a shell script, add these two lines at the top of that script, skipping the first if the script already reads standard input with input=$(cat). Later reads of standard input in the script must use $input instead, because standard input can only be read once.
   input=$(cat)
   printf '%s' "$input" > /tmp/claude-statusline-last.json
4. If it runs anything else (an inline command, an npx package, a script in another language), create a new shell script, ~/.claude/statusline.sh unless that file already exists, that saves standard input the same way and then pipes $input into the original command. Point statusLine at the new script.
Keep what the status line shows exactly as it is, and do not change other settings. Then pipe a small JSON object into the status line command to check that it still runs and that /tmp/claude-statusline-last.json was written, and tell me what you changed.
```

<details>
<summary>Set it up by hand</summary>

Add these two lines at the top of your status line script:

```sh
input=$(cat)
printf '%s' "$input" > /tmp/claude-statusline-last.json
```

If the script already reads standard input with `input=$(cat)`, add only the second line. Anything later in the script that read standard input should use `$input` instead, because standard input can only be read once.

If you have no status line script yet, create `~/.claude/statusline.sh`:

```sh
#!/bin/sh
input=$(cat)
printf '%s' "$input" > /tmp/claude-statusline-last.json
echo "Claude Code"    # whatever you want the status line to show
```

Make it executable with `chmod +x ~/.claude/statusline.sh`, then add this to `~/.claude/settings.json`:

```json
{
  "statusLine": { "type": "command", "command": "~/.claude/statusline.sh" }
}
```

</details>

The limits appear in the tray panel after Claude Code next refreshes its status line. To save the file somewhere else, change the path in your script and enter the same path under **Settings → Claude Code limits**, which also shows whether TokenDot found the file. Without the file, TokenDot only learns about a limit when a request is rejected by it: that limit shows as 100% used, with its reset time.

## How it compares

These popular open source tools overlap with TokenDot in part. TokenDot supports six coding agents today, and focuses on how far your limits go, what is slow and what went wrong.

| | [ccusage](https://github.com/ccusage/ccusage) | [CodexBar](https://github.com/steipete/CodexBar) | [Token Monitor](https://github.com/Javis603/token-monitor) | TokenDot |
| --- | --- | --- | --- | --- |
| Form | Command line tool | Menu bar app for macOS and Linux | Desktop app for macOS, Windows and Linux | Desktop app for macOS, Windows and Linux |
| Shows | Tokens and cost by day, week, month or session, with JSON output | Plan limits, reset times, credits and spend | Tokens, cost, plan limits and sessions, synced across devices | What 1% of a weekly limit buys, tokens and cost, speed over time, interruptions and errors, plan limits, sessions and findings |
| Gets data from | Local files | Logins you already have: OAuth, API keys, browser cookies, command line tools | Local files; logins or API keys for plan limits | Local session files; `agy` for Gemini limits, and your existing login for Kimi Code limits (off by default) |

The comparison is based on each project's README in December 2026.

## Your data

TokenDot's database stores numbers: token counts, costs, durations and error types. To make sessions findable it also keeps each session's title as the agent wrote it, its working directory and the path of its session file. It does not copy prompts or replies into the database. When you open a session, TokenDot reads the conversation from the agent's own file to show it, masks strings that look like secrets, and keeps none of it. The one exception is model analysis, once you turn it on: its session reviews and reports may quote short excerpts of your prompts as evidence, up to 120 characters each. Reviews are deleted after 14 days and reports together with your request details (after 13 months by default), and **Settings → Model analysis → Delete analysis data** removes them at once. Turning model analysis off does not delete them.

### Where data is stored

| System | Folder |
| --- | --- |
| macOS | `~/Library/Application Support/TokenDot/` |
| Windows | `%LOCALAPPDATA%\TokenDot\` |
| Linux | `$XDG_DATA_HOME/tokendot/`, or `~/.local/share/tokendot/` |

The folder holds `tokendot.db`, a SQLite database (with its `-wal` and `-shm` files), and small cache files: `prices.json` if you updated the price list, the reset reminder caches, and the last update check. **Settings → Data** links to a status page that shows the database location and what was read from each agent.

[Export Claude Code token counts by project and model](docs/usage-export.md) without session titles or paths.

Details (requests, turns, tool calls) are kept for 13 months by default, and hourly totals are kept for good, so trends stay intact. Change the retention under **Settings → General**.

### When it connects to the internet

Collection, charts and findings run on your machine. TokenDot connects to the internet only for the following:

| What | When | Where |
| --- | --- | --- |
| Codex global reset reminder | When you open the tray panel and Codex limits exist. On by default; turn it off under **Settings → Codex global reset**. | `codex-reset.com`, with your interface language and time zone |
| Gemini global reset reminder | When you open the tray panel and Gemini limits exist. On by default; turn it off under **Settings → Gemini global reset**. | `nextreset.org` |
| Gemini limits | When you open the tray panel or refresh them | TokenDot runs the installed `agy` command (`agy /usage`), which asks Google with its own login |
| Kimi Code limits | Off by default. Once on, when you open the tray panel or refresh them. | `api.kimi.com`, or the HTTPS `base_url` in Kimi Code's config once you confirm it, with your Kimi Code login |
| Price list | Only when you click **Update built-in prices** under **Settings → Prices** | LiteLLM's price file on GitHub |
| Update check | When you open the tray panel or the main window, at most once a day. On by default; turn it off under **Settings → General**. | `api.tokendot.app`, to see whether a newer version is out, or `api.github.com` when that can't be reached. With the environment variable `DO_NOT_TRACK=1`, TokenDot asks GitHub directly and isn't counted. |
| Release notes | When you click **Review update**, unless the notes are already available. | `github.com`, to read the update manifest for that version. No installer is downloaded by this action. |
| Update download | When you click **Update now**. With **Download updates automatically** on under **Settings → General** (off by default), also as soon as a newer version is found. | `github.com`, for the new version's installer and update manifest. No usage, session or account data is sent. |
| Model analysis | Off by default. Once on, only when you click **Generate report**. | OpenAI or Anthropic, through the `codex` or `claude` command you pick, with its login |

<details>
<summary>What model analysis reads, and who receives it</summary>

Model analysis is off by default, and once on it runs only when you click **Generate report**. It reads the Claude Code and Codex sessions from the last 7 days that you started and that have at least two of your turns: all of them by default, or a sample of 4 to 30. Sessions read before and unchanged since are not sent again.

For each session it sends a summary of up to 8,000 characters: the project name, start time and cost, every prompt you typed (up to 600 characters each), which kinds of tools the agent used and how often, whether it ran checks, and the agent's last words in each turn (up to 300 characters). Strings that look like secrets are masked first, but masking cannot catch everything.

The summaries go through the command line you pick in Settings (`codex` by default, `claude` if Codex is not installed) to its provider, OpenAI or Anthropic, with your existing login, and count against your plan. So Claude Code sessions may be read by OpenAI, and Codex sessions by Anthropic. Before the first report, Settings asks you to confirm the recipient: it lists every session the next report would read and shows any of their summaries exactly as it would be sent. It asks again if the command line changes, including when the default switches to `codex` because you installed Codex, or if the scope widens from a sample to all sessions.

</details>

## Uninstall

For development builds, first choose **Settings → Command line and Skill → Remove command** if that button is present, including for Homebrew installations. Removing the app’s data below also removes the Skill.

<details>
<summary>macOS</summary>

1. Quit TokenDot: right-click the menu bar item and choose **Quit**.
2. Delete `/Applications/TokenDot.app`.
3. Delete the data and the app's settings:

   ```sh
   rm -rf ~/Library/Application\ Support/TokenDot
   rm -rf ~/Library/WebKit/com.tokendot.desktop ~/Library/Caches/com.tokendot.desktop
   rm -f ~/Library/Preferences/com.tokendot.desktop.plist
   ```

If you installed it with Homebrew, `brew uninstall --zap --cask tokendot` does all three steps.

</details>

<details>
<summary>Windows</summary>

1. Quit TokenDot: right-click the tray icon and choose **Quit**.
2. Uninstall TokenDot under **Settings → Apps**.
3. Delete `%LOCALAPPDATA%\TokenDot\` and `%LOCALAPPDATA%\com.tokendot.desktop\`.

</details>

<details>
<summary>Linux</summary>

1. Quit TokenDot from its tray menu.
2. Remove the package you installed, or delete the AppImage.
3. Delete `~/.local/share/tokendot/` (or `$XDG_DATA_HOME/tokendot/`), and `~/.local/share/com.tokendot.desktop/` and `~/.cache/com.tokendot.desktop/` if they exist.

</details>

If you set up Claude Code plan limits, also undo that change: remove the two lines from your status line script, or, if a new script was created to wrap your original status line command, point `statusLine` back at that command and delete the script. Then delete the file it saved. You can ask Claude Code to do this too.

TokenDot adds no login items, background services or hooks, and the agents' own files are left as they were.

## Development

`make test` runs the Go and web unit tests, and `cd web && pnpm dev` runs the interface against sample data.

### Build from source

You need Go 1.26 or later, Node.js 22.13 or later, pnpm 11 and Rust 1.80 or later, plus what Tauri needs on your system ([Tauri prerequisites](https://v2.tauri.app/start/prerequisites/)): the Xcode Command Line Tools on macOS, the Microsoft C++ Build Tools and WebView2 on Windows, and WebKitGTK and related packages on Linux. pnpm and rustup switch to the versions the repository pins (`packageManager`, `rust-toolchain.toml`) and download them on first use. The build uses `make` and `bash`; on Windows, run it from a shell that has both, such as MSYS2.

```sh
make desktop
```

The result is in `desktop/src-tauri/target/release/bundle/`: an app and a disk image on macOS, an `.msi` and a setup `.exe` on Windows, and `.deb`, `.rpm` and `.AppImage` packages on Linux.

## Feedback

Questions and ideas go in [Discussions](https://github.com/710leo/tokendot/discussions), bugs in [Issues](https://github.com/710leo/tokendot/issues). If a number looks wrong, the status page under **Settings → Data** shows what was read from each agent, which helps when reporting it. Report security problems privately, as described in [SECURITY.md](SECURITY.md).

Pull requests for bug fixes and documentation are welcome. For new features, interface changes or support for another agent, please open an issue or start a discussion first so we can agree on the direction before you write the code.

## Disclaimer

TokenDot is an independent project. It is not affiliated with, endorsed by or sponsored by Anthropic, OpenAI, Google, Moonshot AI, DeepSeek or the makers of OpenCode. Claude Code, Codex, Antigravity, Gemini, Kimi Code, OpenCode and DeepSeek Harness are names or trademarks of their owners, used here only to say which tools TokenDot reads.

Costs are estimates at API list prices, not what your plan or invoice charges. DeepSeek models get DeepSeek's half price outside its weekday peak hours; Chinese public holidays, which DeepSeek also bills at half price, are priced as ordinary days. The global reset reminders come from [codex-reset.com](https://codex-reset.com/) and [NextReset](https://nextreset.org/), independent community sites; they are not official schedules.

## License

TokenDot is licensed under the [Apache License 2.0](LICENSE). The built-in price list (`internal/pricing/builtin.json`) is derived from [LiteLLM](https://github.com/BerriAI/litellm)'s model price file, which is MIT licensed; see [NOTICE](NOTICE). The installers also contain third-party Go modules, Rust crates and npm packages, listed with their licenses in [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES). The Linux AppImage also contains system libraries from Ubuntu (GTK, WebKitGTK and others) under their own licenses, mostly the LGPL; the image lists them in `usr/lib/TokenDot/SYSTEM_LIBRARIES`.
