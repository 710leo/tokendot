-- TokenDot schema, version 7: the history of plan-limit readings.
--
-- Contract file. Applied once to a version 6 database, inside a transaction,
-- after which PRAGMA user_version is set to 7.
--
-- Codex readings from before this version arrive when ingest reads the
-- session files again, which the adapter version bump that ships with this
-- migration triggers. Claude Code has no history to read back: its readings
-- start with the newest snapshot, copied here, and grow from the status line
-- snapshots read from now on. See docs/implementation-plan.md §16.18.

-- A window is told by its length, not by rate_limits.name: Codex's primary
-- and secondary have covered different windows across its versions. A row is
-- kept only when it differs from the one before it in time.
CREATE TABLE IF NOT EXISTS rate_limit_samples (
  agent          TEXT NOT NULL,
  window_minutes INTEGER NOT NULL,
  ts             INTEGER NOT NULL,
  used_percent   REAL NOT NULL,
  resets_at      INTEGER NOT NULL,              -- unix ms; 0 when unknown
  PRIMARY KEY (agent, window_minutes, ts)
) WITHOUT ROWID;

INSERT OR IGNORE INTO rate_limit_samples(agent, window_minutes, ts, used_percent, resets_at)
  SELECT agent, window_minutes, ts, used_percent, resets_at FROM rate_limits
  WHERE window_minutes > 0 AND NOT (resets_at > 0 AND resets_at <= ts);
