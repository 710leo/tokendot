-- TokenDot schema, version 2: what the rule-based findings need.
--
-- Contract file. Applied once to a version 1 database, inside a transaction,
-- after which PRAGMA user_version is set to 2. A new database gets schema.sql
-- and then this file.

ALTER TABLE turns ADD COLUMN prompt_flags INTEGER NOT NULL DEFAULT 0;   -- bit set, see model.Prompt*
ALTER TABLE tool_calls ADD COLUMN verify INTEGER NOT NULL DEFAULT 0;    -- 1 for a test, build, lint or type-check command

-- The user's decision about a finding. One row per detector; a detector with
-- no row has never been adopted or ignored.
CREATE TABLE IF NOT EXISTS finding_states (
  detector   TEXT PRIMARY KEY,
  state      TEXT NOT NULL,          -- adopted | ignored
  adopted_at INTEGER NOT NULL DEFAULT 0,
  baseline   REAL,                   -- the metric over the 7 days before adoption
  reason     TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL
);
