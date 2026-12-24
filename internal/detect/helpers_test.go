package detect

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/710leo/tokendot/internal/pricing"
)

// fixture is a database with every schema file applied, filled by hand.
type fixture struct {
	t      *testing.T
	db     *sql.DB
	prices *pricing.Table
	agents map[string]string // session id -> agent
	seq    int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	migrations, err := filepath.Glob("../store/migrate_*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range append([]string{"../store/schema.sql"}, migrations...) {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(b)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	prices, err := pricing.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	prices.SetOverrides(map[string]pricing.Price{
		"test-premium": {Input: 10, Output: 50, CacheRead: 1, CacheWrite5m: 12.5, CacheWrite1h: 20},
		"test-mid":     {Input: 3, Output: 15, CacheRead: 0.3, CacheWrite5m: 3.75, CacheWrite1h: 6},
		"test-cheap":   {Input: 1, Output: 5, CacheRead: 0.1, CacheWrite5m: 1.25, CacheWrite1h: 2},
		"test-ultra":   {Input: 20, Output: 100, CacheRead: 2, CacheWrite5m: 25, CacheWrite1h: 40},
	})
	return &fixture{t: t, db: db, prices: prices, agents: map[string]string{}}
}

func (f *fixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(q, args...); err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
}

func (f *fixture) id(prefix string) string {
	f.seq++
	return fmt.Sprintf("%s-%d", prefix, f.seq)
}

// S is a session row.
type S struct {
	ID, Agent, Parent, Title, Project string
	Started                           int64
}

func (f *fixture) session(s S) {
	f.t.Helper()
	if s.Agent == "" {
		s.Agent = "claude-code"
	}
	if s.Title == "" {
		s.Title = "title " + s.ID
	}
	var project any
	if s.Project != "" {
		f.exec(`INSERT OR IGNORE INTO projects(root, name, kind) VALUES (?, ?, 'repo')`, "/r/"+s.Project, s.Project)
		var id int64
		if err := f.db.QueryRow(`SELECT id FROM projects WHERE root = ?`, "/r/"+s.Project).Scan(&id); err != nil {
			f.t.Fatal(err)
		}
		project = id
	}
	var parent any
	if s.Parent != "" {
		parent = s.Parent
	}
	f.agents[s.ID] = s.Agent
	f.exec(`INSERT INTO sessions(id, agent, parent_id, project_id, title, started_at, last_at, file_path) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.Agent, parent, project, s.Title, s.Started, s.Started, "/f/"+s.ID)
}

// R is a request row. Zero fields take defaults: the session's agent, model
// test-premium, origin human, kind message.
type R struct {
	S, Turn, Agent, Model, Origin, Kind, Err string
	TS                                       int64
	In, Out, CR, CW, CW1h                    int
	Cost                                     *float64
}

func (f *fixture) req(r R) {
	f.t.Helper()
	if r.Agent == "" {
		r.Agent = f.agents[r.S]
	}
	if r.Model == "" {
		r.Model = "test-premium"
	}
	if r.Origin == "" {
		r.Origin = "human"
	}
	if r.Kind == "" {
		r.Kind = "message"
	}
	var turn, errType any
	if r.Turn != "" {
		turn = r.Turn
	}
	if r.Err != "" {
		errType = r.Err
	}
	f.exec(`INSERT INTO requests(id, session_id, turn_id, agent, ts, model, origin, kind, input_tokens, output_tokens,
			cache_read_tokens, cache_write_tokens, cache_write_1h_tokens, cost_usd, error_type, src_off)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
		f.id("r"), r.S, turn, r.Agent, r.TS, r.Model, r.Origin, r.Kind, r.In, r.Out, r.CR, r.CW, r.CW1h, r.Cost, errType)
}

