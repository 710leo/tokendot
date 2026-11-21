-- TokenDot schema, version 6: the timed generation stretch of a request.
--
-- Contract file. Applied once to a version 5 database, inside a transaction,
-- after which PRAGMA user_version is set to 6.
--
-- Rows stored before this version keep NULL until ingest reads their files
-- again, which the adapter version bump that ships with this migration
-- triggers. See docs/implementation-plan.md §16.17.

ALTER TABLE requests ADD COLUMN gen_tokens INTEGER;  -- output tokens of the stretch whose timing is known; NULL when there is none
ALTER TABLE requests ADD COLUMN gen_ms INTEGER;      -- how long that stretch took; NULL when there is none
