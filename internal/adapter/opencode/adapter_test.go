package opencode

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/ingest"
	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/store"
)

// t0 is the start of the synthetic sessions, in unix ms.
const t0 int64 = 1_800_000_000_000

// The tables OpenCode 2 reads and writes, with the columns this adapter uses.
var schemaSQL = []string{
	"PRAGMA journal_mode=WAL",
	"PRAGMA wal_autocheckpoint=0",
	`CREATE TABLE session_v2 (id text PRIMARY KEY, project_id text NOT NULL, parent_id text, fork_session_id text,
		slug text NOT NULL, directory text NOT NULL, path text, title text, version text NOT NULL, metadata text,
		cost real DEFAULT 0 NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL,
		time_archived integer, time_idle integer, time_busy integer)`,
	`CREATE TABLE session_message (id text PRIMARY KEY, session_id text NOT NULL, type text NOT NULL, seq integer NOT NULL,
		time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL)`,
	"CREATE UNIQUE INDEX session_message_session_seq_idx ON session_message (session_id, seq)",
	"CREATE INDEX session_message_session_type_seq_idx ON session_message (session_id, type, seq)",
	`CREATE TABLE session_part (message_id text NOT NULL, session_id text NOT NULL, ordinal integer NOT NULL,
		type text NOT NULL, call_id text, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL,
		PRIMARY KEY (message_id, ordinal))`,
	"CREATE INDEX session_part_session_message_idx ON session_part (session_id, message_id, ordinal)",
	"CREATE TABLE kv (key text PRIMARY KEY, value text NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL)",
}

type fixture struct {
	t    *testing.T
	db   *sql.DB
	path string
}

// newFixture creates an empty OpenCode 2 database in a temporary data
// directory and points the adapter at it.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("OPENCODE_DB", "")
	dir := filepath.Join(data, "opencode")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, path: filepath.Join(dir, "opencode.db")}
	db, err := sql.Open("sqlite", f.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	f.db = db
	for _, q := range schemaSQL {
		f.exec(q)
	}
	return f
}

func (f *fixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(q, args...); err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
}

