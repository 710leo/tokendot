-- TokenDot schema, version 11: evals, comparing models on the user's own past
-- tasks.
--
-- Contract file. Applied once to a version 10 database, inside a transaction,
-- after which PRAGMA user_version is set to 11.
--
-- The tables hold ids, numbers, states, titles and paths only. What a task
-- says, the diffs and the judging model's reasons are files under evals/ in the
-- data directory.

CREATE TABLE IF NOT EXISTS eval_picks (          -- sessions the user marked as candidates
  session_id TEXT PRIMARY KEY,
  picked_at  INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS eval_sets (
  id         TEXT PRIMARY KEY,                   -- also the name of its folder
  version    INTEGER NOT NULL DEFAULT 1,
  hash       TEXT NOT NULL DEFAULT '',           -- of the tasks, as of version
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS eval_tasks (
  set_id      TEXT NOT NULL REFERENCES eval_sets(id),
  id          TEXT NOT NULL,                     -- also the name of its folder
  session_id  TEXT NOT NULL,
  project     TEXT NOT NULL DEFAULT '',
  repo        TEXT NOT NULL DEFAULT '',          -- path of the original repository
  agent       TEXT NOT NULL,
  model       TEXT NOT NULL,
  effort      TEXT NOT NULL DEFAULT '',
  session_at  INTEGER NOT NULL,
  start_commit TEXT NOT NULL,
  start_branch TEXT NOT NULL DEFAULT '',
  start_exact INTEGER NOT NULL,
  snapshot    TEXT NOT NULL,                     -- the snapshot's own commit
  -- What the source session took.
  active_ms   INTEGER NOT NULL DEFAULT 0,
  cost_usd    REAL NOT NULL DEFAULT 0,
  input_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  cache_read_tokens INTEGER NOT NULL DEFAULT 0,
  cache_write_tokens INTEGER NOT NULL DEFAULT 0,
  tool_calls  INTEGER NOT NULL DEFAULT 0,
  human_turns INTEGER NOT NULL DEFAULT 0,
  corrections INTEGER NOT NULL DEFAULT 0,
  -- The review and the validation each hold for one state of the files.
  review      TEXT NOT NULL DEFAULT 'pending',   -- pending | approved | rejected
  review_hash TEXT NOT NULL DEFAULT '',
  reviewed_at INTEGER NOT NULL DEFAULT 0,
  check_hash  TEXT NOT NULL DEFAULT '',
  check_ok    INTEGER NOT NULL DEFAULT 0,
  checked_at  INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (set_id, id)
);

CREATE TABLE IF NOT EXISTS eval_runs (
  id           TEXT PRIMARY KEY,
  set_id       TEXT NOT NULL,
  set_name     TEXT NOT NULL,
  set_version  INTEGER NOT NULL,
  state        TEXT NOT NULL,                    -- running | done | stopped | paused | cancelled | interrupted | failed
  stop_reason  TEXT NOT NULL DEFAULT '',
  error        TEXT NOT NULL DEFAULT '',
  started_at   INTEGER NOT NULL,
  finished_at  INTEGER NOT NULL DEFAULT 0,
  contestants  TEXT NOT NULL,                    -- JSON array of {agent, model, effort, version}; the first is the baseline
  judge_agent  TEXT NOT NULL DEFAULT '',
  judge_model  TEXT NOT NULL DEFAULT '',
  language     TEXT NOT NULL DEFAULT 'en',
  max_cost_usd REAL NOT NULL,
  cost_usd     REAL NOT NULL DEFAULT 0           -- contestants and judge
);
CREATE INDEX IF NOT EXISTS eval_runs_started ON eval_runs(started_at);

CREATE TABLE IF NOT EXISTS eval_run_tasks (      -- a copy, so a run outlives changes to its set
  run_id      TEXT NOT NULL REFERENCES eval_runs(id),
  task_id     TEXT NOT NULL,
  seq         INTEGER NOT NULL,
  title       TEXT NOT NULL,
  tier        TEXT NOT NULL,
  session_id  TEXT NOT NULL,
  approved    INTEGER NOT NULL,
  has_tests   INTEGER NOT NULL,
  start_commit TEXT NOT NULL,
  start_branch TEXT NOT NULL DEFAULT '',
  start_exact INTEGER NOT NULL,
  active_ms   INTEGER NOT NULL DEFAULT 0,
  cost_usd    REAL NOT NULL DEFAULT 0,
  tokens      INTEGER NOT NULL DEFAULT 0,
  tool_calls  INTEGER NOT NULL DEFAULT 0,
  human_turns INTEGER NOT NULL DEFAULT 0,
  corrections INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (run_id, task_id)
);

CREATE TABLE IF NOT EXISTS eval_cells (          -- one contestant doing one task
  run_id        TEXT NOT NULL REFERENCES eval_runs(id),
  task_id       TEXT NOT NULL,
  contestant    INTEGER NOT NULL,                -- index into eval_runs.contestants
  state         TEXT NOT NULL,                   -- pending | running | done | failed
  fail          TEXT NOT NULL DEFAULT '',        -- timeout | rate_limit | budget | cli | setup | tests
  tests         TEXT NOT NULL DEFAULT '',        -- pass | fail | none
  started_at    INTEGER NOT NULL DEFAULT 0,
  duration_ms   INTEGER NOT NULL DEFAULT 0,
  ttft_ms       INTEGER,
  tool_calls    INTEGER NOT NULL DEFAULT 0,
  tokens        INTEGER NOT NULL DEFAULT 0,
  cost_usd      REAL,
  files         INTEGER NOT NULL DEFAULT 0,
  lines_added   INTEGER NOT NULL DEFAULT 0,
  lines_removed INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (run_id, task_id, contestant)
);

CREATE TABLE IF NOT EXISTS eval_votes (          -- a candidate against the baseline on one task
  run_id     TEXT NOT NULL REFERENCES eval_runs(id),
  task_id    TEXT NOT NULL,
  contestant INTEGER NOT NULL,                   -- the candidate
  voter      TEXT NOT NULL,                      -- judge | human
  winner     TEXT NOT NULL,                      -- candidate | baseline | tie | none
  created_at INTEGER NOT NULL,
  PRIMARY KEY (run_id, task_id, contestant, voter)
);