// reqs inserts n plain message requests one second apart.
func (f *fixture) reqs(sid string, from int64, n int) {
	f.t.Helper()
	tx, err := f.db.Begin()
	if err != nil {
		f.t.Fatal(err)
	}
	for i := range n {
		_, err := tx.Exec(`INSERT INTO requests(id, session_id, agent, ts, model, origin, kind, src_off)
			VALUES (?, ?, ?, ?, 'test-premium', 'human', 'message', 0)`, f.id("r"), sid, f.agents[sid], from+int64(i)*1000)
		if err != nil {
			f.t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		f.t.Fatal(err)
	}
}

// T is a turn row.
type T struct {
	ID, S, Model, Origin string
	TS                   int64
	Chars, Flags         int
	Stopped              bool // by the user
}

func (f *fixture) turn(t T) {
	f.t.Helper()
	if t.Model == "" {
		t.Model = "test-premium"
	}
	if t.Origin == "" {
		t.Origin = "human"
	}
	f.exec(`INSERT INTO turns(id, session_id, agent, started_at, model, origin, ended, prompt_chars, prompt_flags, src_off)
		VALUES (?, ?, ?, ?, ?, ?, IIF(?, 'interrupted', 'completed'), ?, ?, 0)`, t.ID, t.S, f.agents[t.S], t.TS, t.Model, t.Origin, t.Stopped, t.Chars, t.Flags)
}

// C is a tool call row. OK defaults to success; Fail marks a failure.
type C struct {
	S, Turn, Name, Kind, Hash, Origin string
	TS                                int64
	Fail, Unknown, Verify             bool
	Chars                             int
	Lines                             any // added, when the call changed files
}

func (f *fixture) tool(c C) {
	f.t.Helper()
	if c.Kind == "" {
		c.Kind = "read"
	}
	if c.Origin == "" {
		c.Origin = "human"
	}
	if c.Name == "" {
		c.Name = map[string]string{"read": "Read", "search": "Grep", "edit": "Edit", "exec": "Bash"}[c.Kind]
		if c.Name == "" {
			c.Name = "Other"
		}
	}
	var ok any = 1
	if c.Fail {
		ok = 0
	}
	if c.Unknown {
		ok = nil
	}
	var turn, hash any
	if c.Turn != "" {
		turn = c.Turn
	}
	if c.Hash != "" {
		hash = c.Hash
	}
	verify := 0
	if c.Verify {
		verify = 1
	}
	f.exec(`INSERT INTO tool_calls(id, session_id, turn_id, ts, name, kind, origin, ok, result_chars, input_hash, verify, lines_added, src_off)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`, f.id("c"), c.S, turn, c.TS, c.Name, c.Kind, c.Origin, ok, c.Chars, hash, verify, c.Lines)
}

func (f *fixture) compaction(sid string, ts int64) {
	f.t.Helper()
	f.exec(`INSERT INTO session_events(id, session_id, ts, kind, src_off) VALUES (?, ?, ?, 'compaction', 0)`, f.id("e"), sid, ts)
}

// engine returns a fresh engine, so nothing is served from a cache.
func (f *fixture) engine(states States) *Engine {
	if states == nil {
		states = &fakeStates{}
	}
	return New(f.db, states, f.prices)
}

// windows computes the four grid windows in UTC as of now.
func (f *fixture) windows(now int64) []*windowResult {
	f.t.Helper()
	ws, err := f.engine(nil).gridResults(context.Background(), now, time.UTC)
	if err != nil {
		f.t.Fatal(err)
	}
	return ws
}

// current returns one detector's result in the current window.
func (f *fixture) current(id string) *detResult {
	f.t.Helper()
	ws := f.windows(testNow)
	return ws[len(ws)-1].det[id]
}

func (f *fixture) metrics(id string) []*float64 {
	f.t.Helper()
	var out []*float64
	for _, w := range f.windows(testNow) {
		out = append(out, w.det[id].metric)
	}
	return out
}

func (f *fixture) good(id string) (Good, bool) {
	f.t.Helper()
	ws := f.windows(testNow)
	for _, g := range ws[len(ws)-1].good {
		if g.ID == id {
			return g, true
		}
	}
	return Good{}, false
}

// fakeStates keeps decisions in memory.
type fakeStates struct {
	mu   sync.Mutex
	rows map[string]State
	sets int
}

func (s *fakeStates) List(context.Context) ([]State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []State{}
	for _, r := range s.rows {
		out = append(out, r)
	}
	return out, nil
}

func (s *fakeStates) Set(_ context.Context, st State) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sets++
	if s.rows == nil {
		s.rows = map[string]State{}
	}
	if st.State == "" {
		delete(s.rows, st.Detector)
		return nil
	}
	s.rows[st.Detector] = st
	return nil
}

// Times. The current window as of testNow is [Nov 12, Nov 19) UTC.
var testNow = at("2026-11-18 12:00")

func at(s string) int64 { return atIn(time.UTC, s) }

func atIn(loc *time.Location, s string) int64 {
	layout := "2006-01-02 15:04"
	if len(s) > len(layout) {
		layout = "2006-01-02 15:04:05.000"
	}
	t, err := time.ParseInLocation(layout, s, loc)
	if err != nil {
		panic(err)
	}
	return t.UnixMilli()
}

func usd(v float64) *float64 { return &v }

const minute = int64(60 * 1000)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func checkMetrics(t *testing.T, got []*float64, want ...any) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("metrics: got %d values, want %d", len(got), len(want))
	}
	for i, w := range want {
		switch w := w.(type) {
		case nil:
			if got[i] != nil {
				t.Errorf("metric[%d] = %v, want nil", i, *got[i])
			}
		case float64:
			if got[i] == nil || !near(*got[i], w) {
				t.Errorf("metric[%d] = %v, want %v", i, fmtPtr(got[i]), w)
			}
		case int:
			if got[i] == nil || !near(*got[i], float64(w)) {
				t.Errorf("metric[%d] = %v, want %v", i, fmtPtr(got[i]), w)
			}
		}
	}
}

func fmtPtr(p *float64) string {
	if p == nil {
		return "nil"
	}
	return fmt.Sprint(*p)
}

func checkParams(t *testing.T, got map[string]float64, want map[string]float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("params = %v, want %v", got, want)
		return
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || !near(g, v) {
			t.Errorf("params[%q] = %v, want %v (all: %v)", k, g, v, got)
		}
	}
}

// ev is the part of an Evidence item a test checks.
type ev struct {
	session string
	turn    int
	value   float64
}

func checkEvidence(t *testing.T, got []Evidence, want ...ev) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("evidence: got %d items %+v, want %d", len(got), got, len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.SessionID != w.session || g.Turn != w.turn || !near(g.Value, w.value) {
			t.Errorf("evidence[%d] = {%s turn %d value %v}, want {%s turn %d value %v}",
				i, g.SessionID, g.Turn, g.Value, w.session, w.turn, w.value)
		}
		if g.Title != "title "+g.SessionID && g.Title != "" {
			t.Errorf("evidence[%d].Title = %q, want the top-level session's title", i, g.Title)
		}
	}
}
