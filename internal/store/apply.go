package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/bits"
	"slices"
	"strconv"

	"github.com/710leo/tokendot/internal/model"
)

// ------------------------------------------------------------ source files

const fileCols = `path, agent, COALESCE(session_id,''), size, mtime_ms, committed_off, parser_version,
	COALESCE(unknown_types,''), COALESCE(last_error,''), COALESCE(missing_since,0), stamp`

func scanFile(sc interface{ Scan(...any) error }) (FileState, error) {
	var f FileState
	var unknown string
	if err := sc.Scan(&f.Path, &f.Agent, &f.SessionID, &f.Size, &f.MtimeMS, &f.CommittedOff,
		&f.ParserVersion, &unknown, &f.LastError, &f.MissingSince, &f.Stamp); err != nil {
		return f, err
	}
	if unknown != "" {
		if err := json.Unmarshal([]byte(unknown), &f.UnknownTypes); err != nil {
			return f, fmt.Errorf("store: unknown_types of %s: %w", f.Path, err)
		}
	}
	return f, nil
}

// File returns the stored state for a source file.
func (s *Store) File(ctx context.Context, path string) (FileState, bool, error) {
	f, err := scanFile(s.r.QueryRowContext(ctx, "SELECT "+fileCols+" FROM source_files WHERE path = ?", path))
	if errors.Is(err, sql.ErrNoRows) {
		return FileState{}, false, nil
	}
	if err != nil {
		return FileState{}, false, err
	}
	return f, true, nil
}

