package insight

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/710leo/tokendot/internal/detect"
	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/pricing"
)

// testNow is noon UTC on a Friday; with tz UTC the current window is
// 2026-11-14 to 2026-11-21 and the previous one 2026-11-07 to 2026-11-14.
var testNow = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

func ms(t time.Time) int64 { return t.UnixMilli() }

// day returns a moment on day d of November 2026, UTC.
func day(d, hour, minute int) int64 {
	return ms(time.Date(2026, 11, d, hour, minute, 0, 0, time.UTC))
}

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "test.db"))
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
	return db
}

// ---- fake store

type recorded struct {
	session  model.Session
	requests []model.Request
}

type fakeStore struct {
	db *sql.DB

	mu       sync.Mutex
	settings map[string]string
	reviews  map[string]ReviewRow
	reports  map[string]ReportRow
	recorded []recorded
	saves    int // SaveReview calls
}

func newFakeStore(t *testing.T) *fakeStore {
	return &fakeStore{db: openDB(t), settings: map[string]string{settingEnabled: "true"},
		reviews: map[string]ReviewRow{}, reports: map[string]ReportRow{}}
}

func (s *fakeStore) Setting(_ context.Context, key string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.settings[key]
	return v, ok, nil
}

func (s *fakeStore) set(key, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings[key] = value
}

func (s *fakeStore) SetSetting(_ context.Context, key, value string) error {
	s.set(key, value)
	return nil
}

func (s *fakeStore) InsightCounts(context.Context) (int, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.reviews), len(s.reports), nil
}

func (s *fakeStore) DeleteInsightData(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.reviews)
	clear(s.reports)
	return nil
}

func (s *fakeStore) Reader() *sql.DB { return s.db }

func (s *fakeStore) Review(_ context.Context, id string) (ReviewRow, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.reviews[id]
	return r, ok, nil
}

func (s *fakeStore) SaveReview(_ context.Context, r ReviewRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reviews[r.SessionID] = r
	s.saves++
	return nil
}

func (s *fakeStore) Reports(context.Context) ([]ReportMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []ReportMeta{}
	for _, r := range s.reports {
		out = append(out, r.ReportMeta)
	}
	slices.SortFunc(out, func(a, b ReportMeta) int {
		if c := cmp.Compare(b.CreatedAt, a.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})
	return out, nil
}

func (s *fakeStore) Report(_ context.Context, id string) (ReportRow, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.reports[id]
	return r, ok, nil
}

func (s *fakeStore) SaveReport(_ context.Context, r ReportRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reports[r.ID] = r
	return nil
}

func (s *fakeStore) RecordRequests(_ context.Context, sess model.Session, reqs []model.Request) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recorded = append(s.recorded, recorded{session: sess, requests: slices.Clone(reqs)})
	return nil
}

func (s *fakeStore) recordedCopy() []recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.recorded)
}

// ---- fake findings

type fakeFindings struct {
	mu  sync.Mutex
	res detect.Result
}

func (f *fakeFindings) Findings(context.Context, detect.Query) (detect.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.res, nil
}

// ---- fake runner

type fakeCall struct {
	agent, model, effort, prompt string
	schema                       []byte
}

func (c fakeCall) isReview() bool { return bytes.Equal(c.schema, reviewSchema) }

type fakeRunner struct {
	mu      sync.Mutex
	found   map[string]bool
	calls   []fakeCall
	respond func(ctx context.Context, c fakeCall) (json.RawMessage, CallUsage, error)
}

func newFakeRunner() *fakeRunner {
	return &fakeRunner{found: map[string]bool{model.AgentClaudeCode: true, model.AgentCodex: true}}
}

func (r *fakeRunner) Available(_ context.Context, agent string) AgentCLI {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.found[agent] {
		return AgentCLI{Agent: agent, Found: true, Path: "/fake/" + commandName(agent), Version: "1.0"}
	}
	return AgentCLI{Agent: agent}
}

func (r *fakeRunner) Run(ctx context.Context, agent string, opts CallOpts, prompt string, schema []byte, timeout time.Duration) (json.RawMessage, CallUsage, error) {
	c := fakeCall{agent: agent, model: opts.Model, effort: opts.Effort, prompt: prompt, schema: schema}
	r.mu.Lock()
	r.calls = append(r.calls, c)
	respond := r.respond
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if respond != nil {
		return respond(ctx, c)
	}
	return defaultResponse(c)
}

func (r *fakeRunner) callsCopy() []fakeCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

func (r *fakeRunner) reviewCalls() []fakeCall {
	var out []fakeCall
	for _, c := range r.callsCopy() {
		if c.isReview() {
			out = append(out, c)
		}
	}
	return out
}

func usageOf(cost float64) CallUsage {
	return CallUsage{Model: "fake-model", InputTokens: 100, OutputTokens: 20, CacheReadTokens: 5, CacheWriteTokens: 1, CostUSD: &cost}
}

