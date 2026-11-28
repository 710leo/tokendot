package store

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

// base is a Monday, 2026-03-02 00:00 UTC.
var base = time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC).UnixMilli()

const minute = int64(60 * 1000)

func f64(v float64) *float64 { return &v }
func i64(v int64) *int64     { return &v }
func intp(v int) *int        { return &v }
func bptr(v bool) *bool      { return &v }

// testPricer charges flat per-million rates so derived costs can be checked
// exactly. Model "unpriced" has no price.
func testPricer(r model.Request) *float64 {
	if r.Model == "unpriced" {
		return nil
	}
	c := float64(r.InputTokens)*1 + float64(r.OutputTokens)*2 + float64(r.CacheReadTokens)*0.1 +
		float64(r.CacheWriteTokens-r.CacheWrite1hTokens)*1.25 + float64(r.CacheWrite1hTokens)*2
	c /= 1e6
	return &c
}

func agentOf(sessionID string) string {
	a, _, _ := strings.Cut(sessionID, ":")
	return a
}

func sess(id, parent, cwd, file string, start, last int64) model.Session {
	return model.Session{ID: id, Agent: agentOf(id), ParentID: parent, Cwd: cwd, Title: "t " + id,
		Client: "cli", CLIVersion: "1.0", StartedAt: start, LastAt: last, FilePath: file}
}

// rq builds a priced, successful message request.
func rq(id, sid string, ts int64, m string, in, out, cr, cw int64) model.Request {
	r := model.Request{ID: id, SessionID: sid, Agent: agentOf(sid), TS: ts, Model: m,
		Origin: model.OriginHuman, Kind: model.KindMessage, InputTokens: in, OutputTokens: out,
		CacheReadTokens: cr, CacheWriteTokens: cw, SrcOff: ts % 1000}
	r.CostUSD = testPricer(r)
	return r
}

func applyOK(t *testing.T, s *Store, b Batch) {
	t.Helper()
	if err := s.Apply(context.Background(), b); err != nil {
		t.Fatal(err)
	}
}

// dump renders every table as sorted text rows, for whole-database equality.
func dump(t *testing.T, s *Store) map[string]string {
	t.Helper()
	ctx := context.Background()
	tables := []string{"source_files", "projects", "cwd_projects", "sessions", "requests", "turns",
		"tool_calls", "session_events", "reported_costs", "rate_limits", "rate_limit_samples", "rollup_hourly", "prices", "settings", "finding_states", "session_reviews", "reports"}
	out := map[string]string{}
	for _, tb := range tables {
		rows, err := s.r.QueryContext(ctx, "SELECT * FROM "+tb)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		var lines []string
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			lines = append(lines, fmt.Sprintf("%v", vals))
		}
		rows.Close()
		slices.Sort(lines)
		out[tb] = strings.Join(lines, "\n")
	}
	return out
}

func sameDump(t *testing.T, label string, a, b map[string]string) {
	t.Helper()
	for k := range a {
		if a[k] != b[k] {
			t.Errorf("%s: table %s differs:\n--- first\n%s\n--- second\n%s", label, k, a[k], b[k])
		}
	}
}

// checkRollups verifies the rollup invariant for every hour at or after the
// retention cutoff, with its own grouping query rather than the production one.
func checkRollups(t *testing.T, s *Store, step string) {
	t.Helper()
	ctx := context.Background()
	cutoff, err := retentionCutoff(ctx, s.r)
	if err != nil {
		t.Fatal(err)
	}
	type key struct {
		hour                       int64
		agent, model, origin, kind string
		project                    int64
	}
	type val struct {
		requests, errors, in, out, cr, cw, reasoning, unpriced int64
		cost                                                   float64
	}
	load := func(q string) map[key]val {
		rows, err := s.r.QueryContext(ctx, q, cutoff)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		m := map[key]val{}
		for rows.Next() {
			var k key
			var v val
			if err := rows.Scan(&k.hour, &k.agent, &k.model, &k.project, &k.origin, &k.kind, &v.requests, &v.errors,
				&v.in, &v.out, &v.cr, &v.cw, &v.reasoning, &v.cost, &v.unpriced); err != nil {
				t.Fatal(err)
			}
			m[k] = v
		}
		return m
	}
	want := load(`SELECT h, agent, model, pid, origin, kind, count(*), total(e), total(i), total(o), total(c1), total(c2),
			total(rs), total(cost), total(up)
		FROM (SELECT (r.ts / 3600000) * 3600000 AS h, s.agent AS agent, r.model AS model,
				IFNULL(s.project_id, 0) AS pid, r.origin AS origin, r.kind AS kind,
				CASE WHEN r.error_type IS NULL THEN 0 ELSE 1 END AS e,
				r.input_tokens AS i, r.output_tokens AS o, r.cache_read_tokens AS c1, r.cache_write_tokens AS c2,
				r.reasoning_tokens AS rs, IFNULL(r.cost_usd, 0) AS cost,
				CASE WHEN r.error_type IS NULL AND r.cost_usd IS NULL THEN 1 ELSE 0 END AS up
			FROM requests r, sessions s WHERE s.id = r.session_id)
		WHERE h >= ?1 GROUP BY h, agent, model, pid, origin, kind`)
	got := load(`SELECT hour, agent, model, project_id, origin, kind, requests, errors, input_tokens, output_tokens,
		cache_read_tokens, cache_write_tokens, reasoning_tokens, cost_usd, unpriced_requests
		FROM rollup_hourly WHERE hour >= ?1`)
	for k, w := range want {
		g, ok := got[k]
		if !ok {
			t.Errorf("%s: rollup row missing: %+v = %+v", step, k, w)
			continue
		}
		wc, gc := w.cost, g.cost
		w.cost, g.cost = 0, 0
		if w != g || math.Abs(wc-gc) > 1e-9 {
			t.Errorf("%s: rollup row %+v = %+v cost %v, want %+v cost %v", step, k, g, gc, w, wc)
		}
	}
	for k, g := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("%s: extra rollup row %+v = %+v", step, k, g)
		}
	}
}

// requestRow reads one request back, for assertions on derived rows.
func requestRow(t *testing.T, s *Store, id string) (model.Request, bool) {
	t.Helper()
	rs, err := loadRequests(context.Background(), s.r, "SELECT "+requestCols+" FROM requests WHERE id = ?", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) == 0 {
		return model.Request{}, false
	}
	return rs[0], true
}

func countRows(t *testing.T, s *Store, q string, args ...any) int64 {
	t.Helper()
	var n sql.NullInt64
	if err := s.r.QueryRowContext(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n.Int64
}

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-9*math.Max(1, math.Abs(b)) }
