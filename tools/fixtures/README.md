# Fixtures

`testdata/` holds real Claude Code and Codex session files with everything
sensitive removed. `testdata/expected.json` is a summary of each file computed
by `expected.py`, a small reference implementation of the parsing rules in
`docs/implementation-plan.md` §5.3, §5.4, §16.14 and §16.17. The Go adapters are
tested against it, so two independent implementations check each other.

## Regenerating

```
python3 tools/fixtures/redact.py claude ~/.claude/projects/<project>/<session>.jsonl testdata/claude-code
python3 tools/fixtures/redact.py codex  ~/.codex/sessions/YYYY/MM/DD/rollout-....jsonl testdata/codex
python3 tools/fixtures/expected.py testdata > testdata/expected.json
```

`redact.py` denies by default. A string survives only when its key is on an
allowlist of record types, model names, enums and timestamps. Prompts,
responses, tool inputs and outputs, paths, titles and branch names become
short runs of `x`. Identifiers become salted hashes, consistent across files.

Before committing new fixtures, check that nothing slipped through:

```
grep -rnE '/Users/|/home/[a-ce-z]|https?:|@[a-z]+\.' testdata   # expect no output
LC_ALL=C grep -rn '[^ -~]' testdata                              # expect no output
# identifiers that were not hashed, as values or as map keys; expect no output
grep -rnoE '"[a-z]{2,10}_[A-Za-z0-9]{16,}"' testdata | grep -vE '_[0-9a-f]+"$'
```

## What each fixture covers

| File | Covers |
| --- | --- |
| `claude-code/.../7243c93e-*.jsonl` | advisor call, interrupted turn, failed tool call, two cost-state records |
| `claude-code/.../6a904ffd-*.jsonl` and its `subagents/` | two subagents with advisor calls, task notifications, cost-state |
| `claude-code/.../f3284918-*.jsonl` | context compaction, an accepted prompt suggestion |
| `claude-code/.../5945f0d3-*.jsonl` | an API error and nothing else |
| `claude-code/.../49bfb1b0-*.jsonl` | a headless (`sdk-cli`) run with no turn_duration record |
| `codex/.../rollout-2026-11-13T22-34-18-*.jsonl` | interactive session, failed tool calls, an aborted turn |
| `codex/.../rollout-2026-11-11T20-05-29-*.jsonl` | `codex exec` run |
| `codex/.../rollout-2026-11-11T20-05-29-*-legacy.jsonl` | the same run with `token_usage_record` lines removed, to exercise the fallback |
| `codex/.../rollout-2026-11-15T09-40-47-*.jsonl` | a subagent thread |
| `codex/.../rollout-2026-11-15T12-09-41-*.jsonl` | an excerpt around a compaction; the turn_context is outside the excerpt for some requests |

The Claude Code fixtures keep `thinkingDurationMs`, so they check the time to
first token and the generation stretch after it. `redact.py` drops
`toolUseResult` and masks tool inputs, and no Codex fixture has an
`apply_patch` call, so line counts, commits and PRs are checked by the
adapters' unit tests only. `redact.py` also cuts every Codex `item_completed`
payload down to its type, so the Codex generation stretch is 0 in
`expected.json` and is checked by the adapter's unit tests only.
