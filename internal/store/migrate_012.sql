-- TokenDot schema, version 12: what coding agents ask about: the language of
-- the work, and when the instructions they follow changed.
--
-- Contract file. Applied once to a version 11 database, inside a transaction,
-- after which PRAGMA user_version is set to 12.
--
-- Rows stored before this version keep NULL until ingest reads their files
-- again, which the adapter version bump that ships with this migration
-- triggers. Rows whose files are gone stay NULL.

ALTER TABLE tool_calls ADD COLUMN exts TEXT;  -- extensions of the files the call changed, sorted: "go,ts"; NULL when it changed none or they cannot be told

-- The states an instruction file (CLAUDE.md, AGENTS.md, GEMINI.md) was seen
-- in, one row each time its content differed from the row before. Only the
-- hash of the content is kept.
CREATE TABLE IF NOT EXISTS instruction_versions (
  path    TEXT NOT NULL,                      -- with symbolic links resolved
  seen_at INTEGER NOT NULL,                   -- when TokenDot noticed this content
  at      INTEGER NOT NULL,                   -- when the file was written; seen_at for a deletion
  hash    TEXT NOT NULL,                      -- '' when the file was gone
  size    INTEGER NOT NULL,
  mtime   INTEGER NOT NULL,                   -- unix ns, as last seen with this content: an unchanged file is not read again
  PRIMARY KEY (path, seen_at)
) WITHOUT ROWID;
