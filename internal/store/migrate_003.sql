-- TokenDot schema, version 3: model analysis and weekly reports.
--
-- Contract file. Applied once to a version 2 database, inside a transaction,
-- after which PRAGMA user_version is set to 3.

-- One model reading of one session. The body is JSON owned by the insight
-- package; the store does not look inside. A session is read again only when
-- its fingerprint changes.
CREATE TABLE IF NOT EXISTS session_reviews (
  session_id    TEXT PRIMARY KEY,
  fingerprint   TEXT NOT NULL,
  reviewer      TEXT NOT NULL,           -- "<agent>/<model>"
  body          TEXT NOT NULL,
  input_tokens  INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  cost_usd      REAL NOT NULL DEFAULT 0,
  created_at    INTEGER NOT NULL
);

-- One weekly report. The body is JSON owned by the insight package.
CREATE TABLE IF NOT EXISTS reports (
  id          TEXT PRIMARY KEY,
  period_from INTEGER NOT NULL,
  period_to   INTEGER NOT NULL,
  created_at  INTEGER NOT NULL,
  body        TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS reports_created ON reports(created_at);
