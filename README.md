# TokenDot

TokenDot is a macOS app project for tracking coding agent activity on your Mac. It brings token usage, estimated costs, errors, and latency together so you can see how your agents are running.

## Planned features

| Metric | What TokenDot will show |
| --- | --- |
| Token usage | Input, output, and cache tokens, with breakdowns by agent, model, and session where available. |
| Estimated cost | API-equivalent estimates from reported costs or model prices. Subscription charges are tracked separately from usage estimates. |
| Errors | Counts of API failures and tool failures, with links back to the affected session. |
| Latency | Turn duration and time to first token when the agent reports them. |

The first integrations are planned for Claude Code and Codex. TokenDot will read local session records and use native telemetry when it provides more detail. The design keeps collected data on your Mac and shows when a metric is unavailable.

## Project status

TokenDot is in early development. This README describes the intended first release.
