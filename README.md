# TokenDot

TokenDot is a macOS app in development for tracking token usage, estimated costs, errors, and latency across coding agents.

## Planned features

| Metric | What TokenDot will show |
| --- | --- |
| Token usage | Input, output, and cache tokens, with breakdowns by agent, model, and session where available. |
| Estimated cost | API-equivalent estimates based on agent-reported costs or published model pricing. |
| Errors | Counts of API failures and tool failures, with links back to the affected session. |
| Latency | Turn duration and time to first token when the agent reports them. |

The first integrations are planned for Claude Code and Codex. TokenDot will read local session records and use native telemetry when it provides more detail. The design keeps collected data on your Mac and shows when a metric is unavailable.

## Project status

TokenDot is in early development. This README describes the intended first release.
