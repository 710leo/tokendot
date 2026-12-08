package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/710leo/tokendot/internal/model"
)

const (
	defaultSessionLimit = 50
	maxSessionLimit     = 200
)

// Cursors encode the (started_at, id) of the last row of a page.
func encodeCursor(startedAt int64, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(startedAt, 10) + "|" + id))
}

func decodeCursor(c string) (int64, string, error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return 0, "", badQuery("bad cursor")
	}
	ts, id, ok := strings.Cut(string(b), "|")
	if !ok {
		return 0, "", badQuery("bad cursor")
	}
	n, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return 0, "", badQuery("bad cursor")
	}
	return n, id, nil
}

// Sessions lists top-level sessions that started within the range, or with
// q.Active that made a request within it, newest first, with their
// subagents folded in.
func (s *Store) Sessions(ctx context.Context, q SessionQuery) (SessionPage, error) {
	if err := validRange(q.Filter); err != nil {
		return SessionPage{}, err
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultSessionLimit
	}
	limit = min(limit, maxSessionLimit)

	conds := []string{"s.parent_id IS NULL"}
	var args []any
	add := func(c string, a ...any) {
		conds = append(conds, c)
		args = append(args, a...)
	}
	if q.Active && (q.From != 0 || q.To != 0) {
		// A subagent's request counts for its parent.
		var in []string
		var a []any
		if q.From != 0 {
			in, a = append(in, "r.ts >= ?"), append(a, q.From)
		}
		if q.To != 0 {
			in, a = append(in, "r.ts < ?"), append(a, q.To)
		}
		add(`s.id IN (SELECT COALESCE(c.parent_id, c.id) FROM requests r JOIN sessions c ON c.id = r.session_id
			WHERE `+strings.Join(in, " AND ")+`)`, a...)
	} else {
		if q.From != 0 {
			add("s.started_at >= ?", q.From)
		}
		if q.To != 0 {
			add("s.started_at < ?", q.To)
		}
	}
	if q.Agent != "" {
		add("s.agent = ?", q.Agent)
	}
	if q.ProjectID != 0 {
		add("s.project_id = ?", q.ProjectID)
	}
	if q.Model != "" {
		add(`(EXISTS (SELECT 1 FROM requests r WHERE r.session_id = s.id AND r.model = ?)
			OR EXISTS (SELECT 1 FROM sessions c JOIN requests r ON r.session_id = c.id
				WHERE c.parent_id = s.id AND r.model = ?))`, q.Model, q.Model)
	}
	if q.Origin != "" {
		add(fmt.Sprintf(majorityOrigin, "s.id")+" = ?", q.Origin)
	}
	if q.Cursor != "" {
		ts, id, err := decodeCursor(q.Cursor)
		if err != nil {
			return SessionPage{}, err
		}
		add("(s.started_at < ? OR (s.started_at = ? AND s.id < ?))", ts, ts, id)
	}
	args = append(args, limit+1)
	rows, err := s.r.QueryContext(ctx, `SELECT s.id, s.started_at FROM sessions s WHERE `+
		strings.Join(conds, " AND ")+` ORDER BY s.started_at DESC, s.id DESC LIMIT ?`, args...)
	if err != nil {
		return SessionPage{}, err
	}
	var ids []string
	var started []int64
	for rows.Next() {
		var id string
		var ts int64
		if err := rows.Scan(&id, &ts); err != nil {
			rows.Close()
			return SessionPage{}, err
		}
		ids = append(ids, id)
		started = append(started, ts)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return SessionPage{}, err
	}

	page := SessionPage{Items: []SessionRow{}}
	if len(ids) > limit {
		ids, started = ids[:limit], started[:limit]
		page.NextCursor = encodeCursor(started[limit-1], ids[limit-1])
	}
	items, err := s.sessionRows(ctx, ids)
	if err != nil {
		return SessionPage{}, err
	}
	page.Items = append(page.Items, items...)
	return page, nil
}

