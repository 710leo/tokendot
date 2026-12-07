-- TokenDot schema, version 10: the size of each request body.
--
-- Contract file. Applied once to a version 9 database, inside a transaction,
-- after which PRAGMA user_version is set to 10.
--
-- Rows stored before this version keep NULL until ingest reads their files
-- again, which the adapter version bump that ships with this migration
-- triggers. Rows whose files are gone stay NULL.

ALTER TABLE requests ADD COLUMN body_bytes INTEGER;   -- request body the agent built (system prompt, tools, messages) as JSON; NULL when the records do not tell
ALTER TABLE requests ADD COLUMN image_bytes INTEGER;  -- the part of body_bytes in image blocks; NULL with it