func js(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

type obj = map[string]any

func (f *fixture) session(id, parent, fork, title, version string, created, updated int64) {
	f.t.Helper()
	f.exec(`INSERT INTO session_v2 (id, project_id, parent_id, fork_session_id, slug, directory, title, version, time_created, time_updated)
		VALUES (?, 'prj', NULLIF(?, ''), NULLIF(?, ''), 'slug', '/work/sample', NULLIF(?, ''), ?, ?, ?)`,
		id, parent, fork, title, version, created, updated)
}

func (f *fixture) touch(id string, at int64) {
	f.t.Helper()
	f.exec("UPDATE session_v2 SET time_updated = MAX(time_updated, ?) WHERE id = ?", at, id)
}

// msg stores a message; its row times are its created time and updated.
func (f *fixture) msg(session, id, typ string, seq, created, updated int64, data obj) {
	f.t.Helper()
	data["id"], data["type"] = id, typ
	if _, ok := data["time"]; !ok {
		data["time"] = obj{"created": created}
	}
	f.exec(`INSERT INTO session_message (id, session_id, type, seq, time_created, time_updated, data) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data = excluded.data, time_updated = excluded.time_updated`,
		id, session, typ, seq, created, updated, js(data))
	f.touch(session, updated)
}

func (f *fixture) part(session, msgID string, ordinal int, at int64, data obj) {
	f.t.Helper()
	f.exec(`INSERT INTO session_part (message_id, session_id, ordinal, type, call_id, time_created, time_updated, data)
		VALUES (?, ?, ?, ?, NULLIF(?, ''), ?, ?, ?)`, msgID, session, ordinal, data["type"], data["id"], at, at, js(data))
}

func tokens(in, out, reasoning, read, write int64) obj {
	return obj{"input": in, "output": out, "reasoning": reasoning, "cache": obj{"read": read, "write": write}}
}

func withMeta(part, meta obj) obj {
	part["state"].(obj)["metadata"] = meta
	return part
}

func toolPart(id, name, status string, input obj, result string, created, ran, completed int64) obj {
	state := obj{"status": status, "input": input}
	switch status {
	case "completed":
		state["content"] = []obj{{"type": "text", "text": result}}
	case "error":
		state["error"] = obj{"type": "tool.execution", "message": result}
	}
	times := obj{"created": created}
	if ran > 0 {
		times["ran"] = ran
	}
	if completed > 0 {
		times["completed"] = completed
	}
	return obj{"type": "tool", "id": id, "name": name, "state": state, "time": times}
}

var sonnet = obj{"id": "claude-sonnet-4-5", "providerID": "anthropic", "variant": "high"}

// sessionA is a top-level OpenCode 2 session with three turns: one that
// completes with tools, one steered and then interrupted, and one with a
// compaction and a rate-limit error.
func (f *fixture) sessionA() {
	f.session("ses_a", "", "", "Sample task", "2.5.1", t0, t0)
	f.msg("ses_a", "msg_a01", "user", 1, t0+1000, t0+1000, obj{
		"text": "Fix internal/store/query.go, see https://example.com/issue", "files": []obj{{"mime": "image/png", "data": "AAAA"}}})
	f.msg("ses_a", "msg_a02", "assistant", 2, t0+2000, t0+9000, obj{
		"agent": "build", "model": sonnet, "content": []obj{}, "finish": "tool-calls",
		"tokens": tokens(100, 300, 50, 1000, 200),
		"time":   obj{"created": t0 + 2000, "firstToken": t0 + 2500, "streamed": t0 + 5500, "completed": t0 + 9000}})
	f.part("ses_a", "msg_a02", 0, t0+3500, obj{"type": "reasoning", "text": "thinking", "time": obj{"created": t0 + 2500, "completed": t0 + 3500}})
	f.part("ses_a", "msg_a02", 1, t0+8000, toolPart("call_1", "shell", "completed", obj{"command": "go test ./..."}, "ok", t0+4000, t0+5600, t0+8000))
	f.part("ses_a", "msg_a02", 2, t0+5700, toolPart("call_2", "edit", "completed",
		obj{"path": "a.go", "oldString": "a\nb\n", "newString": "a\nc\nd\n"}, "done", t0+4500, t0+5600, t0+5700))
	f.part("ses_a", "msg_a02", 3, t0+5650, toolPart("call_3", "read", "error", obj{"path": "missing.go"}, "file not found", t0+5000, t0+5600, t0+5650))
	f.msg("ses_a", "msg_a03", "assistant", 3, t0+9000, t0+9800, obj{
		"agent": "build", "model": sonnet, "finish": "stop", "tokens": tokens(50, 20, 0, 1300, 0),
		"content": []obj{},
		"time":    obj{"created": t0 + 9000, "firstToken": t0 + 9400, "streamed": t0 + 9800, "completed": t0 + 9800}})
	// The reasoning part ends with the response, after the text started; a
	// text part's start is only in its row.
	f.part("ses_a", "msg_a03", 0, t0+9800, obj{"type": "reasoning", "text": "hmm", "time": obj{"created": t0 + 9400, "completed": t0 + 9800}})
	f.part("ses_a", "msg_a03", 1, t0+9500, obj{"type": "text", "text": "All done."})
	f.msg("ses_a", "msg_a04", "idle", 4, t0+10000, t0+10000, obj{"outcome": "succeeded"})

	f.msg("ses_a", "msg_a05", "user", 5, t0+20000, t0+20000, obj{"text": "/review"})
	f.msg("ses_a", "msg_a06", "assistant", 6, t0+21000, t0+22000, obj{
		"agent": "build", "model": sonnet, "finish": "tool-calls", "tokens": tokens(10, 10, 0, 0, 0),
		"content": []obj{
			toolPart("call_4", "shell", "completed", obj{"command": "git commit -m wip"}, "1 file changed", t0+21500, t0+21500, t0+21900),
			withMeta(toolPart("call_4b", "shell", "completed", obj{"command": "cat missing.txt"}, "No such file", t0+21500, t0+21500, t0+21600), obj{"exit": 1}),
		},
		"time": obj{"created": t0 + 21000, "streamed": t0 + 21500, "completed": t0 + 22000}})
	f.msg("ses_a", "msg_a07", "user", 7, t0+21800, t0+21800, obj{"text": "also update the docs"})
	f.msg("ses_a", "msg_a08", "assistant", 8, t0+22000, t0+23000, obj{
		"agent": "build", "model": sonnet, "finish": "error", "tokens": tokens(5, 1, 0, 0, 0),
		"error": obj{"type": "aborted", "message": "Aborted"},
		"content": []obj{
			// Interrupted while the command ran: the shell tool fails the
			// call and marks it interrupted, other tools fail it as aborted.
			withMeta(toolPart("call_5", "shell", "error", obj{"command": "sleep 100"}, "Command interrupted", t0+22500, t0+22500, t0+23000), obj{"interrupted": true}),
			toolPart("call_5b", "webfetch", "error", obj{"url": "https://example.com"}, "", t0+22500, t0+22500, t0+23000),
		},
		"time": obj{"created": t0 + 22000, "completed": t0 + 23000}})
	f.exec(`UPDATE session_message SET data = json_set(data, '$.content[1].state.error.type', 'aborted') WHERE id = 'msg_a08'`)
	f.msg("ses_a", "msg_a09", "idle", 9, t0+23500, t0+23500, obj{"outcome": "interrupted"})

	f.msg("ses_a", "msg_a10", "user", 10, t0+30000, t0+30000, obj{"text": "continue"})
	f.msg("ses_a", "msg_a11", "compaction", 11, t0+30500, t0+33000, obj{
		"status": "completed", "reason": "auto", "summary": "the summary", "model": obj{"id": "claude-sonnet-4-5", "providerID": "anthropic"},
		"tokens": tokens(2000, 300, 0, 0, 0)})
	f.msg("ses_a", "msg_a12", "assistant", 12, t0+33500, t0+34000, obj{
		"agent": "build", "model": sonnet, "finish": "error", "content": []obj{},
		"error": obj{"type": "provider.rate-limit", "message": "Too many requests", "status": 429},
		"time":  obj{"created": t0 + 33500, "completed": t0 + 34000}})
	f.msg("ses_a", "msg_a13", "idle", 13, t0+34500, t0+34500, obj{"outcome": "failed"})
}

// sessionB is a subagent of A.
func (f *fixture) sessionB() {
	f.session("ses_b", "ses_a", "", "Explore", "2.5.1", t0+21000, t0+21000)
	f.msg("ses_b", "msg_b01", "user", 1, t0+21100, t0+21100, obj{"text": "Explore the repo"})
	f.msg("ses_b", "msg_b02", "assistant", 2, t0+21200, t0+21500, obj{
		"agent": "explore", "model": obj{"id": "gpt-5.1-codex", "providerID": "openai", "variant": "default"},
		"finish": "stop", "tokens": tokens(10, 5, 3, 0, 0), "content": []obj{},
		"time": obj{"created": t0 + 21200, "completed": t0 + 21500}})
	f.msg("ses_b", "msg_b03", "idle", 3, t0+21600, t0+21600, obj{"outcome": "succeeded"})
}

// sessionC is a fork of A: its first two messages are copies, followed by
// the notice OpenCode adds to a fork.
func (f *fixture) sessionC() {
	f.session("ses_c", "", "ses_a", "Sample task (fork #1)", "2.5.1", t0+40000, t0+40000)
	f.msg("ses_c", "msg_evtfork1_1", "user", 1, t0+1000, t0+1000, obj{"text": "copied prompt"})
	f.msg("ses_c", "msg_evtfork1_2", "assistant", 2, t0+2000, t0+9000, obj{
		"agent": "build", "model": sonnet, "finish": "stop", "tokens": tokens(100, 300, 50, 1000, 200), "content": []obj{},
		"time": obj{"created": t0 + 2000, "completed": t0 + 9000}})
	f.msg("ses_c", "msg_fork_notice_ses_c", "synthetic", 3, t0+40050, t0+40050, obj{"text": "<fork-notice>", "description": "Fork notice"})
	f.msg("ses_c", "msg_c03", "user", 4, t0+40100, t0+40100, obj{"text": "try another way"})
	f.msg("ses_c", "msg_c04", "assistant", 5, t0+40200, t0+40500, obj{
		"agent": "build", "model": sonnet, "finish": "stop", "tokens": tokens(7, 3, 0, 0, 0), "content": []obj{},
		"time": obj{"created": t0 + 40200, "completed": t0 + 40500}})
	f.msg("ses_c", "msg_c05", "idle", 6, t0+40600, t0+40600, obj{"outcome": "succeeded"})
}

// sessionD was moved from OpenCode 1.1: no idle messages, no stream times,
// tool calls inline.
func (f *fixture) sessionD() {
	base := t0 - 100_000
	f.session("ses_d", "", "", "New session - 2025-11-20T10:00:00.000Z", "1.1.6", base, base)
	f.msg("ses_d", "msg_d01", "user", 1, base+1000, base+1000, obj{"text": "run the tests"})
	f.msg("ses_d", "msg_d02", "assistant", 2, base+2000, base+9000, obj{
		"agent": "build", "model": obj{"id": "gpt-5", "providerID": "openai", "variant": "default"},
		"finish": "stop", "tokens": tokens(10, 100, 40, 0, 0),
		"content": []obj{toolPart("toolu_1", "bash", "completed", obj{"command": "npm test", "description": "Run tests"}, "passed", base+4000, 0, base+8000)},
		"time":    obj{"created": base + 2000, "completed": base + 9000}})
	f.msg("ses_d", "msg_d03", "user", 3, base+10000, base+10000, obj{"text": "and with gemini"})
	// Its end is when OpenCode 1.2 moved the session from JSON files to
	// SQLite, days later.
	moved := t0 + 10*86_400_000
	f.msg("ses_d", "msg_d04", "assistant", 4, base+11000, moved, obj{
		"agent": "build", "model": obj{"id": "gemini-2.5-pro", "providerID": "google"},
		"finish": "stop", "tokens": tokens(10, 10, 40, 0, 0), "content": []obj{},
		"time": obj{"created": base + 11000, "completed": moved}})
	f.msg("ses_d", "msg_d05", "user", 5, base+13000, base+13000, obj{"text": "stop"})
	f.msg("ses_d", "msg_d06", "assistant", 6, base+14000, base+15000, obj{
		"agent": "build", "model": obj{"id": "gpt-5", "providerID": "openai"}, "content": []obj{},
		"error": obj{"type": "aborted", "message": "aborted"},
		"time":  obj{"created": base + 14000, "completed": base + 15000}})
	f.msg("ses_d", "msg_d07", "future-kind", 7, base+16000, base+16000, obj{})
	// The 1.x session row kept its own time.
	f.exec("UPDATE session_v2 SET time_updated = ? WHERE id = 'ses_d'", base+16000)
}

type records struct {
	sessions map[string]model.Session
	turns    map[string]model.Turn
	reqs     map[string]model.Request
	tools    map[string]model.ToolCall
	events   map[string]model.SessionEvent
	order    []string
}

func collect() (*records, func(model.Record)) {
	r := &records{
		sessions: map[string]model.Session{}, turns: map[string]model.Turn{}, reqs: map[string]model.Request{},
		tools: map[string]model.ToolCall{}, events: map[string]model.SessionEvent{},
	}
	return r, func(rec model.Record) {
		switch v := rec.(type) {
		case model.Session:
			r.sessions[v.ID] = v
			r.order = append(r.order, v.ID)
		case model.Turn:
			r.turns[v.ID] = v
			r.order = append(r.order, v.ID)
		case model.Request:
			r.reqs[v.ID] = v
			r.order = append(r.order, v.ID)
		case model.ToolCall:
			r.tools[v.ID] = v
			r.order = append(r.order, v.ID)
		case model.SessionEvent:
			r.events[v.ID] = v
			r.order = append(r.order, v.ID)
		}
	}
}

func (f *fixture) read(cursor int64) (*records, model.ParseResult) {
	f.t.Helper()
	r, emit := collect()
	res, err := New().ParseSnapshotSince(context.Background(), model.SourceFile{Path: f.path, Agent: model.AgentOpenCode}, cursor, emit)
	if err != nil {
		f.t.Fatalf("parse: %v", err)
	}
	return r, res
}

func ptr[T any](v T) *T { return &v }

func eqPtr[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func TestRootsAndMatch(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("OPENCODE_DB", "")
	a := New()
	root := filepath.Join(data, "opencode")
	if got := a.Roots(); !slices.Equal(got, []string{root}) {
		t.Fatalf("roots = %v", got)
	}
	for path, want := range map[string]bool{
		filepath.Join(root, "opencode.db"):                       true,
		filepath.Join(root, "opencode-local.db"):                 true,
		filepath.Join(root, "opencode.db-wal"):                   false,
		filepath.Join(root, "other.db"):                          false,
		filepath.Join(root, "storage", "session", "x.json"):      false,
		filepath.Join(data, "elsewhere", "opencode.db"):          false,
		filepath.Join(root, "snapshot", "opencode.db"):           false,
		filepath.Join(root, "storage", "message", "opencode.db"): false,
	} {
		if a.Match(path) != want {
			t.Errorf("Match(%s) = %t", path, !want)
		}
	}
	if a.SkipDir(root) || !a.SkipDir(filepath.Join(root, "storage")) || !a.SkipDir(filepath.Join(root, "snapshot")) {
		t.Errorf("SkipDir must keep the root and skip everything below it")
	}

	custom := filepath.Join(t.TempDir(), "custom.db")
	t.Setenv("OPENCODE_DB", custom)
	if got := a.Roots(); !slices.Equal(got, []string{root, filepath.Dir(custom)}) {
		t.Fatalf("roots with OPENCODE_DB = %v", got)
	}
	if !a.Match(custom) || a.Match(filepath.Join(filepath.Dir(custom), "other.db")) || a.SkipDir(filepath.Dir(custom)) {
		t.Errorf("OPENCODE_DB not matched alone")
	}
	t.Setenv("OPENCODE_DB", "named.db")
	if !a.Match(filepath.Join(root, "named.db")) || len(a.Roots()) != 1 {
		t.Errorf("relative OPENCODE_DB resolves against the data directory")
	}

	t.Setenv("XDG_DATA_HOME", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OPENCODE_DB", "")
	if got := a.Roots(); !slices.Equal(got, []string{filepath.Join(home, ".local", "share", "opencode")}) {
		t.Errorf("default roots = %v", got)
	}
}

func TestParse(t *testing.T) {
	f := newFixture(t)
	f.sessionA()
	f.sessionB()
	f.sessionC()
	f.sessionD()
	r, res := f.read(0)

	if res.NextOffset != t0+40600 {
		t.Errorf("cursor = %d, want the latest activity %d", res.NextOffset, t0+40600)
	}
	if want := map[string]int{"future-kind": 1}; !mapsEqual(res.UnknownTypes, want) {
		t.Errorf("unknown types = %v", res.UnknownTypes)
	}

	// Sessions.
	a := r.sessions["opencode:ses_a"]
	if a.Agent != model.AgentOpenCode || a.Title != "Sample task" || a.Cwd != filepath.FromSlash("/work/sample") || a.CLIVersion != "2.5.1" ||
		a.StartedAt != t0 || a.LastAt != t0+34500 || a.FilePath != f.path || a.ParentID != "" {
		t.Errorf("session A = %+v", a)
	}
	if b := r.sessions["opencode:ses_b"]; b.ParentID != "opencode:ses_a" {
		t.Errorf("subagent parent = %q", b.ParentID)
	}
	if c := r.sessions["opencode:ses_c"]; c.ParentID != "" || c.LastAt != t0+40600 {
		t.Errorf("a fork is its own session: %+v", c)
	}
	if d := r.sessions["opencode:ses_d"]; d.Title != "" {
		t.Errorf("placeholder title kept: %q", d.Title)
	}

	// Turn 1: prompt flags, duration to the idle message, model.
	t1 := r.turns["oc:t:msg_a01"]
	wantFlags := model.PromptHasPath | model.PromptHasURL | model.PromptHasImage
	if t1.Ended != model.TurnCompleted || !eqPtr(t1.DurationMS, ptr[int64](9000)) || t1.Model != "claude-sonnet-4-5" ||
		t1.Origin != model.OriginHuman || t1.PromptFlags != wantFlags || t1.PromptChars != 58 || t1.StartedAt != t0+1000 {
		t.Errorf("turn 1 = %+v", t1)
	}
	r1 := r.reqs["oc:r:msg_a02"]
	if r1.TurnID != "oc:t:msg_a01" || r1.Model != "claude-sonnet-4-5" || r1.Effort != "high" || r1.Origin != model.OriginHuman ||
		r1.InputTokens != 100 || r1.OutputTokens != 350 || r1.ReasoningTokens != 50 || r1.CacheReadTokens != 1000 || r1.CacheWriteTokens != 200 ||
		r1.StartedAt != t0+2000 || r1.TS != t0+5500 || !eqPtr(r1.DurationMS, ptr[int64](3500)) ||
		!eqPtr(r1.TTFTMS, ptr[int64](500)) || !eqPtr(r1.GenTokens, ptr[int64](349)) || !eqPtr(r1.GenMS, ptr[int64](3000)) ||
		!eqPtr(r1.ThinkingMS, ptr[int64](1000)) || r1.ErrorType != "" || r1.CostUSD != nil {
		t.Errorf("request 1 = %+v", r1)
	}
	if r2 := r.reqs["oc:r:msg_a03"]; r2.GenTokens != nil || !eqPtr(r2.TTFTMS, ptr[int64](400)) || r2.OutputTokens != 20 {
		t.Errorf("a short reply has no generation speed: %+v", r2)
	} else if !eqPtr(r2.ThinkingMS, ptr[int64](100)) {
		t.Errorf("thinking = %+v; it stops where the text starts", r2)
	}
	shell := r.tools["oc:tool:msg_a02/call_1"]
	if shell.Kind != model.ToolExec || !shell.Verify || shell.TS != t0+5600 || !eqPtr(shell.DurationMS, ptr[int64](2400)) ||
		!eqPtr(shell.OK, ptr(true)) || shell.ResultChars != 2 || shell.InputHash == "" || shell.TurnID != "oc:t:msg_a01" || shell.Model != "claude-sonnet-4-5" {
		t.Errorf("shell call = %+v", shell)
	}
	edit := r.tools["oc:tool:msg_a02/call_2"]
	if edit.Kind != model.ToolEdit || !eqPtr(edit.LinesAdded, ptr(2)) || !eqPtr(edit.LinesRemoved, ptr(1)) {
		t.Errorf("edit call = %+v", edit)
	}
	read := r.tools["oc:tool:msg_a02/call_3"]
	if read.Kind != model.ToolRead || !eqPtr(read.OK, ptr(false)) || read.ResultChars != len("file not found") || read.LinesAdded != nil {
		t.Errorf("failed read = %+v", read)
	}

	// Turn 2: a prompt sent while tools ran joins the turn; the abort ends it.
	if _, ok := r.turns["oc:t:msg_a07"]; ok {
		t.Errorf("a steered prompt started a turn")
	}
	t2 := r.turns["oc:t:msg_a05"]
	if t2.Ended != model.TurnInterrupted || !eqPtr(t2.DurationMS, ptr[int64](3500)) || t2.PromptFlags != model.PromptIsCommand {
		t.Errorf("turn 2 = %+v", t2)
	}
	if aborted := r.reqs["oc:r:msg_a08"]; aborted.ErrorType != "" || aborted.TurnID != "oc:t:msg_a05" || aborted.OutputTokens != 1 {
		t.Errorf("an aborted step keeps its usage and is no API error: %+v", aborted)
	}
	if c := r.tools["oc:tool:msg_a06/call_4"]; !c.GitCommit || c.Verify || !eqPtr(c.OK, ptr(true)) {
		t.Errorf("commit call = %+v", c)
	}
	if c := r.tools["oc:tool:msg_a06/call_4b"]; !eqPtr(c.OK, ptr(false)) {
		t.Errorf("a command that exits non-zero failed: %+v", c)
	}
	for _, id := range []string{"oc:tool:msg_a08/call_5", "oc:tool:msg_a08/call_5b"} {
		if c, ok := r.tools[id]; !ok || c.OK != nil {
			t.Errorf("an interrupted call has no outcome: %+v", c)
		}
	}
	if ev, ok := r.events["oc:ev:msg_a08:int"]; !ok || ev.Kind != model.EventInterrupt || ev.Data != `{"during_tool":true}` || ev.TS != t0+23000 {
		t.Errorf("interrupt event = %+v", ev)
	}
	if _, ok := r.events["oc:ev:msg_a09"]; ok {
		t.Errorf("the idle message repeated the interrupt")
	}

	// Turn 3: a compaction request and a rate-limit error.
	comp := r.reqs["oc:r:msg_a11"]
	if comp.TurnID != "oc:t:msg_a10" || comp.OutputTokens != 300 || comp.InputTokens != 2000 || comp.TS != t0+33000 || !eqPtr(comp.DurationMS, ptr[int64](2500)) {
		t.Errorf("compaction request = %+v", comp)
	}
	if ev := r.events["oc:ev:msg_a11"]; ev.Kind != model.EventCompaction || ev.Data != `{"pre_tokens":2000,"trigger":"auto"}` {
		t.Errorf("compaction event = %+v", ev)
	}
	rl := r.reqs["oc:r:msg_a12"]
	if rl.ErrorType != model.ErrRateLimit || rl.ErrorStatus != 429 || rl.OutputTokens != 0 || !eqPtr(rl.DurationMS, ptr[int64](500)) {
		t.Errorf("rate-limit error = %+v", rl)
	}
	if t3 := r.turns["oc:t:msg_a10"]; t3.Ended != model.TurnCompleted {
		t.Errorf("turn 3 = %+v", t3)
	}

	// Subagent: origin, default variant.
	b := r.reqs["oc:r:msg_b02"]
	if b.Origin != model.OriginSubagent || b.Effort != "" || b.Model != "gpt-5.1-codex" || b.OutputTokens != 8 {
		t.Errorf("subagent request = %+v", b)
	}
	if bt := r.turns["oc:t:msg_b01"]; bt.Origin != model.OriginSubagent {
		t.Errorf("subagent turn = %+v", bt)
	}

	// Fork: the copied history is the parent's.
	var forked []string
	for id, req := range r.reqs {
		if req.SessionID == "opencode:ses_c" {
			forked = append(forked, id)
		}
	}
	if !slices.Equal(forked, []string{"oc:r:msg_c04"}) || len(r.turnsOf("opencode:ses_c")) != 1 {
		t.Errorf("fork requests = %v, turns %v", forked, r.turnsOf("opencode:ses_c"))
	}
	if c := r.turns["oc:t:msg_c03"]; c.Origin != model.OriginHuman || c.PromptChars != len("try another way") || c.Ended != model.TurnCompleted {
		t.Errorf("the prompt after a fork's notice started turn %+v", c)
	}

	// Moved from 1.1: output counts that already hold reasoning, inline
	// tools, turns ended by the next prompt.
	if d := r.reqs["oc:r:msg_d02"]; d.OutputTokens != 100 || d.ReasoningTokens != 40 || d.TS != t0-100_000+4000 || d.TTFTMS != nil {
		t.Errorf("1.x OpenAI request = %+v", d)
	}
	if d := r.reqs["oc:r:msg_d04"]; d.OutputTokens != 50 || d.TS != t0-100_000+13000 || !eqPtr(d.DurationMS, ptr[int64](2000)) {
		t.Errorf("1.x Google request = %+v", d)
	}
	if d := r.sessions["opencode:ses_d"]; d.LastAt != t0-100_000+16000 {
		t.Errorf("1.x session last active at %d", d.LastAt)
	}
	if _, ok := r.reqs["oc:r:msg_d06"]; ok {
		t.Errorf("an aborted step without usage made a request")
	}
	if c := r.tools["oc:tool:msg_d02/toolu_1"]; c.Kind != model.ToolExec || !c.Verify || c.TS != t0-100_000+4000 || !eqPtr(c.DurationMS, ptr[int64](4000)) {
		t.Errorf("1.x tool call = %+v", c)
	}
	dt := r.turnsOf("opencode:ses_d")
	if len(dt) != 3 || dt[0].Ended != model.TurnCompleted || !eqPtr(dt[0].DurationMS, ptr[int64](8000)) ||
		!eqPtr(dt[1].DurationMS, ptr[int64](3000)) || dt[2].Ended != model.TurnInterrupted {
		t.Errorf("1.x turns = %+v", dt)
	}
	if _, ok := r.events["oc:ev:msg_d06:int"]; !ok {
		t.Errorf("no interrupt event for the aborted 1.x step")
	}
}

// TestWakingMessage covers synthetic messages outside a turn: a background
// subagent's report starts the turn of the step it wakes, and a prompt after
// one that woke nothing starts its own.
func TestWakingMessage(t *testing.T) {
	f := newFixture(t)
	step := func(id string, seq, at int64) {
		f.msg("ses_e", id, "assistant", seq, at, at+300, obj{
			"agent": "build", "model": sonnet, "finish": "stop", "tokens": tokens(5, 5, 0, 0, 0), "content": []obj{},
			"time": obj{"created": at, "firstToken": at + 100, "streamed": at + 300, "completed": at + 300}})
	}
	f.session("ses_e", "", "", "Background work", "2.5.1", t0, t0)
	f.msg("ses_e", "msg_e01", "user", 1, t0+100, t0+100, obj{"text": "start a subagent"})
	step("msg_e02", 2, t0+200)
	f.msg("ses_e", "msg_e03", "idle", 3, t0+600, t0+600, obj{"outcome": "succeeded"})
	f.msg("ses_e", "msg_e04", "synthetic", 4, t0+5000, t0+5000, obj{"text": "report", "metadata": obj{"source": "subagent"}})
	step("msg_e05", 5, t0+5010)
	f.msg("ses_e", "msg_e06", "idle", 6, t0+5400, t0+5400, obj{"outcome": "succeeded"})
	f.msg("ses_e", "msg_e07", "synthetic", 7, t0+8000, t0+8000, obj{"text": "notice"})
	f.msg("ses_e", "msg_e08", "user", 8, t0+9000, t0+9000, obj{"text": "next"})
	step("msg_e09", 9, t0+9100)
	f.msg("ses_e", "msg_e10", "idle", 10, t0+9500, t0+9500, obj{"outcome": "succeeded"})

	r, _ := f.read(0)
	if got := r.turnsOf("opencode:ses_e"); len(got) != 3 {
		t.Fatalf("turns = %+v", got)
	}
	if w := r.turns["oc:t:msg_e04"]; w.Origin != model.OriginAutomation || w.StartedAt != t0+5000 || w.Ended != model.TurnCompleted ||
		r.reqs["oc:r:msg_e05"].TurnID != w.ID || r.reqs["oc:r:msg_e05"].Origin != model.OriginAutomation {
		t.Errorf("woken turn = %+v, request %+v", w, r.reqs["oc:r:msg_e05"])
	}
	if p := r.turns["oc:t:msg_e08"]; p.Origin != model.OriginHuman || p.PromptChars != 4 || r.reqs["oc:r:msg_e09"].TurnID != p.ID {
		t.Errorf("prompt turn = %+v", p)
	}
}

func (r *records) turnsOf(session string) []model.Turn {
	var out []model.Turn
	for _, id := range r.order {
		if t, ok := r.turns[id]; ok && t.SessionID == session {
			out = append(out, t)
		}
	}
	return out
}

func mapsEqual(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestIncrementalRead(t *testing.T) {
	f := newFixture(t)
	f.sessionA()
	f.sessionB()
	f.sessionC()
	f.sessionD()
	_, res := f.read(0)

	// A new turn two hours later: within the lookback everything is reread.
	h2 := t0 + 2*3600*1000
	f.msg("ses_a", "msg_a14", "user", 14, h2, h2, obj{"text": "one more thing"})
	f.msg("ses_a", "msg_a15", "assistant", 15, h2+100, h2+900, obj{
		"agent": "build", "model": sonnet, "finish": "stop", "tokens": tokens(1, 2, 0, 0, 0), "content": []obj{},
		"time": obj{"created": h2 + 100, "completed": h2 + 900}})
	f.msg("ses_a", "msg_a16", "idle", 16, h2+1000, h2+1000, obj{"outcome": "succeeded"})
	_, res = f.read(res.NextOffset)
	if res.NextOffset != h2+1000 {
		t.Fatalf("cursor = %d", res.NextOffset)
	}

	// Ten minutes later another turn starts, with a prompt steered into the
	// running step. Only session A is read, from its last idle message on.
	m10 := h2 + 10*60*1000
	f.msg("ses_a", "msg_a17", "user", 17, m10, m10, obj{"text": "next"})
	f.msg("ses_a", "msg_a18", "assistant", 18, m10+100, m10+100, obj{
		"agent": "build", "model": sonnet, "content": []obj{}, "time": obj{"created": m10 + 100}})
	f.part("ses_a", "msg_a18", 0, m10+200, toolPart("call_9", "shell", "running", obj{"command": "make build"}, "", m10+150, m10+200, 0))
	f.msg("ses_a", "msg_a19", "user", 19, m10+300, m10+300, obj{"text": "and lint"})
	r, res := f.read(res.NextOffset)
	if res.NextOffset != m10+300 {
		t.Errorf("cursor = %d", res.NextOffset)
	}
	var sessions []string
	for id := range r.sessions {
		sessions = append(sessions, id)
	}
	if !slices.Equal(sessions, []string{"opencode:ses_a"}) {
		t.Fatalf("sessions read = %v", sessions)
	}
	var turns []string
	for _, tr := range r.turnsOf("opencode:ses_a") {
		turns = append(turns, tr.ID+"="+tr.Ended)
	}
	if !slices.Equal(turns, []string{"oc:t:msg_a14=completed", "oc:t:msg_a17=open"}) {
		t.Errorf("turns = %v", turns)
	}
	if _, ok := r.reqs["oc:r:msg_a18"]; ok || len(r.reqs) != 1 {
		t.Errorf("requests = %v; a running step has none", keys(r.reqs))
	}
	if c, ok := r.tools["oc:tool:msg_a18/call_9"]; !ok || c.OK != nil || c.DurationMS != nil || !c.Verify {
		t.Errorf("running call = %+v", c)
	}

	// The step ends after the steered prompt, which stays in its turn.
	f.msg("ses_a", "msg_a18", "assistant", 18, m10+100, m10+5000, obj{
		"agent": "build", "model": sonnet, "content": []obj{}, "finish": "stop", "tokens": tokens(3, 4, 0, 0, 0),
		"time": obj{"created": m10 + 100, "streamed": m10 + 1000, "completed": m10 + 5000}})
	f.exec("UPDATE session_part SET data = ?, time_updated = ? WHERE message_id = 'msg_a18'",
		js(toolPart("call_9", "shell", "completed", obj{"command": "make build"}, "ok", m10+150, m10+200, m10+4000)), m10+4000)
	f.msg("ses_a", "msg_a20", "idle", 20, m10+6000, m10+6000, obj{"outcome": "succeeded"})
	r, _ = f.read(res.NextOffset)
	turns = turns[:0]
	for _, tr := range r.turnsOf("opencode:ses_a") {
		turns = append(turns, tr.ID+"="+tr.Ended)
	}
	if !slices.Equal(turns, []string{"oc:t:msg_a14=completed", "oc:t:msg_a17=completed"}) {
		t.Errorf("turns after the step ended = %v", turns)
	}
	if q := r.reqs["oc:r:msg_a18"]; q.TurnID != "oc:t:msg_a17" || q.OutputTokens != 4 {
		t.Errorf("finished step = %+v", q)
	}
	if c := r.tools["oc:tool:msg_a18/call_9"]; !eqPtr(c.OK, ptr(true)) || !eqPtr(c.DurationMS, ptr[int64](3800)) {
		t.Errorf("finished call = %+v", c)
	}

	// A database older than the cursor is read whole.
	r, res = f.read(m10 + 100*3600*1000)
	if len(r.sessions) != 4 || res.NextOffset != m10+6000 {
		t.Errorf("replaced database: %d sessions, cursor %d", len(r.sessions), res.NextOffset)
	}
}

func keys[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func TestMigrationPending(t *testing.T) {
	f := newFixture(t)
	f.sessionA()
	f.exec("CREATE TABLE session (id text PRIMARY KEY)")
	f.exec(`INSERT INTO kv VALUES ('migration.v1-v2', '{"phase":"sessions","cursor":"ses_x"}', 0, 0)`)
	r, res := f.read(0)
	if len(r.reqs) == 0 || res.NextOffset != 0 {
		t.Errorf("while 1.x sessions move: %d requests, cursor %d", len(r.reqs), res.NextOffset)
	}
	f.exec(`UPDATE kv SET value = '{"phase":"completed"}'`)
	if _, res = f.read(0); res.NextOffset != t0+34500 {
		t.Errorf("after the move, cursor = %d", res.NextOffset)
	}
}

func TestOnly1xTables(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	path := filepath.Join(data, "opencode", "opencode.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{"CREATE TABLE session (id text PRIMARY KEY)", "CREATE TABLE message (id text PRIMARY KEY)"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	r, emit := collect()
	res, err := New().ParseSnapshot(context.Background(), model.SourceFile{Path: path}, emit)
	if err != nil || len(r.order) != 0 || res.NextOffset != 0 || res.UnknownTypes["opencode-1.x-tables"] != 1 {
		t.Errorf("1.x database: %v records, %+v, %v", r.order, res, err)
	}
}

func TestNormModelAndErrors(t *testing.T) {
	for in, want := range map[string]string{
		"claude-sonnet-4-5":                               "claude-sonnet-4-5",
		"anthropic/claude-sonnet-4.5":                     "claude-sonnet-4-5",
		"claude-opus-4.5":                                 "claude-opus-4-5",
		"claude-3.5-haiku":                                "claude-3-5-haiku",
		"us.anthropic.claude-sonnet-4-5-20250929-v1:0":    "claude-sonnet-4-5-20250929",
		"global.anthropic.claude-haiku-4-5-20251001-v1:0": "claude-haiku-4-5-20251001",
		"claude-sonnet-4-5@20250929":                      "claude-sonnet-4-5-20250929",
		"openai/gpt-5.1-codex":                            "gpt-5.1-codex",
		"gemini-2.5-pro":                                  "gemini-2.5-pro",
		"moonshotai/kimi-k2-thinking":                     "kimi-k2-thinking",
		"":                                                "",
	} {
		if got := normModel(in); got != want {
			t.Errorf("normModel(%q) = %q, want %q", in, got, want)
		}
	}
	for _, c := range []struct {
		e    failure
		want string
	}{
		{failure{Type: "provider.rate-limit"}, model.ErrRateLimit},
		{failure{Type: "provider.chatgpt-limit"}, model.ErrRateLimit},
		{failure{Type: "provider.quota"}, model.ErrRateLimit},
		{failure{Type: "provider.auth", Status: 401}, model.ErrAuth},
		{failure{Type: "provider.go-access"}, model.ErrAuth},
		{failure{Type: "provider.internal"}, model.ErrServerError},
		{failure{Type: "provider.error", Status: 529}, model.ErrServerError},
		{failure{Type: "provider.error", Status: 429}, model.ErrRateLimit},
		{failure{Type: "provider.invalid-request", Status: 400}, model.ErrOther},
		{failure{Type: "unknown"}, model.ErrOther},
	} {
		if got := classify(&c.e); got != c.want {
			t.Errorf("classify(%+v) = %s, want %s", c.e, got, c.want)
		}
	}
	for v, want := range map[string]bool{"1.1.6": true, "1.3.15": true, "1.3.16": false, "2.5.1": false, "0.15.3": true, "local": false, "1.2.0-beta.1": true} {
		if got := versionBefore(v, 1, 3, 16); got != want {
			t.Errorf("versionBefore(%q) = %t", v, got)
		}
	}
}

func TestContent(t *testing.T) {
	f := newFixture(t)
	f.sessionA()
	ctx := context.Background()
	texts, err := TurnTexts(ctx, f.path, []string{"oc:t:msg_a01", "oc:t:msg_a05", "oc:t:nope", "cc:t:x"})
	if err != nil {
		t.Fatal(err)
	}
	if got := texts["oc:t:msg_a01"]; !strings.HasPrefix(got.Prompt, "Fix internal/store") || got.Reply != "All done." {
		t.Errorf("turn 1 text = %+v", got)
	}
	if got := texts["oc:t:msg_a05"]; got.Prompt != "/review" || len(texts) != 2 {
		t.Errorf("turn texts = %+v", texts)
	}

	span, ok, err := ReadSpan(ctx, f.path, "oc:tool:msg_a02/call_3")
	if err != nil || !ok || span.Input != `{"path":"missing.go"}` || span.Error != "file not found" || span.Output != "file not found" {
		t.Errorf("failed tool span = %+v, %t, %v", span, ok, err)
	}
	span, ok, _ = ReadSpan(ctx, f.path, "oc:tool:msg_a02/call_1")
	if !ok || span.Output != "ok" || span.Error != "" {
		t.Errorf("tool span = %+v", span)
	}
	span, ok, _ = ReadSpan(ctx, f.path, "oc:r:msg_a02")
	if !ok || !slices.Equal(span.Calls, []string{"shell", "edit", "read"}) || span.Output != "" {
		t.Errorf("request span = %+v", span)
	}
	span, ok, _ = ReadSpan(ctx, f.path, "oc:r:msg_a12")
	if !ok || span.Error != "Too many requests" {
		t.Errorf("error span = %+v", span)
	}
	if _, ok, err := ReadSpan(ctx, f.path, "oc:r:msg_missing"); ok || err != nil {
		t.Errorf("missing span found: %t, %v", ok, err)
	}
}

// TestIngest runs the adapter through ingest and the store: the cursor is
// kept between passes, and rereading a turn stores it once.
func TestIngest(t *testing.T) {
	f := newFixture(t)
	f.sessionA()
	f.sessionB()
	ctx := t.Context()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "tokendot.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := ingest.New(ingest.Options{Adapters: []model.Adapter{New()}, Store: st, Workers: 1})
	check := func(requests int64, output int64) {
		t.Helper()
		if err := svc.SyncOnce(ctx); err != nil {
			t.Fatal(err)
		}
		sum, err := st.Summary(ctx, store.Filter{Agent: model.AgentOpenCode})
		if err != nil || sum.Current.Requests != requests || sum.Current.Tokens.Output != output ||
			sum.Current.APIErrors == nil || *sum.Current.APIErrors != 1 {
			t.Fatalf("summary = %+v, %v; want %d requests, %d output, 1 API error", sum.Current, err, requests, output)
		}
	}
	// Output of A: 350+20, 10+1, 300 (compaction), and a rate-limit error; B: 8.
	check(6, 689)
	file, ok, err := st.File(ctx, f.path)
	if err != nil || !ok || file.CommittedOff != t0+34500 || file.ParserVersion != parserVersion {
		t.Fatalf("file state = %+v, %t, %v", file, ok, err)
	}
	// Mark the time so the file's stamp changes on fast file systems.
	time.Sleep(10 * time.Millisecond)
	later := t0 + 3*3600*1000
	f.msg("ses_a", "msg_a14", "user", 14, later, later, obj{"text": "again"})
	f.msg("ses_a", "msg_a15", "assistant", 15, later+100, later+900, obj{
		"agent": "build", "model": sonnet, "finish": "stop", "tokens": tokens(1, 2, 0, 0, 0), "content": []obj{},
		"time": obj{"created": later + 100, "completed": later + 900}})
	check(7, 691)
	check(7, 691)
	sess, err := st.Session(ctx, "opencode:ses_a")
	if err != nil || sess.FilePath != f.path || !sess.RawAvailable {
		t.Fatalf("session = %+v, %v", sess, err)
	}
}