// sessionRows builds the rows of the given sessions, in the given order,
// each with its subagents folded in.
func (s *Store) sessionRows(ctx context.Context, ids []string) ([]SessionRow, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows := make([]SessionRow, len(ids))
	byID := map[string]*SessionRow{}
	in := placeholders(len(ids))

	r, err := s.r.QueryContext(ctx, `SELECT s.id, s.agent, COALESCE(s.title, ''), COALESCE(s.project_id, 0),
		COALESCE(p.name, ''), s.started_at, s.last_at
		FROM sessions s LEFT JOIN projects p ON p.id = s.project_id WHERE s.id IN (`+in+`)`, anys(ids)...)
	if err != nil {
		return nil, err
	}
	found := map[string]SessionRow{}
	for r.Next() {
		var row SessionRow
		if err := r.Scan(&row.ID, &row.Agent, &row.Title, &row.ProjectID, &row.Project, &row.StartedAt, &row.LastAt); err != nil {
			r.Close()
			return nil, err
		}
		found[row.ID] = row
	}
	r.Close()
	if err := r.Err(); err != nil {
		return nil, err
	}
	for i, id := range ids {
		rows[i] = found[id]
		rows[i].Origin = string(model.OriginAutomation)
		byID[id] = &rows[i]
	}

	// owner maps every member session (the session itself or a subagent) to
	// the row it is counted in.
	owner := map[string]string{}
	members := append([]string{}, ids...)
	for _, id := range ids {
		owner[id] = id
	}
	r, err = s.r.QueryContext(ctx, "SELECT id, parent_id, last_at FROM sessions WHERE parent_id IN ("+in+")", anys(ids)...)
	if err != nil {
		return nil, err
	}
	for r.Next() {
		var id, parent string
		var last int64
		if err := r.Scan(&id, &parent, &last); err != nil {
			r.Close()
			return nil, err
		}
		if _, dup := owner[id]; dup {
			continue
		}
		owner[id] = parent
		members = append(members, id)
		row := byID[parent]
		row.Subagents++
		row.LastAt = max(row.LastAt, last)
	}
	r.Close()
	if err := r.Err(); err != nil {
		return nil, err
	}
	inM := placeholders(len(members))
	margs := anys(members)

	type modelAgg struct {
		cost   float64
		tokens int64
	}
	models := map[string]map[string]*modelAgg{}
	err = s.each(ctx, `SELECT session_id, model, SUM(COALESCE(cost_usd, 0)),
			SUM(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens), SUM(error_type IS NOT NULL)
		FROM requests WHERE session_id IN (`+inM+`) GROUP BY 1, 2`, margs, func(sc func(...any) error) error {
		var sid, m string
		var a modelAgg
		var errs int64
		if err := sc(&sid, &m, &a.cost, &a.tokens, &errs); err != nil {
			return err
		}
		o := owner[sid]
		row := byID[o]
		row.CostUSD += a.cost
		row.Tokens += a.tokens
		row.Errors += errs
		if models[o] == nil {
			models[o] = map[string]*modelAgg{}
		}
		if models[o][m] == nil {
			models[o][m] = &modelAgg{}
		}
		models[o][m].cost += a.cost
		models[o][m].tokens += a.tokens
		return nil
	})
	if err != nil {
		return nil, err
	}
	for o, ms := range models {
		best, bestAgg := "", (*modelAgg)(nil)
		for m, a := range ms {
			if bestAgg == nil || a.cost > bestAgg.cost ||
				(a.cost == bestAgg.cost && (a.tokens > bestAgg.tokens || (a.tokens == bestAgg.tokens && m < best))) {
				best, bestAgg = m, a
			}
		}
		byID[o].Model = best
	}

	type originVote struct {
		origin string
		n      int64
	}
	votes := map[string]originVote{}
	err = s.each(ctx, `SELECT session_id, origin, COUNT(*) FROM requests
		WHERE session_id IN (`+in+`) AND kind = 'message' GROUP BY 1, 2`, anys(ids), func(sc func(...any) error) error {
		var sid string
		var v originVote
		if err := sc(&sid, &v.origin, &v.n); err != nil {
			return err
		}
		cur, ok := votes[sid]
		if !ok || v.n > cur.n || (v.n == cur.n && v.origin < cur.origin) {
			votes[sid] = v
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for sid, v := range votes {
		byID[sid].Origin = v.origin
	}

	// Every turn of the session itself counts, open ones included, so the
	// number matches the turn timeline of the detail view. Subagent turns add
	// to the active time only.
	err = s.each(ctx, `SELECT session_id, COUNT(*), COALESCE(SUM(duration_ms), 0) FROM turns
		WHERE session_id IN (`+inM+`) GROUP BY 1`, margs, func(sc func(...any) error) error {
		var sid string
		var n, ms int64
		if err := sc(&sid, &n, &ms); err != nil {
			return err
		}
		row := byID[owner[sid]]
		if owner[sid] == sid {
			row.Turns += n
		}
		row.ActiveMS += ms
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = s.each(ctx, `SELECT session_id, COUNT(DISTINCT turn_id) FROM requests
		WHERE session_id IN (`+in+`) AND error_type IS NOT NULL AND turn_id IS NOT NULL GROUP BY 1`, anys(ids),
		func(sc func(...any) error) error {
			var sid string
			var n int64
			if err := sc(&sid, &n); err != nil {
				return err
			}
			byID[sid].ErrorTurns = n
			return nil
		})
	if err != nil {
		return nil, err
	}
	err = s.each(ctx, `SELECT session_id, COUNT(*) FROM tool_calls WHERE ok = 0 AND session_id IN (`+inM+`)
		GROUP BY 1`, margs, func(sc func(...any) error) error {
		var sid string
		var n int64
		if err := sc(&sid, &n); err != nil {
			return err
		}
		byID[owner[sid]].Errors += n
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = s.each(ctx, `SELECT session_id, kind, COUNT(*) FROM session_events
		WHERE kind IN ('interrupt', 'compaction') AND session_id IN (`+inM+`) GROUP BY 1, 2`, margs,
		func(sc func(...any) error) error {
			var sid, kind string
			var n int64
			if err := sc(&sid, &kind, &n); err != nil {
				return err
			}
			row := byID[owner[sid]]
			if kind == model.EventInterrupt {
				row.Interrupts += n
			} else {
				row.Compacts += n
			}
			return nil
		})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// each runs a query on the reader pool and calls fn once per row with the
// row's Scan.
func (s *Store) each(ctx context.Context, q string, args []any, fn func(scan func(...any) error) error) error {
	rows, err := s.r.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Session returns everything shown when one session is opened.
func (s *Store) Session(ctx context.Context, id string) (SessionDetail, error) {
	var d SessionDetail
	var missing sql.NullInt64
	err := s.r.QueryRowContext(ctx, `SELECT COALESCE(s.cwd, ''), COALESCE(s.client, ''), COALESCE(s.cli_version, ''),
		s.file_path, f.missing_since FROM sessions s LEFT JOIN source_files f ON f.path = s.file_path
		WHERE s.id = ?`, id).Scan(&d.Cwd, &d.Client, &d.CLIVersion, &d.FilePath, &missing)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionDetail{}, fmt.Errorf("%w: session %s", ErrNotFound, id)
	}
	if err != nil {
		return SessionDetail{}, err
	}
	// Usage recorded without a session file (RecordRequests) has no raw data.
	d.RawAvailable = d.FilePath != "" && !missing.Valid
	rows, err := s.sessionRows(ctx, []string{id})
	if err != nil {
		return SessionDetail{}, err
	}
	d.SessionRow = rows[0]

	members := []string{id}
	err = s.each(ctx, "SELECT id FROM sessions WHERE parent_id = ? ORDER BY id", []any{id}, func(sc func(...any) error) error {
		var c string
		if err := sc(&c); err != nil {
			return err
		}
		members = append(members, c)
		return nil
	})
	if err != nil {
		return SessionDetail{}, err
	}
	in := placeholders(len(members))
	margs := anys(members)

	// Scoped to the session's agent so a Codex session reports no API errors.
	sc := scope{Filter: Filter{Agent: d.Agent}, sessions: members}
	if d.Models, err = s.table(ctx, sc, GroupModel, false); err != nil {
		return SessionDetail{}, err
	}
	if d.Turns, err = s.turnRows(ctx, in, margs); err != nil {
		return SessionDetail{}, err
	}

	d.Tools = []ToolSummary{}
	err = s.each(ctx, `SELECT name, kind, COUNT(*), SUM(ok IS 0), SUM(ok IS NULL) FROM tool_calls
		WHERE session_id IN (`+in+`) GROUP BY name, kind ORDER BY 3 DESC, name, kind`, margs,
		func(sc func(...any) error) error {
			var t ToolSummary
			if err := sc(&t.Name, &t.Kind, &t.Calls, &t.Failures, &t.Unknown); err != nil {
				return err
			}
			d.Tools = append(d.Tools, t)
			return nil
		})
	if err != nil {
		return SessionDetail{}, err
	}

	d.Events = []EventRow{}
	err = s.each(ctx, `SELECT ts, kind, COALESCE(data, '') FROM session_events WHERE session_id IN (`+in+`)
		ORDER BY ts, id`, margs, func(sc func(...any) error) error {
		var e EventRow
		if err := sc(&e.TS, &e.Kind, &e.Data); err != nil {
			return err
		}
		d.Events = append(d.Events, e)
		return nil
	})
	if err != nil {
		return SessionDetail{}, err
	}

	d.Reported = []ReportedRow{}
	err = s.each(ctx, `SELECT model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
			COALESCE(cost_usd, 0)
		FROM reported_costs WHERE session_id = ?1
			AND seq = (SELECT MAX(seq) FROM reported_costs WHERE session_id = ?1)
		ORDER BY 6 DESC, model`, []any{id}, func(sc func(...any) error) error {
		var r ReportedRow
		if err := sc(&r.Model, &r.Tokens.Input, &r.Tokens.Output, &r.Tokens.CacheRead, &r.Tokens.CacheWrite, &r.CostUSD); err != nil {
			return err
		}
		d.Reported = append(d.Reported, r)
		return nil
	})
	if err != nil {
		return SessionDetail{}, err
	}
	return d, nil
}

// turnRows lists the turns of the member sessions with their requests and
// tool calls.
func (s *Store) turnRows(ctx context.Context, in string, margs []any) ([]TurnRow, error) {
	out := []TurnRow{}
	idx := map[string]int{}
	err := s.each(ctx, `SELECT id, session_id, started_at, duration_ms, ttft_ms, COALESCE(model, ''), origin, ended
		FROM turns WHERE session_id IN (`+in+`) ORDER BY started_at, id`, margs, func(sc func(...any) error) error {
		var t TurnRow
		var dur, ttft sql.NullInt64
		if err := sc(&t.ID, &t.SessionID, &t.StartedAt, &dur, &ttft, &t.Model, &t.Origin, &t.Ended); err != nil {
			return err
		}
		if dur.Valid {
			t.DurationMS = &dur.Int64
		}
		if ttft.Valid {
			t.TTFTMS = &ttft.Int64
		}
		idx[t.ID] = len(out)
		out = append(out, t)
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Context size is taken from main-conversation requests only: an advisor
	// call sends its own prompt to another model.
	err = s.each(ctx, `SELECT turn_id, SUM(kind IN ('message', 'advisor') AND error_type IS NULL),
			SUM(input_tokens), SUM(output_tokens), SUM(cache_read_tokens), SUM(cache_write_tokens),
			SUM(COALESCE(cost_usd, 0)),
			MAX(CASE WHEN kind = 'message' THEN input_tokens + cache_read_tokens + cache_write_tokens ELSE 0 END),
			SUM(error_type IS NOT NULL)
		FROM requests WHERE session_id IN (`+in+`) AND turn_id IS NOT NULL GROUP BY turn_id`, margs,
		func(sc func(...any) error) error {
			var id string
			var t TurnRow
			if err := sc(&id, &t.Requests, &t.Tokens.Input, &t.Tokens.Output, &t.Tokens.CacheRead,
				&t.Tokens.CacheWrite, &t.CostUSD, &t.ContextTokens, &t.APIErrors); err != nil {
				return err
			}
			if i, ok := idx[id]; ok {
				row := &out[i]
				row.Requests, row.Tokens, row.CostUSD, row.ContextTokens = t.Requests, t.Tokens, t.CostUSD, t.ContextTokens
				row.APIErrors = t.APIErrors
			}
			return nil
		})
	if err != nil {
		return nil, err
	}
	err = s.each(ctx, `SELECT turn_id, COUNT(*), SUM(ok IS 0) FROM tool_calls
		WHERE session_id IN (`+in+`) AND turn_id IS NOT NULL GROUP BY turn_id`, margs,
		func(sc func(...any) error) error {
			var id string
			var n, fails int64
			if err := sc(&id, &n, &fails); err != nil {
				return err
			}
			if i, ok := idx[id]; ok {
				out[i].ToolCalls, out[i].ToolFailures = n, fails
			}
			return nil
		})
	return out, err
}

// ---------------------------------------------------------------- Reconcile

// Reconcile compares, per model, parsed and derived usage with what Claude
// Code reported, over top-level sessions whose newest report falls in the
// range. The origin filter does not apply: reported totals have no origin.
func (s *Store) Reconcile(ctx context.Context, f Filter) ([]ReconcileRow, error) {
	if err := validRange(f); err != nil {
		return nil, err
	}
	out := []ReconcileRow{}
	if f.Agent != "" && f.Agent != model.AgentClaudeCode {
		return out, nil
	}
	conds := []string{"s.parent_id IS NULL", "s.agent = 'claude-code'",
		"rc.seq = (SELECT MAX(seq) FROM reported_costs x WHERE x.session_id = rc.session_id)"}
	var args []any
	if f.From != 0 {
		conds = append(conds, "rc.ts >= ?")
		args = append(args, f.From)
	}
	if f.To != 0 {
		conds = append(conds, "rc.ts < ?")
		args = append(args, f.To)
	}
	if f.ProjectID != 0 {
		conds = append(conds, "s.project_id = ?")
		args = append(args, f.ProjectID)
	}
	type rep struct {
		model string
		ts    int64
		tok   Tokens
	}
	var order []string
	reps := map[string][]rep{}
	err := s.each(ctx, `SELECT rc.session_id, rc.model, rc.ts, rc.input_tokens, rc.output_tokens,
			rc.cache_read_tokens, rc.cache_write_tokens
		FROM reported_costs rc JOIN sessions s ON s.id = rc.session_id
		WHERE `+strings.Join(conds, " AND ")+` ORDER BY rc.session_id, rc.model`, args,
		func(sc func(...any) error) error {
			var sid string
			var r rep
			if err := sc(&sid, &r.model, &r.ts, &r.tok.Input, &r.tok.Output, &r.tok.CacheRead, &r.tok.CacheWrite); err != nil {
				return err
			}
			if _, ok := reps[sid]; !ok {
				order = append(order, sid)
			}
			reps[sid] = append(reps[sid], r)
			return nil
		})
	if err != nil {
		return nil, err
	}

	byModel := map[string]*ReconcileRow{}
	get := func(m string) *ReconcileRow {
		r := byModel[m]
		if r == nil {
			r = &ReconcileRow{Model: m}
			byModel[m] = r
		}
		return r
	}
	addTok := func(a *Tokens, b Tokens) {
		a.Input += b.Input
		a.Output += b.Output
		a.CacheRead += b.CacheRead
		a.CacheWrite += b.CacheWrite
	}
	const members = `session_id IN (SELECT ?1 UNION ALL SELECT id FROM sessions WHERE parent_id = ?1)`
	for _, sid := range order {
		seen := map[string]bool{}
		var maxTS int64
		var reported []any
		for _, r := range reps[sid] {
			if f.Model != "" && r.model != f.Model {
				continue
			}
			row := get(r.model)
			addTok(&row.Reported, r.tok)
			seen[r.model] = true
			maxTS = max(maxTS, r.ts)
			reported = append(reported, r.model)
			var p Tokens
			err := s.r.QueryRowContext(ctx, `SELECT COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
				COALESCE(SUM(cache_read_tokens),0), COALESCE(SUM(cache_write_tokens),0)
				FROM requests WHERE `+members+` AND kind IN ('message', 'advisor') AND model = ?2 AND ts <= ?3`,
				sid, r.model, r.ts).Scan(&p.Input, &p.Output, &p.CacheRead, &p.CacheWrite)
			if err != nil {
				return nil, err
			}
			addTok(&row.Parsed, p)
		}
		if maxTS == 0 {
			for _, r := range reps[sid] {
				maxTS = max(maxTS, r.ts)
			}
		}
		// Models the session used but did not report.
		q := `SELECT model, SUM(input_tokens), SUM(output_tokens), SUM(cache_read_tokens), SUM(cache_write_tokens)
			FROM requests WHERE ` + members + ` AND kind IN ('message', 'advisor') AND ts <= ?2`
		qargs := []any{sid, maxTS}
		if len(reported) > 0 {
			q += " AND model NOT IN (" + placeholders(len(reported)) + ")"
			qargs = append(qargs, reported...)
		}
		if f.Model != "" {
			q += " AND model = ?"
			qargs = append(qargs, f.Model)
		}
		err := s.each(ctx, q+" GROUP BY model", qargs, func(sc func(...any) error) error {
			var m string
			var p Tokens
			if err := sc(&m, &p.Input, &p.Output, &p.CacheRead, &p.CacheWrite); err != nil {
				return err
			}
			addTok(&get(m).Parsed, p)
			seen[m] = true
			return nil
		})
		if err != nil {
			return nil, err
		}
		err = s.each(ctx, `SELECT model, SUM(input_tokens), SUM(output_tokens), SUM(cache_read_tokens),
			SUM(cache_write_tokens) FROM requests WHERE session_id = ? AND kind = 'unrecorded' GROUP BY model`,
			[]any{sid}, func(sc func(...any) error) error {
				var m string
				var p Tokens
				if err := sc(&m, &p.Input, &p.Output, &p.CacheRead, &p.CacheWrite); err != nil {
					return err
				}
				if f.Model != "" && m != f.Model {
					return nil
				}
				addTok(&get(m).Unrecorded, p)
				seen[m] = true
				return nil
			})
		if err != nil {
			return nil, err
		}
		for m := range seen {
			byModel[m].Sessions++
		}
	}
	for _, r := range byModel {
		out = append(out, *r)
	}
	slices.SortFunc(out, func(a, b ReconcileRow) int { return cmp.Compare(a.Model, b.Model) })
	return out, nil
}
