-- TokenDot schema, version 1.
--
-- Contract file. Change docs/implementation-plan.md before changing it.
-- Timestamps are UTC unix milliseconds. Costs are US dollars.
-- No prompt or response text is stored.

CREATE TABLE IF NOT EXISTS source_files (
  path           TEXT PRIMARY KEY,
  agent          TEXT NOT NULL,
  session_id     TEXT,
  size           INTEGER NOT NULL,
  mtime_ms       INTEGER NOT NULL,
  committed_off  INTEGER NOT NULL DEFAULT 0,  -- bytes already stored, on a line boundary
  parser_version INTEGER NOT NULL,
  unknown_types  TEXT,                        -- JSON object: record type -> count
  last_error     TEXT,
  missing_since  INTEGER                      -- when the file disappeared from disk
);

CREATE TABLE IF NOT EXISTS projects (
  id   INTEGER PRIMARY KEY,
  root TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  kind TEXT NOT NULL                          -- repo | dir | temp
);

CREATE TABLE IF NOT EXISTS cwd_projects (
  cwd        TEXT PRIMARY KEY,
  project_id INTEGER NOT NULL REFERENCES projects(id),
  manual     INTEGER NOT NULL DEFAULT 0       -- set by the user, never overwritten by ingest
);

CREATE TABLE IF NOT EXISTS sessions (
  id          TEXT PRIMARY KEY,
  agent       TEXT NOT NULL,
  parent_id   TEXT,
  project_id  INTEGER REFERENCES projects(id),
  cwd         TEXT,
  title       TEXT,
  client      TEXT,
  cli_version TEXT,
  started_at  INTEGER NOT NULL,
  last_at     INTEGER NOT NULL,
  file_path   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS sessions_started ON sessions(started_at);
CREATE INDEX IF NOT EXISTS sessions_parent ON sessions(parent_id);
CREATE INDEX IF NOT EXISTS sessions_file ON sessions(file_path);

CREATE TABLE IF NOT EXISTS requests (
  id                    TEXT PRIMARY KEY,
  session_id            TEXT NOT NULL REFERENCES sessions(id),
  turn_id               TEXT,
  agent                 TEXT NOT NULL,
  ts                    INTEGER NOT NULL,
  model                 TEXT NOT NULL,
  effort                TEXT,
  origin                TEXT NOT NULL,        -- human | automation | subagent | tokendot
  kind                  TEXT NOT NULL,        -- message | advisor | unrecorded
  input_tokens          INTEGER NOT NULL DEFAULT 0,
  output_tokens         INTEGER NOT NULL DEFAULT 0,
  cache_read_tokens     INTEGER NOT NULL DEFAULT 0,
  cache_write_tokens    INTEGER NOT NULL DEFAULT 0,
  cache_write_1h_tokens INTEGER NOT NULL DEFAULT 0,
  reasoning_tokens      INTEGER NOT NULL DEFAULT 0,
  cost_usd              REAL,                 -- NULL when the model has no price
  duration_ms           INTEGER,
  error_type            TEXT,                 -- NULL when the request succeeded
  error_status          INTEGER,
  src_off               INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS requests_ts ON requests(ts);
CREATE INDEX IF NOT EXISTS requests_session ON requests(session_id, ts);

CREATE TABLE IF NOT EXISTS turns (
  id           TEXT PRIMARY KEY,
  session_id   TEXT NOT NULL REFERENCES sessions(id),
  agent        TEXT NOT NULL,
  started_at   INTEGER NOT NULL,
  duration_ms  INTEGER,
  ttft_ms      INTEGER,
  model        TEXT,
  origin       TEXT NOT NULL,
  ended        TEXT NOT NULL,                 -- completed | interrupted | open
  prompt_chars INTEGER NOT NULL DEFAULT 0,
  src_off      INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS turns_started ON turns(started_at);
CREATE INDEX IF NOT EXISTS turns_session ON turns(session_id, started_at);

CREATE TABLE IF NOT EXISTS tool_calls (
  id           TEXT PRIMARY KEY,
  session_id   TEXT NOT NULL REFERENCES sessions(id),
  turn_id      TEXT,
  ts           INTEGER NOT NULL,
  name         TEXT NOT NULL,
  kind         TEXT NOT NULL,                 -- read | search | edit | exec | web | agent | mcp | other
  model        TEXT,
  origin       TEXT NOT NULL,
  ok           INTEGER,                       -- 1 ok, 0 failed, NULL unknown
  result_chars INTEGER NOT NULL DEFAULT 0,
  input_hash   TEXT,
  src_off      INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS tool_calls_ts ON tool_calls(ts);
CREATE INDEX IF NOT EXISTS tool_calls_session ON tool_calls(session_id, ts);

CREATE TABLE IF NOT EXISTS session_events (
  id         TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id),
  ts         INTEGER NOT NULL,
  kind       TEXT NOT NULL,                   -- compaction | interrupt | mode_change
  data       TEXT,
  src_off    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS session_events_session ON session_events(session_id, ts);

-- Cumulative usage the agent itself reported. Only Claude Code writes these.
CREATE TABLE IF NOT EXISTS reported_costs (
  session_id         TEXT NOT NULL,
  seq                INTEGER NOT NULL,
  model              TEXT NOT NULL,
  ts                 INTEGER NOT NULL,
  input_tokens       INTEGER NOT NULL DEFAULT 0,
  output_tokens      INTEGER NOT NULL DEFAULT 0,
  cache_read_tokens  INTEGER NOT NULL DEFAULT 0,
  cache_write_tokens INTEGER NOT NULL DEFAULT 0,
  cost_usd           REAL,
  src_off            INTEGER NOT NULL,
  PRIMARY KEY (session_id, seq, model)
) WITHOUT ROWID;

-- Latest plan-limit snapshot per agent and window.
CREATE TABLE IF NOT EXISTS rate_limits (
  agent          TEXT NOT NULL,
  name           TEXT NOT NULL,               -- codex: primary | secondary; claude-code: five_hour | seven_day
  ts             INTEGER NOT NULL,
  used_percent   REAL NOT NULL,
  window_minutes INTEGER NOT NULL,
  resets_at      INTEGER NOT NULL,
  plan_type      TEXT,
  PRIMARY KEY (agent, name)
) WITHOUT ROWID;

-- Invariant: for any hour at or after the retention cutoff, the rows here equal
-- the requests of that hour grouped by the same columns.
CREATE TABLE IF NOT EXISTS rollup_hourly (
  hour               INTEGER NOT NULL,        -- start of the UTC hour, unix ms
  agent              TEXT NOT NULL,
  model              TEXT NOT NULL,
  project_id         INTEGER NOT NULL,        -- 0 when the session has no project
  origin             TEXT NOT NULL,
  kind               TEXT NOT NULL,
  requests           INTEGER NOT NULL,
  errors             INTEGER NOT NULL,        -- requests with error_type set
  input_tokens       INTEGER NOT NULL,
  output_tokens      INTEGER NOT NULL,
  cache_read_tokens  INTEGER NOT NULL,
  cache_write_tokens INTEGER NOT NULL,
  reasoning_tokens   INTEGER NOT NULL,
  cost_usd           REAL NOT NULL,
  unpriced_requests  INTEGER NOT NULL,        -- successful requests with cost_usd NULL
  PRIMARY KEY (hour, agent, model, project_id, origin, kind)
) WITHOUT ROWID;

-- User overrides only. Built-in prices ship inside the binary.
CREATE TABLE IF NOT EXISTS prices (
  model          TEXT PRIMARY KEY,
  input          REAL,                        -- US dollars per million tokens
  output         REAL,
  cache_read     REAL,
  cache_write_5m REAL,
  cache_write_1h REAL,
  updated_at     INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