// defaultResponse answers a review with every behavior "na" and a report
// with valid text.
func defaultResponse(c fakeCall) (json.RawMessage, CallUsage, error) {
	if c.isReview() {
		return reviewJSON("first_try", nil), usageOf(0.01), nil
	}
	return synthJSON(), usageOf(0.05), nil
}

func reviewJSON(outcome string, behaviors map[string]BehaviorMark) json.RawMessage {
	b := map[string]BehaviorMark{}
	for _, id := range behaviorIDs {
		b[id] = BehaviorMark{Mark: MarkNA}
	}
	for k, v := range behaviors {
		b[k] = v
	}
	out, _ := json.Marshal(map[string]any{"task": "do the thing", "outcome": outcome, "rework_cause": "none",
		"verification": "agent_ran", "behaviors": b})
	return out
}

func synthJSON() json.RawMessage {
	var dims []map[string]string
	for _, id := range dimensionIDs {
		dims = append(dims, map[string]string{"id": id, "verdict": VerdictOK, "reason": "fine " + id})
	}
	out, _ := json.Marshal(map[string]any{
		"highlights":     []string{"one", "two", "three"},
		"autonomy_level": 3,
		"dimensions":     dims,
		"suggestions": []Suggestion{
			{Text: "anchor openers", Dimension: DimPrompting, Metric: detect.OpenerWithoutAnchor},
			{Text: "verify more", Dimension: DimQuality, Metric: BehaviorVerifiesClaims},
			{Text: "split sessions", Dimension: DimContext, Metric: detect.ContextPressure},
		},
	})
	return out
}

// ---- data fixture

type fixture struct {
	t     *testing.T
	db    *sql.DB
	dir   string
	store *fakeStore
}

func newFixture(t *testing.T) *fixture {
	s := newFakeStore(t)
	return &fixture{t: t, db: s.db, dir: t.TempDir(), store: s}
}

func (f *fixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(q, args...); err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
}

func (f *fixture) project(id int64, name string) {
	f.exec(`INSERT OR IGNORE INTO projects(id, root, name, kind) VALUES(?, ?, ?, 'repo')`, id, "/src/"+name, name)
}

