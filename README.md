# TokenDot

TokenDot is a desktop app in development for tracking token usage, estimated costs, errors, and latency across coding agents. It is planned for macOS, Windows, and Linux.

## Planned features

| Metric | What TokenDot will show |
| --- | --- |
| Token usage | Input, output, and cache tokens, with breakdowns by agent, model, and session where available. |
| Estimated cost | API-equivalent estimates based on agent-reported costs or published model pricing. |
| Errors | Counts of API failures and tool failures, with links back to the affected session. |
| Latency | How long each model request and tool call takes, by type and by name, as P50, P90 and P99 over time. Also turn duration, and time to first token when the agent reports it. |

Each metric will have a historical trend chart and can be broken down by model, agent, project, or source (interactive use, automation, and subagents). TokenDot keeps its own history, so the charts can reach further back than the session records an agent keeps on disk.

TokenDot reads local session records for Claude Code, Codex, Antigravity, and Kimi Code. It uses native telemetry where available.

TokenDot detects Antigravity CLI sessions in `~/.gemini/antigravity-cli/conversations/` and App sessions in `~/.gemini/antigravity/conversations/`. Set `AGY_HOME` to scan the `conversations/` folder of a custom data directory. The Usage page's **Antigravity** filter shows both sources together, counting each request once. Gemini's shared weekly and five-hour limits are queried through the installed agy CLI when you open the tray panel or click **Refresh Gemini quota**.

TokenDot detects Kimi Code sessions in `~/.kimi-code/sessions/` (or `$KIMI_CODE_HOME/sessions/`) in read-only mode without modifying Kimi Code files or requiring hooks. Kimi Code records no limits locally, so its five-hour and weekly limits need a query that reads Kimi Code's login token. That query is off by default. Settings shows which file it reads and which address it calls before you turn it on. Once it is on, TokenDot queries Kimi's usage endpoint when you open the tray panel or click **Refresh Kimi quota**. A `statusline-quota.json` snapshot that your own status line script saves in Kimi Code's folder is read whether or not the query is on.

### Usage insights

TokenDot will also point out habits that cost tokens or cause rework, and suggest what to change. Examples are rebuilding a large prompt cache after a long break, using the most expensive model for turns that only read files, and finishing a code change without running tests.

Each finding will name the sessions it is based on and the point in the session where things went wrong. It will also carry a metric that TokenDot rechecks in later weeks, so you can see whether the change helped.

## Platforms

| Platform | Form |
| --- | --- |
| macOS | Menu bar panel and a main window. This is the first release target. |
| Windows | System tray panel and a main window. Planned after macOS. |
| Linux | Main window with a tray menu. Planned after Windows. |
| Any machine without a desktop | `tokendot serve` runs in a terminal and serves the same interface to a browser, for example on a remote development box. |

## Your data

TokenDot stores numbers, not conversations: token counts, costs, durations, and error types. Collection does not copy prompts or responses into its database. To make sessions findable it does keep each session's title as the agent wrote it, its working directory, and the path of the session file. When you open a session, TokenDot reads its prompts, replies and tool calls from the agent's own session file to show them, masks strings that look like secrets, and keeps none of it. Session collection, trend charts, and rule-based findings run entirely on your machine. TokenDot has no server and no account.

Model analysis is optional and off by default. If you turn it on, TokenDot runs your own `claude` or `codex` command line on summaries of a small sample of your sessions, to judge things rules cannot, such as why a task needed rework. Those summaries include the prompts you typed. They go to the provider you already use for that agent, through your existing login, and they count against your plan. The results are stored on your machine and may quote short excerpts of your prompts as evidence. TokenDot shows what would be sent before you turn this on.

## Project status

TokenDot is in early development and has no release yet. This README describes the intended first release.

The design documents are in `docs/` and are written in Chinese:

- [Interface design](docs/ui-design.md), with a clickable [mockup](docs/mockups/tokendot-ui.html) that uses sample data.
- [Implementation plan](docs/implementation-plan.md): data model, interfaces, and milestones.
