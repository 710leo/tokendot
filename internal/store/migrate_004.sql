-- TokenDot schema, version 4: span latency.
--
-- Contract file. Applied once to a version 3 database, inside a transaction,
-- after which PRAGMA user_version is set to 4.
--
-- A span is one model request or one tool call. Rows stored before this
-- version get their values when ingest reads their files again, which the
-- adapter version bump that ships with this migration triggers.

ALTER TABLE requests ADD COLUMN started_at INTEGER;     -- when the request was sent; NULL when the agent's records do not say
ALTER TABLE tool_calls ADD COLUMN duration_ms INTEGER;  -- from the call to its result; NULL until the result is seen
