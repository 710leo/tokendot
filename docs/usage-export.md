# Export Claude Code token counts for one project

To compare token rates without sharing session titles, working directories or
the database, export just the counts by model. These queries use the SQLite
CLI and the [requests schema](../internal/store/schema.sql). Run them from the
folder shown in **Settings → Data** with a recent version of `sqlite3`.

Find the project ID locally. If two names are identical, include `root` in
the query to tell the projects apart.

```sh
sqlite3 -readonly tokendot.db 'SELECT id, name FROM projects ORDER BY name'
```

Replace `42` and the dates below. The range is in UTC and excludes the end
date. Pick a period still covered by request retention. Keep the output
private since model names and volumes can identify a workload.

```sh
sqlite3 -readonly -csv -header tokendot.db > claude-usage.csv <<'SQL'
SELECT r.model,
       SUM(r.input_tokens) AS input,
       SUM(r.output_tokens) AS output,
       SUM(r.cache_read_tokens) AS cache_read,
       SUM(r.cache_write_tokens - r.cache_write_1h_tokens) AS cache_creation_5m_input_tokens,
       SUM(r.cache_write_1h_tokens) AS cache_creation_1h_input_tokens
FROM requests AS r JOIN sessions AS s ON s.id = r.session_id
WHERE s.project_id = 42 AND r.agent = 'claude-code'
  AND r.kind = 'message' AND r.error_type IS NULL
  AND r.ts >= unixepoch('2026-12-01') * 1000
  AND r.ts <  unixepoch('2026-12-08') * 1000
GROUP BY r.model, r.cache_write_1h_tokens > 0
ORDER BY r.model, r.cache_write_1h_tokens > 0;
SQL
```

This covers successful message requests only. It excludes advisor calls,
failures and inferred usage. Input already excludes cache reads and writes.
One-hour writes are part of the write total. Grouping requests that use them
separately lets you omit those requests when a price list only covers
five-minute writes. For example, 120 writes including 20 one-hour writes
become 100 five-minute writes and 20 one-hour writes.

## Check the export against a price list

Use the CSV in a spreadsheet or a pricing tool. For an offline comparison
with Cheaper Inference rates, put the CSV and a
[local price catalog](https://github.com/cheaper-inference/reduce-ai-costs/blob/v1.4.0/skills/reduce-ai-costs/references/usage.md)
in a separate directory. Run the [Reduce AI Costs](https://github.com/cheaper-inference/reduce-ai-costs)
CLI there so it only scans that directory.

```sh
reduce-ai-costs --usage claude-usage.csv --catalog catalog.json --days 7
```

This projects seven complete days to 30 days. Adjust the day count if you
change the range. Check excluded rows, including requests with one-hour
writes. TokenDot's `cost_usd` is an estimate, so the export leaves it out.
Neither price estimate measures what you pay for a subscription.
