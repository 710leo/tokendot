<div align="center">

<img src="desktop/src-tauri/icons/128x128@2x.png" width="96" alt="">

# TokenDot

[![Release](https://img.shields.io/github/v/release/710leo/tokendot?include_prereleases&label=release&color=141413)](https://github.com/710leo/tokendot/releases) [![Test](https://img.shields.io/github/actions/workflow/status/710leo/tokendot/test.yml?branch=main&label=test)](https://github.com/710leo/tokendot/actions/workflows/test.yml) [![License](https://img.shields.io/badge/license-Apache--2.0-141413)](LICENSE) [![Platforms](https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux-141413)](#install)

English | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md) | [日本語](README.ja.md) | [한국어](README.ko.md)

</div>

TokenDot shows how you use coding agents: tokens, estimated cost, speed, errors and plan limits for Claude Code, Codex, Antigravity, Kimi Code, OpenCode and DeepSeek Harness. It only reads the session files those agents already write on your machine, so there is nothing to put between you and them: no proxy, no hooks, no wrapper commands, no API keys. It has no server and no account. Usage stats are computed on your machine, and session text leaves it only if you turn on the optional Insights ([Your data](#your-data)).

![A 30-second tour: tokens per day by model, cost, turn time by model, interrupted turns and errors, a session's turns and tool calls, findings, and the tray panel](docs/images/demo.gif)

TokenDot is a desktop app for macOS, Windows and Linux:

| System | What you get | Install |
| --- | --- | --- |
| macOS 12 or later | A menu bar item with today's tokens, a tray panel and a main window | [Disk image](#macos) |
| Windows (x64) | A system tray icon, a tray panel and a main window | [Installer](#windows) |
| Linux (x86_64) | A main window and a tray menu | [AppImage, .deb or .rpm](#linux) |

<sub>The animation and screenshots use the built-in sample data.</sub>

## What it shows

- **Usage and cost.** Where your tokens go: by agent, model, project and origin (interactive use, automation, subagents), with estimated cost at API prices. TokenDot keeps its own history, so charts go back further than the agents' session files.
- **Speed.** Which model is slow, and since when: turn time, model request time, tool call time and time to first token, as P50 and P90 over time.
- **Quality.** Where things went wrong: interrupted turns, API errors and tool failures, each linked back to the session it happened in.
- **Plan limits.** How close you are to the 5-hour and weekly limits, with history, for Codex, Claude Code ([needs one step](#claude-code-plan-limits)), Gemini through Antigravity, and Kimi Code (off by default).
- **Global reset reminders.** A note when a global reset of Codex or Gemini limits is announced or has landed, so you know whether to save what is left or use it. Either reminder can be turned off.
- **Sessions.** What happened inside a session: its turns, requests and tool calls on one timeline. Prompts and replies are read from the agent's own file when you open it, and are not stored.
- **Findings.** Rules flag habits that cost tokens or cause rework, such as using the most expensive model for turns that only read files. Each finding names its sessions and tracks a number for weeks, so you can see whether a change helped.
- **Insights** (optional, off by default). What slows you down, and what to try instead. When you generate a report, the `claude` or `codex` command line you pick reads summaries of your last 7 days of sessions (all eligible ones by default, or a sample) and sends them to its provider. Each suggestion cites its sessions, and the next report checks whether it helped. See [Your data](#your-data).

![The Findings page: a prompt cache rebuilt after an idle gap, and a top-tier model used for read-only turns](docs/images/findings.png)

![The speed section: turn time P50 by model over 30 days](docs/images/speed.png)

## Tray panel

<img src="docs/images/tray.png" width="300" align="right" alt="The tray panel: today's tokens and cost, tokens by model, and the Codex and Claude Code plan limits">

Click TokenDot in the menu bar, or its tray icon on Windows, to see where today stands without opening the main window:

- **Today's usage.** Tokens and estimated cost so far, split by model.
- **Plan limits.** For each agent, the share of the 5-hour and weekly limits used, and the time until each resets.
- **Global resets.** When a global reset of Codex or Gemini limits is announced or has landed, a note appears beside that agent's name. Hover over it for the details. The news comes from codex-reset.com and NextReset, community sites that track the announcements.

Claude Code limits need [one setup step](#claude-code-plan-limits), and Kimi Code limits are off by default. Linux has no tray panel: the tray icon opens a menu instead.

<br clear="right">

## How it compares

Two popular open source tools cover parts of this:

- [ccusage](https://github.com/ryoppippi/ccusage) is a command line tool. It reads the local files of about 20 coding agents and reports tokens and cost by day, week, month or session, with JSON output. It suits quick reports in a terminal and scripts.
- [CodexBar](https://github.com/steipete/CodexBar) is a menu bar app for macOS and Linux. It shows plan limits and reset times for about 100 AI providers, using logins you already have: OAuth, API keys, browser cookies and command line tools.

TokenDot supports six agents today and goes further into each one:

- It keeps its own history in SQLite, so charts go back further than the session files the agents keep.
- It measures speed (turn time, model request time, tool call time, time to first token) and quality (interrupted turns, API errors, tool failures), by model and over time.
- It shows each session's turns, model requests and tool calls on a timeline, and links errors back to the sessions they happened in.
- Its findings point out habits that cost tokens and follow a number for weeks afterwards.
- It tells you when a global reset of Codex or Gemini limits is announced or has landed, right beside the limit it resets.
- Nothing to install into your agents. It reads files they already write, with no proxy, hooks, wrapper commands, API keys or browser cookies. The one optional step, for Claude Code plan limits, is a status line change that Claude Code can make for you.

The comparison is based on each project's README in December 2026.

## Install

Each release on the [Releases](https://github.com/710leo/tokendot/releases) page has installers for macOS, Windows and Linux, and a `SHA256SUMS` file to check them against.

### macOS

Requires macOS 12 or later, on Apple silicon or Intel.

1. Download `TokenDot-<version>-universal.dmg` from [Releases](https://github.com/710leo/tokendot/releases). The app is signed and notarized.
2. Open the disk image and drag TokenDot to Applications.
3. Open TokenDot. It appears in the menu bar with today's token count. Click it for the tray panel; right-click it for **Open TokenDot** and **Quit**.

### Windows

The installers are for 64-bit (x64) Windows.

1. Download `TokenDot-<version>-windows-x64-setup.exe` from [Releases](https://github.com/710leo/tokendot/releases). `TokenDot-<version>-windows-x64.msi` installs the same app, for tools that deploy MSI packages.
2. Run the installer. The installers are not code-signed, so Microsoft Defender SmartScreen may say "Windows protected your PC": click **More info**, then **Run anyway**.
3. Open TokenDot from the Start menu. Click its tray icon for the tray panel; right-click it for **Open TokenDot** and **Quit**.

### Linux

The packages are for x86_64. They are built on Ubuntu 22.04 and need a distribution at least as recent (glibc 2.35 or later). Download one from [Releases](https://github.com/710leo/tokendot/releases):

- Debian, Ubuntu and their derivatives: `TokenDot-<version>-linux-amd64.deb`, installed with `sudo apt install ./TokenDot-<version>-linux-amd64.deb`.
- Fedora and other RPM-based systems: `TokenDot-<version>-linux-x86_64.rpm`, installed with `sudo dnf install ./TokenDot-<version>-linux-x86_64.rpm` on Fedora.
- Any other distribution: `TokenDot-<version>-linux-x86_64.AppImage`. Make it executable with `chmod +x` and run it. AppImages need FUSE 2 (`libfuse2`).

Linux has no tray panel: the tray icon opens a menu with **Open TokenDot** and **Quit**.

### Build from source

You need Go 1.26 or later, Node.js 22.13 or later, pnpm 11 and Rust 1.80 or later, plus what Tauri needs on your system ([Tauri prerequisites](https://v2.tauri.app/start/prerequisites/)): the Xcode Command Line Tools on macOS, the Microsoft C++ Build Tools and WebView2 on Windows, and WebKitGTK and related packages on Linux. pnpm and rustup switch to the versions the repository pins (`packageManager`, `rust-toolchain.toml`) and download them on first use. The build uses `make` and `bash`; on Windows, run it from a shell that has both, such as MSYS2.

```sh
make desktop
```

The result is in `desktop/src-tauri/target/release/bundle/`: an app and a disk image on macOS, an `.msi` and a setup `.exe` on Windows, and `.deb`, `.rpm` and `.AppImage` packages on Linux.

### What TokenDot reads

On first launch TokenDot reads the session files already on disk, which usually takes a few seconds. After that it follows new sessions as the agents write them.

TokenDot reads these folders. Set the variable in the last column if you moved an agent's data:

| Agent | Folder | Variable |
| --- | --- | --- |
| Claude Code | `~/.claude/projects/` | `CLAUDE_CONFIG_DIR` |
| Codex | `~/.codex/sessions/` | `CODEX_HOME` |
| Antigravity | `~/.gemini/antigravity-cli/conversations/` (CLI) and `~/.gemini/antigravity/conversations/` (App) | `AGY_HOME` |
| Kimi Code | `~/.kimi-code/sessions/` | `KIMI_CODE_HOME` |
| OpenCode | `~/.local/share/opencode/opencode.db` | `XDG_DATA_HOME`, `OPENCODE_DB` |
| DeepSeek Harness | `~/.dsh/sessions/` | `DSH_HOME` |

OpenCode is read from version 2.0 on. Sessions kept by OpenCode 1.x appear once OpenCode 2 has started and moved them to its new format.

TokenDot only reads these files. It does not change them and does not install hooks.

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

The other agents need no setup, with one exception. Codex limits come from its session files. Gemini limits are read through the installed `agy` command when you open the tray panel. Kimi Code records no limits locally: TokenDot can ask Kimi for them with your Kimi Code login, but that is off until you turn it on under **Settings → Kimi Code limits**.

## Where data is stored

| System | Folder |
| --- | --- |
| macOS | `~/Library/Application Support/TokenDot/` |
| Windows | `%LOCALAPPDATA%\TokenDot\` |
| Linux | `$XDG_DATA_HOME/tokendot/`, or `~/.local/share/tokendot/` |

The folder holds `tokendot.db`, a SQLite database (with its `-wal` and `-shm` files), and small cache files: `prices.json` if you updated the price list, the reset reminder caches, and the last update check. **Settings → Data** links to a status page that shows the database location and what was read from each agent.

Details (requests, turns, tool calls) are kept for 13 months by default, and hourly totals are kept for good, so trends stay intact. Change the retention under **Settings → General**.

## Uninstall

### macOS

1. Quit TokenDot: right-click the menu bar item and choose **Quit**.
2. Delete `/Applications/TokenDot.app`.
3. Delete the data and the app's settings:

   ```sh
   rm -rf ~/Library/Application\ Support/TokenDot
   rm -rf ~/Library/WebKit/com.tokendot.desktop ~/Library/Caches/com.tokendot.desktop
   rm -f ~/Library/Preferences/com.tokendot.desktop.plist
   ```

### Windows

1. Quit TokenDot: right-click the tray icon and choose **Quit**.
2. Uninstall TokenDot under **Settings → Apps**.
3. Delete `%LOCALAPPDATA%\TokenDot\` and `%LOCALAPPDATA%\com.tokendot.desktop\`.

### Linux

1. Quit TokenDot from its tray menu.
2. Remove the package you installed, or delete the AppImage.
3. Delete `~/.local/share/tokendot/` (or `$XDG_DATA_HOME/tokendot/`), and `~/.local/share/com.tokendot.desktop/` and `~/.cache/com.tokendot.desktop/` if they exist.

If you set up Claude Code plan limits, also undo that change: remove the two lines from your status line script, or, if a new script was created to wrap your original status line command, point `statusLine` back at that command and delete the script. Then delete the file it saved. You can ask Claude Code to do this too.

TokenDot adds no login items, background services or hooks, and the agents' own files are left as they were.

## Your data

TokenDot's database stores numbers: token counts, costs, durations and error types. To make sessions findable it also keeps each session's title as the agent wrote it, its working directory and the path of its session file. It does not copy prompts or replies into the database. When you open a session, TokenDot reads the conversation from the agent's own file to show it, masks strings that look like secrets, and keeps none of it. The one exception is model analysis, once you turn it on: its session reviews and reports may quote short excerpts of your prompts as evidence, up to 120 characters each. Reviews are deleted after 14 days and reports together with your request details (after 13 months by default), and **Settings → Model analysis → Delete analysis data** removes them at once. Turning model analysis off does not delete them.

Collection, charts and findings run on your machine. TokenDot connects to the internet only for the following:

| What | When | Where |
| --- | --- | --- |
| Codex global reset reminder | When you open the tray panel and Codex limits exist. On by default; turn it off under **Settings → Codex global reset**. | `codex-reset.com`, with your interface language and time zone |
| Gemini global reset reminder | When you open the tray panel and Gemini limits exist. On by default; turn it off under **Settings → Gemini global reset**. | `nextreset.org` |
| Gemini limits | When you open the tray panel or refresh them | The installed `agy` command, with your Antigravity login |
| Kimi Code limits | Off by default. Once on, when you open the tray panel or refresh them. | `api.kimi.com`, or the HTTPS `base_url` in Kimi Code's config once you confirm it, with your Kimi Code login |
| Price list | Only when you click **Update built-in prices** under **Settings → Prices** | LiteLLM's price file on GitHub |
| Update check | When you open the tray panel or the main window, at most once a day. On by default; turn it off under **Settings → General**. | `api.github.com`, for the latest release of this repository |
| Model analysis | Off by default. Once on, only when you click **Generate report**. | OpenAI or Anthropic, through the `codex` or `claude` command you pick, with its login |

Model analysis is off by default, and once on it runs only when you click **Generate report**. It reads the Claude Code and Codex sessions from the last 7 days that you started and that have at least two of your turns: all of them by default, or a sample of 4 to 30. Sessions read before and unchanged since are not sent again. For each session it sends a summary of up to 8,000 characters: the project name, start time and cost, every prompt you typed (up to 600 characters each), which kinds of tools the agent used and how often, whether it ran checks, and the agent's last words in each turn (up to 300 characters). Strings that look like secrets are masked first, but masking cannot catch everything. The summaries go through the command line you pick in Settings (`codex` by default, `claude` if Codex is not installed) to its provider, OpenAI or Anthropic, with your existing login, and count against your plan. So Claude Code sessions may be read by OpenAI, and Codex sessions by Anthropic. Before the first report, Settings asks you to confirm the recipient: it lists every session the next report would read and shows any of their summaries exactly as it would be sent. It asks again if the command line changes, including when the default switches to `codex` because you installed Codex, or if the scope widens from a sample to all sessions.

## Development

`make test` runs the Go and web unit tests, and `cd web && pnpm dev` runs the interface against sample data.

## Feedback

Questions and ideas go in [Discussions](https://github.com/710leo/tokendot/discussions), bugs in [Issues](https://github.com/710leo/tokendot/issues). If a number looks wrong, the status page under **Settings → Data** shows what was read from each agent, which helps when reporting it. Report security problems privately, as described in [SECURITY.md](SECURITY.md).

TokenDot does not accept pull requests for now. Bug reports and ideas are welcome as issues and discussions.

## Disclaimer

TokenDot is an independent project. It is not affiliated with, endorsed by or sponsored by Anthropic, OpenAI, Google, Moonshot AI, DeepSeek or the makers of OpenCode. Claude Code, Codex, Antigravity, Gemini, Kimi Code, OpenCode and DeepSeek Harness are names or trademarks of their owners, used here only to say which tools TokenDot reads.

Costs are estimates at API list prices, not what your plan or invoice charges. DeepSeek models get DeepSeek's half price outside its weekday peak hours; Chinese public holidays, which DeepSeek also bills at half price, are priced as ordinary days. The global reset reminders come from [codex-reset.com](https://codex-reset.com/) and [NextReset](https://nextreset.org/), independent community sites; they are not official schedules.

## License

TokenDot is licensed under the [Apache License 2.0](LICENSE). The built-in price list (`internal/pricing/builtin.json`) is derived from [LiteLLM](https://github.com/BerriAI/litellm)'s model price file, which is MIT licensed; see [NOTICE](NOTICE). The installers also contain third-party Go modules, Rust crates and npm packages, listed with their licenses in [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES). The Linux AppImage also contains system libraries from Ubuntu (GTK, WebKitGTK and others) under their own licenses, mostly the LGPL; the image lists them in `usr/lib/TokenDot/SYSTEM_LIBRARIES`.