// Files returns the stored state of every known source file, ordered by path.
func (s *Store) Files(ctx context.Context) ([]FileState, error) {
	rows, err := s.r.QueryContext(ctx, "SELECT "+fileCols+" FROM source_files ORDER BY path")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FileState{}
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func saveFile(ctx context.Context, tx *sql.Tx, f FileState) error {
	var unknown any
	if len(f.UnknownTypes) > 0 {
		b, err := json.Marshal(f.UnknownTypes)
		if err != nil {
			return err
		}
		unknown = string(b)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO source_files(path, agent, session_id, size, mtime_ms, committed_off,
			parser_version, unknown_types, last_error, missing_since, stamp)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET agent = excluded.agent, session_id = excluded.session_id,
			size = excluded.size, mtime_ms = excluded.mtime_ms, committed_off = excluded.committed_off,
			parser_version = excluded.parser_version, unknown_types = excluded.unknown_types,
			last_error = excluded.last_error, missing_since = excluded.missing_since, stamp = excluded.stamp`,
		f.Path, f.Agent, nullStr(f.SessionID), f.Size, f.MtimeMS, f.CommittedOff, f.ParserVersion,
		unknown, nullStr(f.LastError), nullInt(f.MissingSince), f.Stamp)
	return err
}

// MarkMissing records that a source file no longer exists. Its data stays.
func (s *Store) MarkMissing(ctx context.Context, path string, at int64) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE source_files SET missing_since = ? WHERE path = ?", at, path); err != nil {
			return err
		}
		// An Antigravity session can still be read from its other local copy.
		_, err := tx.ExecContext(ctx, `UPDATE sessions SET file_path = COALESCE((
			SELECT path FROM source_files
			WHERE session_id = sessions.id AND missing_since IS NULL AND last_error IS NULL
			ORDER BY mtime_ms DESC, path LIMIT 1
		), file_path) WHERE agent = ? AND file_path = ?`, model.AgentAgy, path)
		return err
	})
}

// RenameFile moves what is stored of a session file to the name the agent has
// given it since. The file is there again if it was marked missing.
func (s *Store) RenameFile(ctx context.Context, from, to string) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE source_files SET path = ?, missing_since = NULL WHERE path = ?", to, from); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE sessions SET file_path = ? WHERE file_path = ?", to, from)
		return err
	})
}

// ------------------------------------------------------------------ writer

// writer carries the state of one write transaction: the hours whose rollups
// must be recomputed and the top-level sessions that need reconciliation.
type writer struct {
	ctx    context.Context
	tx     *sql.Tx
	cutoff int64
	pricer Pricer
	dirty  map[int64]struct{}
	tops   map[string]struct{}
	// started caches session start times for the ownership rule; sessions
	// are upserted before any record, so the values are final for the batch.
	started map[string]int64
}

func (s *Store) newWriter(ctx context.Context, tx *sql.Tx) (*writer, error) {
	cutoff, err := retentionCutoff(ctx, tx)
	if err != nil {
		return nil, err
	}
	return &writer{ctx: ctx, tx: tx, cutoff: cutoff, pricer: s.getPricer(),
		dirty: map[int64]struct{}{}, tops: map[string]struct{}{}, started: map[string]int64{}}, nil
}

// incomingOwns decides who keeps a record that two sessions emit with the
// same ID, as happens when a resumed or forked session copies the history of
// the original. The session that started first owns it, ties going to the
// smaller ID, so the result does not depend on ingest order.
func (w *writer) incomingOwns(stored, incoming string) (bool, error) {
	if stored == incoming {
		return true, nil
	}
	a, okA, err := w.startedAt(stored)
	if err != nil {
		return false, err
	}
	b, okB, err := w.startedAt(incoming)
	if err != nil {
		return false, err
	}
	if !okA || !okB {
		// A missing incoming session fails the insert on its foreign key;
		// a missing stored one cannot happen for the same reason.
		return true, nil
	}
	if a != b {
		return b < a, nil
	}
	return incoming < stored, nil
}

func (w *writer) startedAt(id string) (int64, bool, error) {
	if v, ok := w.started[id]; ok {
		return v, true, nil
	}
	var v int64
	err := w.tx.QueryRowContext(w.ctx, "SELECT started_at FROM sessions WHERE id = ?", id).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	w.started[id] = v
	return v, true, nil
}

func (w *writer) markHour(ts int64) { w.dirty[hourOf(ts)] = struct{}{} }

// markSessionHours marks every hour that holds a request of the session.
func (w *writer) markSessionHours(id string) error {
	rows, err := w.tx.QueryContext(w.ctx, "SELECT DISTINCT ts FROM requests WHERE session_id = ?", id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var ts int64
		if err := rows.Scan(&ts); err != nil {
			return err
		}
		w.markHour(ts)
	}
	return rows.Err()
}

// touch queues the top-level session of id for reconciliation. Subagents
// count toward their parent, which may not have a row yet.
func (w *writer) touch(id string) error {
	var parent sql.NullString
	err := w.tx.QueryRowContext(w.ctx, "SELECT parent_id FROM sessions WHERE id = ?", id).Scan(&parent)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if parent.Valid && parent.String != "" {
		id = parent.String
	}
	w.tops[id] = struct{}{}
	return nil
}

// Apply stores one parsed batch in a single transaction.
func (s *Store) Apply(ctx context.Context, b Batch) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		w, err := s.newWriter(ctx, tx)
		if err != nil {
			return err
		}
		if err := w.projects(b.Projects); err != nil {
			return fmt.Errorf("store: projects: %w", err)
		}
		if err := w.sessions(b.Sessions); err != nil {
			return fmt.Errorf("store: sessions: %w", err)
		}
		if err := w.requests(b.Requests); err != nil {
			return fmt.Errorf("store: requests: %w", err)
		}
		if err := w.leaves(b); err != nil {
			return err
		}
		if err := w.reconcileTops(); err != nil {
			return fmt.Errorf("store: reconcile: %w", err)
		}
		if err := w.recomputeRollups(); err != nil {
			return fmt.Errorf("store: rollups: %w", err)
		}
		if b.File.Path != "" {
			if err := saveFile(ctx, tx, b.File); err != nil {
				return fmt.Errorf("store: source file: %w", err)
			}
		}
		return nil
	})
}

func (w *writer) projects(m map[string]ProjectInfo) error {
	// Sorted so that new projects get the same IDs however a batch is split.
	cwds := make([]string, 0, len(m))
	for cwd := range m {
		cwds = append(cwds, cwd)
	}
	slices.Sort(cwds)
	for _, cwd := range cwds {
		p := m[cwd]
		if cwd == "" || p.Root == "" {
			continue
		}
		if _, err := w.tx.ExecContext(w.ctx,
			"INSERT INTO projects(root, name, kind) VALUES(?, ?, ?) ON CONFLICT(root) DO NOTHING",
			p.Root, p.Name, p.Kind); err != nil {
			return err
		}
		var id int64
		if err := w.tx.QueryRowContext(w.ctx, "SELECT id FROM projects WHERE root = ?", p.Root).Scan(&id); err != nil {
			return err
		}
		if _, err := w.tx.ExecContext(w.ctx, `INSERT INTO cwd_projects(cwd, project_id, manual) VALUES(?, ?, 0)
			ON CONFLICT(cwd) DO UPDATE SET project_id = excluded.project_id WHERE cwd_projects.manual = 0`,
			cwd, id); err != nil {
			return err
		}
	}
	return nil
}

func (w *writer) sessions(list []model.Session) error {
	if len(list) == 0 {
		return nil
	}
	get, err := w.tx.PrepareContext(w.ctx, "SELECT agent, COALESCE(project_id, 0) FROM sessions WHERE id = ?")
	if err != nil {
		return err
	}
	defer get.Close()
	// sessions is referenced by other tables, so it is upserted in place
	// rather than replaced. With Antigravity mirrors, keep the path that
	// supplied the latest session activity unless that file is missing.
	up, err := w.tx.PrepareContext(w.ctx, `INSERT INTO sessions(id, agent, parent_id, project_id, cwd, title,
			client, cli_version, started_at, last_at, file_path)
		VALUES(?1, ?2, ?3, (SELECT project_id FROM cwd_projects WHERE cwd = ?4), ?4, ?5, ?6, ?7, ?8, ?9, ?10)
		ON CONFLICT(id) DO UPDATE SET
			agent = excluded.agent,
			parent_id = COALESCE(excluded.parent_id, sessions.parent_id),
			cwd = COALESCE(excluded.cwd, sessions.cwd),
			title = COALESCE(excluded.title, sessions.title),
			client = COALESCE(excluded.client, sessions.client),
			cli_version = COALESCE(excluded.cli_version, sessions.cli_version),
			project_id = COALESCE((SELECT project_id FROM cwd_projects
				WHERE cwd = COALESCE(excluded.cwd, sessions.cwd)), sessions.project_id),
			started_at = MIN(sessions.started_at, excluded.started_at),
			last_at = MAX(sessions.last_at, excluded.last_at),
			file_path = CASE
				WHEN excluded.agent = 'agy' AND (excluded.last_at < sessions.last_at OR
					(excluded.last_at = sessions.last_at AND excluded.file_path > sessions.file_path))
					AND NOT EXISTS (SELECT 1 FROM source_files
						WHERE path = sessions.file_path AND missing_since IS NOT NULL)
				THEN sessions.file_path ELSE excluded.file_path END`)
	if err != nil {
		return err
	}
	defer up.Close()
	for _, ss := range list {
		var oldAgent string
		var oldProject int64
		err := get.QueryRowContext(w.ctx, ss.ID).Scan(&oldAgent, &oldProject)
		existed := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err := up.ExecContext(w.ctx, ss.ID, ss.Agent, nullStr(ss.ParentID), nullStr(ss.Cwd),
			nullStr(ss.Title), nullStr(ss.Client), nullStr(ss.CLIVersion), ss.StartedAt, ss.LastAt, ss.FilePath); err != nil {
			return err
		}
		if existed {
			var agent string
			var project int64
			if err := get.QueryRowContext(w.ctx, ss.ID).Scan(&agent, &project); err != nil {
				return err
			}
			// Agent and project are rollup dimensions, so every hour of this
			// session's requests moves to another rollup row.
			if agent != oldAgent || project != oldProject {
				if err := w.markSessionHours(ss.ID); err != nil {
					return err
				}
			}
		}
		if err := w.touch(ss.ID); err != nil {
			return err
		}
	}
	return nil
}

const requestCols = `id, session_id, turn_id, agent, ts, model, effort, origin, kind,
	input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens,
	reasoning_tokens, cost_usd, started_at, duration_ms, ttft_ms, thinking_ms, gen_tokens, gen_ms,
	body_bytes, image_bytes, error_type, error_status, src_off`

const insertRequest = "INSERT OR REPLACE INTO requests(" + requestCols + ") VALUES(" +
	"?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)"

func requestArgs(r model.Request) []any {
	return []any{r.ID, r.SessionID, nullStr(r.TurnID), r.Agent, r.TS, r.Model, nullStr(r.Effort),
		string(r.Origin), string(r.Kind), r.InputTokens, r.OutputTokens, r.CacheReadTokens,
		r.CacheWriteTokens, r.CacheWrite1hTokens, r.ReasoningTokens, nullFloatPtr(r.CostUSD),
		nullInt(r.StartedAt), nullIntPtr(r.DurationMS), nullIntPtr(r.TTFTMS), nullIntPtr(r.ThinkingMS),
		nullIntPtr(r.GenTokens), nullIntPtr(r.GenMS), nullIntPtr(r.BodyBytes), nullIntPtr(r.ImageBytes),
		nullStr(r.ErrorType), nullInt(int64(r.ErrorStatus)), r.SrcOff}
}

func (w *writer) requests(list []model.Request) error {
	if len(list) == 0 {
		return nil
	}
	old, err := w.tx.PrepareContext(w.ctx, "SELECT ts, session_id FROM requests WHERE id = ?")
	if err != nil {
		return err
	}
	defer old.Close()
	ins, err := w.tx.PrepareContext(w.ctx, insertRequest)
	if err != nil {
		return err
	}
	defer ins.Close()
	seen := map[string]struct{}{}
	touchOnce := func(id string) error {
		if _, ok := seen[id]; ok {
			return nil
		}
		seen[id] = struct{}{}
		return w.touch(id)
	}
	for _, r := range list {
		var ts int64
		var owner string
		switch err := old.QueryRowContext(w.ctx, r.ID).Scan(&ts, &owner); {
		case err == nil:
			own, err := w.incomingOwns(owner, r.SessionID)
			if err != nil {
				return err
			}
			if !own {
				continue
			}
			// The old hour is recomputed by joining sessions afresh, which
			// also covers a change of owner and with it of project or agent.
			w.markHour(ts)
			if owner != r.SessionID {
				if err := touchOnce(owner); err != nil {
					return err
				}
			}
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		if _, err := ins.ExecContext(w.ctx, requestArgs(r)...); err != nil {
			return fmt.Errorf("request %s: %w", r.ID, err)
		}
		w.markHour(r.TS)
		if err := touchOnce(r.SessionID); err != nil {
			return err
		}
	}
	return nil
}

func boolPtrArg(p *bool) any {
	if p == nil {
		return nil
	}
	if *p {
		return 1
	}
	return 0
}

// leaves writes the tables nothing else references.
func (w *writer) leaves(b Batch) error {
	type stmt struct {
		name, sql string
		n         int
		args      func(i int) []any
		// table and key are set for the tables under the ownership rule.
		table string
		key   func(i int) (id, session string)
	}
	samples := w.limitSamples(b.RateLimits)
	stmts := []stmt{
		{name: "turns", table: "turns", key: func(i int) (string, string) { return b.Turns[i].ID, b.Turns[i].SessionID },
			sql: `INSERT OR REPLACE INTO turns(id, session_id, agent, started_at, duration_ms, ttft_ms, model,
			origin, ended, prompt_chars, prompt_flags, src_off) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, n: len(b.Turns), args: func(i int) []any {
				t := b.Turns[i]
				return []any{t.ID, t.SessionID, t.Agent, t.StartedAt, nullIntPtr(t.DurationMS), nullIntPtr(t.TTFTMS),
					nullStr(t.Model), string(t.Origin), t.Ended, t.PromptChars, t.PromptFlags, t.SrcOff}
			}},
		{name: "tool calls", table: "tool_calls", key: func(i int) (string, string) { return b.ToolCalls[i].ID, b.ToolCalls[i].SessionID },
			sql: `INSERT OR REPLACE INTO tool_calls(id, session_id, turn_id, ts, name, kind, model, origin,
			ok, duration_ms, result_chars, input_hash, verify, lines_added, lines_removed, exts, git_commit, pr_create, src_off)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, n: len(b.ToolCalls), args: func(i int) []any {
				c := b.ToolCalls[i]
				return []any{c.ID, c.SessionID, nullStr(c.TurnID), c.TS, c.Name, c.Kind, nullStr(c.Model),
					string(c.Origin), boolPtrArg(c.OK), nullIntPtr(c.DurationMS), c.ResultChars, nullStr(c.InputHash), c.Verify,
					nullCountPtr(c.LinesAdded), nullCountPtr(c.LinesRemoved), nullStr(c.Exts), c.GitCommit, c.PRCreate, c.SrcOff}
			}},
		{name: "events", table: "session_events", key: func(i int) (string, string) { return b.Events[i].ID, b.Events[i].SessionID },
			sql: `INSERT OR REPLACE INTO session_events(id, session_id, ts, kind, data, src_off)
			VALUES(?,?,?,?,?,?)`, n: len(b.Events), args: func(i int) []any {
				e := b.Events[i]
				return []any{e.ID, e.SessionID, e.TS, e.Kind, nullStr(e.Data), e.SrcOff}
			}},
		{name: "reported costs", sql: `INSERT OR REPLACE INTO reported_costs(session_id, seq, model, ts, input_tokens,
			output_tokens, cache_read_tokens, cache_write_tokens, cost_usd, src_off)
			VALUES(?,?,?,?,?,?,?,?,?,?)`, n: len(b.Reported), args: func(i int) []any {
			c := b.Reported[i]
			return []any{c.SessionID, c.Seq, c.Model, c.TS, c.InputTokens, c.OutputTokens, c.CacheReadTokens,
				c.CacheWriteTokens, c.CostUSD, c.SrcOff}
		}},
		// Only the newest snapshot per (agent, name) is kept.
		{name: "rate limits", sql: `INSERT INTO rate_limits(agent, name, ts, used_percent, window_minutes, resets_at, plan_type)
			VALUES(?,?,?,?,?,?,?)
			ON CONFLICT(agent, name) DO UPDATE SET ts = excluded.ts, used_percent = excluded.used_percent,
				window_minutes = excluded.window_minutes, resets_at = excluded.resets_at, plan_type = excluded.plan_type
			WHERE excluded.ts >= rate_limits.ts`, n: len(b.RateLimits), args: func(i int) []any {
			l := b.RateLimits[i]
			return []any{l.Agent, l.Name, l.TS, l.UsedPercent, l.WindowMinutes, l.ResetsAt, nullStr(l.PlanType)}
		}},
		// The history keeps a reading only when it differs from the one
		// before it in time, so a window that holds still adds no rows.
		{name: "rate limit samples", sql: `INSERT OR IGNORE INTO rate_limit_samples(agent, window_minutes, ts, used_percent, resets_at)
			SELECT ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM (SELECT used_percent, resets_at FROM rate_limit_samples
				WHERE agent = ? AND window_minutes = ? AND ts <= ? ORDER BY ts DESC LIMIT 1)
				WHERE used_percent = ? AND abs(resets_at - ?) <= ?)`, n: len(samples), args: func(i int) []any {
			l := samples[i]
			return []any{l.Agent, l.WindowMinutes, l.TS, l.UsedPercent, l.ResetsAt,
				l.Agent, l.WindowMinutes, l.TS, l.UsedPercent, l.ResetsAt, model.ResetSlack}
		}},
	}
	for _, st := range stmts {
		if st.n == 0 {
			continue
		}
		if err := w.exec(st.sql, st.table, st.n, st.args, st.key); err != nil {
			return fmt.Errorf("store: %s: %w", st.name, err)
		}
	}
	seen := map[string]struct{}{}
	for _, c := range b.Reported {
		if _, ok := seen[c.SessionID]; ok {
			continue
		}
		seen[c.SessionID] = struct{}{}
		if err := w.touch(c.SessionID); err != nil {
			return err
		}
	}
	return nil
}

// limitSamples picks the readings the limit history can use: a window of
// known length, at or after the retention cutoff, and not past its reset at
// the moment it was taken, which only a reading copied from older history
// can be.
func (w *writer) limitSamples(ls []model.RateLimit) []model.RateLimit {
	var out []model.RateLimit
	for _, l := range ls {
		if l.WindowMinutes > 0 && l.TS >= w.cutoff && (l.ResetsAt <= 0 || l.ResetsAt > l.TS) {
			out = append(out, l)
		}
	}
	return out
}

// exec runs an insert for n records. When table is set, a record whose ID is
// stored under a session that owns it more strongly is skipped.
func (w *writer) exec(insert, table string, n int, args func(int) []any, key func(int) (string, string)) error {
	p, err := w.tx.PrepareContext(w.ctx, insert)
	if err != nil {
		return err
	}
	defer p.Close()
	var get *sql.Stmt
	if table != "" {
		if get, err = w.tx.PrepareContext(w.ctx, "SELECT session_id FROM "+table+" WHERE id = ?"); err != nil {
			return err
		}
		defer get.Close()
	}
	for i := range n {
		if get != nil {
			id, sid := key(i)
			var owner string
			switch err := get.QueryRowContext(w.ctx, id).Scan(&owner); {
			case err == nil:
				own, err := w.incomingOwns(owner, sid)
				if err != nil {
					return err
				}
				if !own {
					continue
				}
			case !errors.Is(err, sql.ErrNoRows):
				return err
			}
		}
		if _, err := p.ExecContext(w.ctx, args(i)...); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------- reconciliation

func (w *writer) reconcileTops() error {
	tops := make([]string, 0, len(w.tops))
	for id := range w.tops {
		tops = append(tops, id)
	}
	slices.Sort(tops)
	for _, id := range tops {
		if err := w.reconcile(id); err != nil {
			return fmt.Errorf("session %s: %w", id, err)
		}
	}
	return nil
}

// Rederive re-derives the unrecorded rows of every Claude Code session once
// after the reconciliation rules change, so rows stored under the old rules
// do not wait for their session to be touched again. Call it after SetPricer:
// derived rows are priced when written.
func (s *Store) Rederive(ctx context.Context) error {
	if s.getPricer() == nil {
		return errors.New("store: Rederive called before SetPricer")
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		var v string
		err := tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", derivedKey).Scan(&v)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if n, _ := strconv.Atoi(v); n >= derivedVersion {
			return nil
		}
		w, err := s.newWriter(ctx, tx)
		if err != nil {
			return err
		}
		var ids []string
		rows, err := tx.QueryContext(ctx, `SELECT session_id FROM reported_costs
			UNION SELECT session_id FROM requests WHERE kind = 'unrecorded'`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range ids {
			if err := w.touch(id); err != nil {
				return err
			}
		}
		if err := w.reconcileTops(); err != nil {
			return fmt.Errorf("store: reconcile: %w", err)
		}
		if err := w.recomputeRollups(); err != nil {
			return fmt.Errorf("store: rollups: %w", err)
		}
		_, err = tx.ExecContext(ctx,
			"INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value",
			derivedKey, strconv.Itoa(derivedVersion))
		return err
	})
}

// majorityOrigin is the most frequent origin among the session's own message
// requests, ties broken by name, and automation when it has none.
const majorityOrigin = `COALESCE((SELECT origin FROM requests WHERE session_id = %s AND kind = 'message'
	GROUP BY origin ORDER BY COUNT(*) DESC, origin LIMIT 1), 'automation')`

// reconcile re-derives the unrecorded rows of one top-level session from its
// newest reported totals.
func (w *writer) reconcile(top string) error {
	var agent string
	var started int64
	err := w.tx.QueryRowContext(w.ctx, "SELECT agent, started_at FROM sessions WHERE id = ?", top).Scan(&agent, &started)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // the parent has not been ingested yet
	}
	if err != nil {
		return err
	}
	if agent != model.AgentClaudeCode {
		return nil
	}
	// A session that started before the retention cutoff may have lost
	// requests to pruning; re-deriving would count them as unrecorded. Its
	// derived rows stay exactly as they are.
	if started < w.cutoff {
		return nil
	}

	old, err := loadRequests(w.ctx, w.tx, "SELECT "+requestCols+" FROM requests WHERE session_id = ? AND kind = 'unrecorded'", top)
	if err != nil {
		return err
	}
	stale := make(map[string]model.Request, len(old))
	for _, r := range old {
		stale[r.ID] = r
	}

	var seq sql.NullInt64
	if err := w.tx.QueryRowContext(w.ctx, "SELECT MAX(seq) FROM reported_costs WHERE session_id = ?", top).Scan(&seq); err != nil {
		return err
	}
	var fresh []model.Request
	if seq.Valid {
		if fresh, err = w.derive(top, agent, seq.Int64); err != nil {
			return err
		}
	}

	// Only rows that changed are written, and only their hours are rolled up
	// again: the session is reconciled on every batch that touches it, and
	// its usage up to the report rarely changes.
	for _, r := range fresh {
		if o, ok := stale[r.ID]; ok {
			delete(stale, r.ID)
			if sameDerived(o, r) {
				continue
			}
			w.markHour(o.TS)
		}
		if _, err := w.tx.ExecContext(w.ctx, insertRequest, requestArgs(r)...); err != nil {
			return err
		}
		w.markHour(r.TS)
	}
	for id, o := range stale {
		if _, err := w.tx.ExecContext(w.ctx, "DELETE FROM requests WHERE id = ?", id); err != nil {
			return err
		}
		w.markHour(o.TS)
	}
	return nil
}

// hourUse is one model's parsed usage in one hour of a session.
type hourUse struct{ in, out, cr, cw, cw1h int64 }

func (u hourUse) total() int64 { return u.in + u.out + u.cr + u.cw }

// sessionUse is a top-level session's parsed usage up to a report, by hour:
// the weights its unrecorded usage is spread by.
type sessionUse struct {
	hours   []int64                      // ascending
	last    map[int64]int64              // the latest request in each hour
	all     map[int64]int64              // tokens of every model in each hour
	byModel map[string]map[int64]hourUse // tokens of one model in each hour
}

func (w *writer) sessionUse(top string, until int64) (*sessionUse, error) {
	u := &sessionUse{last: map[int64]int64{}, all: map[int64]int64{}, byModel: map[string]map[int64]hourUse{}}
	rows, err := w.tx.QueryContext(w.ctx, `SELECT ts - ts % ?3, model, MAX(ts), SUM(input_tokens), SUM(output_tokens),
			SUM(cache_read_tokens), SUM(cache_write_tokens), SUM(cache_write_1h_tokens)
		FROM requests
		WHERE session_id IN (SELECT ?1 UNION ALL SELECT id FROM sessions WHERE parent_id = ?1)
			AND kind IN ('message', 'advisor') AND ts <= ?2
		GROUP BY 1, 2`, top, until, hourMS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var h, last int64
		var m string
		var v hourUse
		if err := rows.Scan(&h, &m, &last, &v.in, &v.out, &v.cr, &v.cw, &v.cw1h); err != nil {
			return nil, err
		}
		if _, ok := u.last[h]; !ok {
			u.hours = append(u.hours, h)
		}
		u.last[h] = max(u.last[h], last)
		u.all[h] += v.total()
		if u.byModel[m] == nil {
			u.byModel[m] = map[int64]hourUse{}
		}
		u.byModel[m][h] = v
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.Sort(u.hours)
	return u, nil
}

// weights picks what one token type of a model's difference is spread by:
// the model's own usage of that type, else the model's usage of every type,
// else the usage of every model. Nil means the session recorded nothing.
func (u *sessionUse) weights(m string, of func(hourUse) int64) map[int64]int64 {
	for _, tier := range []func(int64) int64{
		func(h int64) int64 { return of(u.byModel[m][h]) },
		func(h int64) int64 { return u.byModel[m][h].total() },
		func(h int64) int64 { return u.all[h] },
	} {
		ws, sum := map[int64]int64{}, int64(0)
		for _, h := range u.hours {
			if v := tier(h); v > 0 {
				ws[h] = v
				sum += v
			}
		}
		if sum > 0 {
			return ws
		}
	}
	return nil
}

// derive computes the unrecorded rows of a top-level session from its report
// seq. Each model's difference is spread over the
// hours of the session's own usage up to the report, one row per hour, and
// the rows add up to the difference exactly.
func (w *writer) derive(top, agent string, seq int64) ([]model.Request, error) {
	type reported struct {
		model           string
		ts, srcOff      int64
		in, out, cr, cw int64
	}
	var reps []reported
	rows, err := w.tx.QueryContext(w.ctx, `SELECT model, ts, src_off, input_tokens, output_tokens, cache_read_tokens,
		cache_write_tokens FROM reported_costs WHERE session_id = ? AND seq = ? ORDER BY model`, top, seq)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r reported
		if err := rows.Scan(&r.model, &r.ts, &r.srcOff, &r.in, &r.out, &r.cr, &r.cw); err != nil {
			rows.Close()
			return nil, err
		}
		reps = append(reps, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var origin string
	if err := w.tx.QueryRowContext(w.ctx, "SELECT "+fmt.Sprintf(majorityOrigin, "?"), top).Scan(&origin); err != nil {
		return nil, err
	}
	// The models of one report share its time, so this is one query.
	uses := map[int64]*sessionUse{}
	var out []model.Request
	for _, rep := range reps {
		u := uses[rep.ts]
		if u == nil {
			if u, err = w.sessionUse(top, rep.ts); err != nil {
				return nil, err
			}
			uses[rep.ts] = u
		}
		var parsed hourUse
		for _, v := range u.byModel[rep.model] {
			parsed.in, parsed.out, parsed.cr, parsed.cw, parsed.cw1h = parsed.in+v.in, parsed.out+v.out, parsed.cr+v.cr,
				parsed.cw+v.cw, parsed.cw1h+v.cw1h
		}

		// rowAt returns the row of hour h, created at ts on first use.
		byHour := map[int64]*model.Request{}
		var order []int64
		rowAt := func(h, ts int64) *model.Request {
			if r := byHour[h]; r != nil {
				return r
			}
			r := &model.Request{
				ID:        "cc:unrec:" + rawID(top) + ":" + rep.model + ":" + strconv.FormatInt(h, 10),
				SessionID: top, Agent: agent, TS: ts, Model: rep.model, Origin: model.Origin(origin),
				Kind: model.KindUnrecorded, SrcOff: rep.srcOff,
			}
			byHour[h] = r
			order = append(order, h)
			return r
		}
		for _, d := range []struct {
			diff int64
			of   func(hourUse) int64
			dst  func(*model.Request) *int64
		}{
			{rep.in - parsed.in, func(v hourUse) int64 { return v.in }, func(r *model.Request) *int64 { return &r.InputTokens }},
			{rep.out - parsed.out, func(v hourUse) int64 { return v.out }, func(r *model.Request) *int64 { return &r.OutputTokens }},
			{rep.cr - parsed.cr, func(v hourUse) int64 { return v.cr }, func(r *model.Request) *int64 { return &r.CacheReadTokens }},
			{rep.cw - parsed.cw, func(v hourUse) int64 { return v.cw }, func(r *model.Request) *int64 { return &r.CacheWriteTokens }},
		} {
			if d.diff <= 0 {
				continue
			}
			ws := u.weights(rep.model, d.of)
			if ws == nil {
				*d.dst(rowAt(hourOf(rep.ts), rep.ts)) += d.diff
				continue
			}
			var sum int64
			for _, v := range ws {
				sum += v
			}
			// Cumulative shares round down at every step, so the parts add
			// up to the whole.
			var cum, given int64
			for _, h := range u.hours {
				if ws[h] == 0 {
					continue
				}
				cum += ws[h]
				part := share(d.diff, cum, sum) - given
				given += part
				if part > 0 {
					*d.dst(rowAt(h, u.last[h])) += part
				}
			}
		}
		slices.Sort(order)
		for _, h := range order {
			r := byHour[h]
			r.CacheWrite1hTokens = share(r.CacheWriteTokens, parsed.cw1h, parsed.cw)
			if w.pricer != nil {
				r.CostUSD = w.pricer(*r)
			}
			out = append(out, *r)
		}
	}
	return out, nil
}

// sameDerived reports whether storing b over a would change nothing.
func sameDerived(a, b model.Request) bool {
	return a.SessionID == b.SessionID && a.Agent == b.Agent && a.TS == b.TS && a.Model == b.Model &&
		a.Origin == b.Origin && a.Kind == b.Kind && a.SrcOff == b.SrcOff &&
		a.InputTokens == b.InputTokens && a.OutputTokens == b.OutputTokens && a.CacheReadTokens == b.CacheReadTokens &&
		a.CacheWriteTokens == b.CacheWriteTokens && a.CacheWrite1hTokens == b.CacheWrite1hTokens &&
		(a.CostUSD == nil) == (b.CostUSD == nil) && (a.CostUSD == nil || *a.CostUSD == *b.CostUSD)
}

// share returns floor(total * part / whole) without overflow, or 0 when whole
// is 0. A part larger than whole (inconsistent input) yields total.
func share(total, part, whole int64) int64 {
	if whole <= 0 || total <= 0 || part <= 0 {
		return 0
	}
	if part >= whole {
		return total
	}
	hi, lo := bits.Mul64(uint64(total), uint64(part))
	q, _ := bits.Div64(hi, lo, uint64(whole))
	return int64(q)
}

// ----------------------------------------------------------------- rollups

// rollupSelect groups requests the way rollup_hourly stores them. The hour
// expression is bound by the caller.
const rollupSelect = `SELECT %s, s.agent, r.model, COALESCE(s.project_id, 0), r.origin, r.kind,
		COUNT(*), SUM(r.error_type IS NOT NULL),
		SUM(r.input_tokens), SUM(r.output_tokens), SUM(r.cache_read_tokens), SUM(r.cache_write_tokens),
		SUM(r.reasoning_tokens), SUM(COALESCE(r.cost_usd, 0)),
		SUM(r.error_type IS NULL AND r.cost_usd IS NULL)
	FROM requests r JOIN sessions s ON s.id = r.session_id
	WHERE %s
	GROUP BY 1, 2, 3, 4, 5, 6`

const rollupInsert = `INSERT INTO rollup_hourly(hour, agent, model, project_id, origin, kind, requests, errors,
	input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, cost_usd,
	unpriced_requests) `

// recomputeRollups rewrites the rollup rows of every dirty hour that is not
// before the retention cutoff.
func (w *writer) recomputeRollups() error {
	if len(w.dirty) == 0 {
		return nil
	}
	hours := make([]int64, 0, len(w.dirty))
	for h := range w.dirty {
		if h >= w.cutoff {
			hours = append(hours, h)
		}
	}
	slices.Sort(hours)
	del, err := w.tx.PrepareContext(w.ctx, "DELETE FROM rollup_hourly WHERE hour = ?")
	if err != nil {
		return err
	}
	defer del.Close()
	ins, err := w.tx.PrepareContext(w.ctx, rollupInsert+fmt.Sprintf(rollupSelect, "?1", "r.ts >= ?1 AND r.ts < ?2"))
	if err != nil {
		return err
	}
	defer ins.Close()
	for _, h := range hours {
		if _, err := del.ExecContext(w.ctx, h); err != nil {
			return err
		}
		if _, err := ins.ExecContext(w.ctx, h, h+hourMS); err != nil {
			return err
		}
	}
	w.dirty = map[int64]struct{}{}
	return nil
}

// rebuildRollups recomputes every hour at or after the cutoff from scratch.
func rebuildRollups(ctx context.Context, tx *sql.Tx, cutoff int64) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM rollup_hourly WHERE hour >= ?", cutoff); err != nil {
		return err
	}
	hourExpr := "r.ts - (r.ts % " + strconv.FormatInt(hourMS, 10) + ")"
	_, err := tx.ExecContext(ctx, rollupInsert+fmt.Sprintf(rollupSelect, hourExpr, "r.ts >= ?"), ceilHour(cutoff))
	return err
}

// RebuildRollups recomputes rollup_hourly for every hour at or after the
// retention cutoff.
func (s *Store) RebuildRollups(ctx context.Context) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		cutoff, err := retentionCutoff(ctx, tx)
		if err != nil {
			return err
		}
		return rebuildRollups(ctx, tx, cutoff)
	})
}

// RecordRequests stores usage that did not come from a session file, such as
// TokenDot's own model calls. The session merges like one from Apply, the
// requests follow the same ownership rule, and the touched hours are rolled
// up again; there is no source file and no reconciliation.
func (s *Store) RecordRequests(ctx context.Context, session model.Session, requests []model.Request) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		w, err := s.newWriter(ctx, tx)
		if err != nil {
			return err
		}
		if err := w.sessions([]model.Session{session}); err != nil {
			return fmt.Errorf("store: session: %w", err)
		}
		if err := w.requests(requests); err != nil {
			return fmt.Errorf("store: requests: %w", err)
		}
		if err := w.recomputeRollups(); err != nil {
			return fmt.Errorf("store: rollups: %w", err)
		}
		return nil
	})
}

// ------------------------------------------------------- reset and prune

// ResetFile deletes everything that came from one source file and sets its
// committed offset back to zero.
func (s *Store) ResetFile(ctx context.Context, path string) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		w, err := s.newWriter(ctx, tx)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT id, COALESCE(parent_id, '') FROM sessions WHERE file_path = ?", path)
		if err != nil {
			return err
		}
		deleted := map[string]bool{}
		var ids, parents []string
		for rows.Next() {
			var id, parent string
			if err := rows.Scan(&id, &parent); err != nil {
				rows.Close()
				return err
			}
			deleted[id] = true
			ids = append(ids, id)
			if parent != "" {
				parents = append(parents, parent)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range ids {
			if err := w.markSessionHours(id); err != nil {
				return err
			}
			// Children first: sessions is referenced by the others.
			for _, table := range []string{"requests", "turns", "tool_calls", "session_events", "reported_costs", "sessions"} {
				col := "session_id"
				if table == "sessions" {
					col = "id"
				}
				if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE "+col+" = ?", id); err != nil {
					return err
				}
			}
		}
		for _, p := range parents {
			if !deleted[p] {
				w.tops[p] = struct{}{}
			}
		}
		if err := w.reconcileTops(); err != nil {
			return err
		}
		if err := w.recomputeRollups(); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE source_files SET committed_off = 0 WHERE path = ?", path)
		return err
	})
}

// Prune deletes detail rows older than before and records the retention
// cutoff. The cutoff never moves back: an earlier value would let hours whose
// requests are already gone be recomputed from what is left.
func (s *Store) Prune(ctx context.Context, before int64) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		cutoff, err := retentionCutoff(ctx, tx)
		if err != nil {
			return err
		}
		for _, q := range []string{
			"DELETE FROM requests WHERE ts < ?",
			"DELETE FROM turns WHERE started_at < ?",
			"DELETE FROM tool_calls WHERE ts < ?",
			"DELETE FROM session_events WHERE ts < ?",
			"DELETE FROM rate_limit_samples WHERE ts < ?",
		} {
			if _, err := tx.ExecContext(ctx, q, before); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx,
			"INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value",
			retentionKey, strconv.FormatInt(max(cutoff, before), 10))
		return err
	})
}

// --------------------------------------------------------------- reprice

// Reprice recomputes cost_usd for every request and rebuilds the rollups.
func (s *Store) Reprice(ctx context.Context) error {
	pricer := s.getPricer()
	if pricer == nil {
		return errors.New("store: Reprice called before SetPricer")
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		upd, err := tx.PrepareContext(ctx, "UPDATE requests SET cost_usd = ? WHERE id = ?")
		if err != nil {
			return err
		}
		defer upd.Close()
		// Walk in id order in chunks so the cursor never sees its own updates
		// and memory stays bounded.
		const chunk = 5000
		after := ""
		for {
			batch, err := loadRequests(ctx, tx, `SELECT `+requestCols+` FROM requests WHERE id > ? ORDER BY id LIMIT ?`, after, chunk)
			if err != nil {
				return err
			}
			for _, r := range batch {
				if _, err := upd.ExecContext(ctx, nullFloatPtr(pricer(r)), r.ID); err != nil {
					return err
				}
			}
			if len(batch) < chunk {
				break
			}
			after = batch[len(batch)-1].ID
		}
		cutoff, err := retentionCutoff(ctx, tx)
		if err != nil {
			return err
		}
		return rebuildRollups(ctx, tx, cutoff)
	})
}

func loadRequests(ctx context.Context, q querier, query string, args ...any) ([]model.Request, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Request
	for rows.Next() {
		var r model.Request
		var turn, effort, errType sql.NullString
		var origin, kind string
		var cost sql.NullFloat64
		var started, dur, ttft, thinking, genTokens, genMS, body, image, status sql.NullInt64
		if err := rows.Scan(&r.ID, &r.SessionID, &turn, &r.Agent, &r.TS, &r.Model, &effort, &origin, &kind,
			&r.InputTokens, &r.OutputTokens, &r.CacheReadTokens, &r.CacheWriteTokens, &r.CacheWrite1hTokens,
			&r.ReasoningTokens, &cost, &started, &dur, &ttft, &thinking, &genTokens, &genMS, &body, &image,
			&errType, &status, &r.SrcOff); err != nil {
			return nil, err
		}
		r.TurnID, r.Effort, r.ErrorType = turn.String, effort.String, errType.String
		r.Origin, r.Kind = model.Origin(origin), model.RequestKind(kind)
		if cost.Valid {
			r.CostUSD = &cost.Float64
		}
		if dur.Valid {
			r.DurationMS = &dur.Int64
		}
		if ttft.Valid {
			r.TTFTMS = &ttft.Int64
		}
		if thinking.Valid {
			r.ThinkingMS = &thinking.Int64
		}
		if genTokens.Valid {
			r.GenTokens = &genTokens.Int64
		}
		if genMS.Valid {
			r.GenMS = &genMS.Int64
		}
		if body.Valid {
			r.BodyBytes = &body.Int64
		}
		if image.Valid {
			r.ImageBytes = &image.Int64
		}
		r.StartedAt = started.Int64
		r.ErrorStatus = int(status.Int64)
		out = append(out, r)
	}
	return out, rows.Err()
}