func (f *fixture) session(id, agent, parent string, project int64, started, lastAt int64, file string) {
	var p, pid any
	if parent != "" {
		p = parent
	}
	if project != 0 {
		pid = project
	}
	f.exec(`INSERT INTO sessions(id, agent, parent_id, project_id, title, started_at, last_at, file_path) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		id, agent, p, pid, "title of "+id, started, lastAt, file)
}

func (f *fixture) request(id, session string, ts int64, origin, kind string, cost float64, errType string) {
	var e any
	if errType != "" {
		e = errType
	}
	f.exec(`INSERT INTO requests(id, session_id, agent, ts, model, origin, kind, input_tokens, output_tokens, cache_read_tokens,
		cache_write_tokens, cost_usd, error_type, src_off) VALUES(?, ?, 'claude-code', ?, 'm1', ?, ?, 10, 5, 80, 5, ?, ?, 0)`,
		id, session, ts, origin, kind, cost, e)
}

func (f *fixture) turn(id, session string, started int64, dur int64, origin, ended string) {
	var d any
	if dur >= 0 {
		d = dur
	}
	f.exec(`INSERT INTO turns(id, session_id, agent, started_at, duration_ms, origin, ended, src_off) VALUES(?, ?, 'claude-code', ?, ?, ?, ?, 0)`,
		id, session, started, d, origin, ended)
}

func (f *fixture) tool(id, session, turn string, ts int64, kind string, ok, verify int) {
	var o any
	if ok >= 0 {
		o = ok
	}
	f.exec(`INSERT INTO tool_calls(id, session_id, turn_id, ts, name, kind, origin, ok, verify, src_off) VALUES(?, ?, ?, ?, 'T', ?, 'human', ?, ?, 0)`,
		id, session, turn, ts, kind, o, verify)
}

func (f *fixture) event(id, session string, ts int64, kind string) {
	f.exec(`INSERT INTO session_events(id, session_id, ts, kind, src_off) VALUES(?, ?, ?, ?, 0)`, id, session, ts, kind)
}

// ccTurn is one turn of a hand-written Claude Code session file.
type ccTurn struct {
	uuid, prompt, last string
	human              bool
}

// writeCC writes a small Claude Code session file: per turn a prompt
// record, an assistant record with a tool call, a tool result and a final
// text block.
func (f *fixture) writeCC(name string, turns []ccTurn) string {
	var b strings.Builder
	line := func(v any) {
		j, _ := json.Marshal(v)
		b.Write(j)
		b.WriteByte('\n')
	}
	line(map[string]any{"type": "permission-mode", "permissionMode": "default"})
	for i, t := range turns {
		line(map[string]any{"type": "user", "uuid": t.uuid, "message": map[string]any{"role": "user", "content": t.prompt}})
		line(map[string]any{"type": "assistant", "uuid": fmt.Sprintf("a%d-1", i), "message": map[string]any{
			"content": []any{map[string]any{"type": "text", "text": "looking"}, map[string]any{"type": "tool_use", "id": "tu", "name": "Read", "input": map[string]any{}}}}})
		line(map[string]any{"type": "user", "uuid": fmt.Sprintf("r%d", i), "message": map[string]any{"role": "user",
			"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "tu", "content": "file body"}}}})
		line(map[string]any{"type": "assistant", "uuid": fmt.Sprintf("s%d", i), "isSidechain": true, "message": map[string]any{
			"content": []any{map[string]any{"type": "text", "text": "sidechain text"}}}})
		if t.last != "" {
			line(map[string]any{"type": "assistant", "uuid": fmt.Sprintf("a%d-2", i), "message": map[string]any{
				"content": []any{map[string]any{"type": "text", "text": t.last}}}})
		}
	}
	path := filepath.Join(f.dir, name+".jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return path
}

// cxTurn is one turn of a hand-written Codex session file.
type cxTurn struct {
	id, prompt, last string
	aborted          bool
}

func (f *fixture) writeCodex(name string, turns []cxTurn) string {
	var b strings.Builder
	line := func(typ string, payload any) {
		j, _ := json.Marshal(map[string]any{"timestamp": "2026-11-18T10:00:00Z", "type": typ, "payload": payload})
		b.Write(j)
		b.WriteByte('\n')
	}
	userMsg := func(text string) map[string]any {
		return map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": text}}}
	}
	line("session_meta", map[string]any{"id": name, "cwd": "/src/x", "originator": "codex-tui"})
	for _, t := range turns {
		line("event_msg", map[string]any{"type": "task_started", "turn_id": t.id})
		line("response_item", userMsg("# AGENTS.md instructions"))
		line("turn_context", map[string]any{"turn_id": t.id, "model": "gpt-5"})
		line("response_item", userMsg("<environment_context>cwd</environment_context>"))
		line("response_item", userMsg(t.prompt))
		line("response_item", userMsg("a second user message"))
		line("response_item", map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "working"}}})
		if t.aborted {
			line("event_msg", map[string]any{"type": "turn_aborted", "turn_id": t.id})
		} else {
			line("event_msg", map[string]any{"type": "task_complete", "turn_id": t.id, "last_agent_message": t.last})
		}
	}
	path := filepath.Join(f.dir, name+".jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return path
}

// eligible adds a Claude Code or Codex session that qualifies for sampling:
// two human turns with text in its file, three human requests.
func (f *fixture) eligible(id, agent string, project int64, started int64) {
	f.t.Helper()
	var file string
	var t1, t2 string
	if agent == model.AgentCodex {
		t1, t2 = "cx:"+id+"-1", "cx:"+id+"-2"
		file = f.writeCodex(id, []cxTurn{{id: id + "-1", prompt: "first prompt of " + id, last: "done 1"}, {id: id + "-2", prompt: "second prompt of " + id, last: "done 2"}})
	} else {
		t1, t2 = "cc:t:"+id+"-u1", "cc:t:"+id+"-u2"
		file = f.writeCC(id, []ccTurn{{uuid: id + "-u1", prompt: "first prompt of " + id, last: "done 1"}, {uuid: id + "-u2", prompt: "second prompt of " + id, last: "done 2"}})
	}
	f.session(id, agent, "", project, started, started+3600_000, file)
	f.turn(t1, id, started, 60_000, "human", "completed")
	f.turn(t2, id, started+600_000, 30_000, "human", "completed")
	for i := range 3 {
		f.request(fmt.Sprintf("%s-r%d", id, i), id, started+int64(i)*1000, "human", "message", 0.1, "")
	}
}

func newEngine(t *testing.T, f *fixture, r *fakeRunner, ff *fakeFindings) *Engine {
	t.Helper()
	prices, err := pricing.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if ff == nil {
		ff = &fakeFindings{}
	}
	e := New(Options{Store: f.store, Findings: ff, Prices: prices, Runner: r,
		Logger: slog.New(slog.DiscardHandler), Now: func() time.Time { return testNow }})
	e.workers = 1 // deterministic call order
	return e
}

// consent confirms what the next run sends, as the settings page does.
func consent(t *testing.T, e *Engine) {
	t.Helper()
	st, err := e.Status(context.Background(), "UTC")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Confirm(context.Background(), st.Consent.Recipient, st.Consent.Scope); err != nil {
		t.Fatal(err)
	}
}

// runToEnd confirms what is sent, starts a run and waits for it.
func runToEnd(t *testing.T, e *Engine, lang string) Run {
	t.Helper()
	consent(t, e)
	if _, err := e.Start(context.Background(), "UTC", lang); err != nil {
		t.Fatal(err)
	}
	e.Wait()
	e.mu.Lock()
	defer e.mu.Unlock()
	return *e.run
}
