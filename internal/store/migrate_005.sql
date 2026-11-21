-- TokenDot schema, version 5: time to first token and what the agents produced.
--
-- Contract file. Applied once to a version 4 database, inside a transaction,
-- after which PRAGMA user_version is set to 5.
--
-- Rows stored before this version keep NULL and 0 until ingest reads their
-- files again, which the adapter version bump that ships with this migration
-- triggers. See docs/implementation-plan.md §16.14.

ALTER TABLE requests ADD COLUMN ttft_ms INTEGER;                       -- from started_at to the first token; NULL when the records do not tell
ALTER TABLE requests ADD COLUMN thinking_ms INTEGER;                   -- time the response spent thinking; NULL when the records do not tell
ALTER TABLE tool_calls ADD COLUMN lines_added INTEGER;                 -- lines the call added to files; NULL when it changed none or they cannot be told
ALTER TABLE tool_calls ADD COLUMN lines_removed INTEGER;               -- lines it removed, likewise
ALTER TABLE tool_calls ADD COLUMN git_commit INTEGER NOT NULL DEFAULT 0;  -- 1 for a command that makes a git commit
ALTER TABLE tool_calls ADD COLUMN pr_create INTEGER NOT NULL DEFAULT 0;   -- 1 for a command that opens a pull request
