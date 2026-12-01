package agy

import (
	"context"
	"database/sql"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/ingest"
	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/pricing"
	"github.com/710leo/tokendot/internal/store"
)

const fixtureID = "12c0538b-ec08-43c0-bd3c-fa897adb1ad6"
const fixtureUnix = 1796070000

func varint(num, value uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(nil, num<<3), value)
}

func blob(num uint64, data ...[]byte) []byte {
	payload := join(data...)
	out := binary.AppendUvarint(nil, num<<3|2)
	return append(binary.AppendUvarint(out, uint64(len(payload))), payload...)
}

func join(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func str(num uint64, s string) []byte { return blob(num, []byte(s)) }

func at(num uint64, delta uint64) []byte { return blob(num, varint(1, fixtureUnix+delta)) }

func fixtureDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "agy # profile")
	t.Setenv("AGY_HOME", dir)
	return fixtureConversation(t, dir, fixtureID)
}

func fixtureConversation(t *testing.T, dir, id string) (*sql.DB, string) {
	t.Helper()
	root := filepath.Join(dir, "conversations")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, id+".db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA wal_autocheckpoint=0",
		"CREATE TABLE trajectory_metadata_blob (id TEXT PRIMARY KEY, data BLOB)",
		"CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB)",
		"CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, status INTEGER, metadata BLOB, error_details BLOB, step_payload BLOB, step_format INTEGER DEFAULT 0)",
	} {
		execSQL(t, db, q)
	}
	execSQL(t, db, "INSERT INTO trajectory_metadata_blob VALUES ('main', ?)",
		join(at(2, 0), blob(1, str(1, "file:///work/sample%20repo"))))
	execSQL(t, db, "INSERT INTO steps (idx,step_type,status,metadata,step_payload) VALUES (0,14,3,?,?)",
		at(1, 1), blob(19, str(2, "Read the sample.")))
	return db, path
}

func TestAppAndCLISourcesShareUsageAndContent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("AGY_HOME", "")
	cliDir := filepath.Join(home, ".gemini", "antigravity-cli")
	appDir := filepath.Join(home, ".gemini", "antigravity")
	cli, cliFile := fixtureConversation(t, cliDir, fixtureID)
	app, appFile := fixtureConversation(t, appDir, fixtureID)
	appOnly, appOnlyFile := fixtureConversation(t, appDir, "574f9e22-7bb6-45cc-ad0f-4d3de717bc30")
	putReply(t, cli, 1, "shared", 5, false)
	putReply(t, cli, 2, "cli-only", 8, false)
	putReply(t, app, 1, "shared", 5, false)
	putReply(t, app, 2, "app-side", 12, false)
	putReply(t, appOnly, 1, "app-only", 9, false)

	ad := New()
	if !ad.Match(cliFile) || !ad.Match(appFile) || !ad.Match(appOnlyFile) || ad.Match(filepath.Join(appDir, "conversation_summaries.db")) {
		t.Fatalf("matching conversation files under %#v", ad.Roots())
	}
	ctx := t.Context()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "tokendot.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := ingest.New(ingest.Options{Adapters: []model.Adapter{ad}, Store: st, Workers: 1})
	sync := func() {
		t.Helper()
		if err := svc.SyncOnce(ctx); err != nil {
			t.Fatal(err)
		}
		summary, err := st.Summary(ctx, store.Filter{Agent: model.AgentAgy})
		if err != nil || summary.Current.Requests != 4 || summary.Current.Tokens.Output != 48 {
			t.Fatalf("both sources: %+v, %v", summary.Current, err)
		}
	}
	checkFile := func(id, want string) {
		t.Helper()
		sess, err := st.Session(ctx, id)
		if err != nil || sess.FilePath != want || !sess.RawAvailable {
			t.Fatalf("session %s: path %q, available %t, err %v", id, sess.FilePath, sess.RawAvailable, err)
		}
	}
	sid := "agy:" + fixtureID
	sync()
	checkFile(idFromPath(appOnlyFile), appOnlyFile)
	checkFile(sid, appFile)
	if c, ok, err := ReadSpan(ctx, appFile, "agy:r:response:cli-only", false); err != nil || !ok || c.Output != "The sample is ready." {
		t.Fatalf("span in the CLI copy: %#v, %t, %v", c, ok, err)
	}
	// A later sync of the older copy still leaves the newer file preferred.
	execSQL(t, cli, "UPDATE steps SET status = 1 WHERE idx = 0")
	sync()
	checkFile(sid, appFile)

	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(appFile); err != nil {
		t.Fatal(err)
	}
	sync()
	checkFile(sid, cliFile)
}

func execSQL(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func putReply(t *testing.T, db *sql.DB, idx int64, responseID string, when uint64, withRetry bool) {
	t.Helper()
	usage := join(varint(1, 1535), varint(2, 40), varint(3, 12), varint(4, 9),
		varint(5, 90), varint(9, 8), varint(10, 4), str(11, responseID))
	metadata := join(at(1, when-3), at(32, when-3), at(7, when), at(8, when), blob(9, usage))
	execSQL(t, db, "INSERT INTO steps (idx,step_type,status,metadata,step_payload) VALUES (?,15,3,?,?)",
		idx, metadata, blob(20, str(1, "The sample is ready.")))
	chat := join(blob(4, usage), blob(11, varint(1, 1)), blob(12, varint(1, 2)),
		str(19, "gemini-4-neon"), str(21, "Gemini 4 Neon (XHigh)"), blob(17, blob(2, usage)))
	if withRetry {
		chat = append(chat, blob(17, blob(2, varint(1, 1535), varint(2, 3), str(11, "retry-a")))...)
	}
	execSQL(t, db, "INSERT INTO gen_metadata VALUES (?,?)", idx, join(blob(1, chat), blob(2, binary.AppendUvarint(nil, uint64(idx)))))
}

func TestConversationSnapshot(t *testing.T) {
	db, path := fixtureDB(t)
	putReply(t, db, 1, "reply-a", 5, true)
	execSQL(t, db, "INSERT INTO steps (idx,step_type,status,metadata,error_details) VALUES (2,132,7,?,?)",
		join(at(1, 6), at(8, 7), blob(4, str(1, "call-a"), str(2, "read_file"), str(3, `{"path":"missing"}`))),
		str(1, "File not found"))
	// This summary has usage only in steps and omits the model name.
	execSQL(t, db, "INSERT INTO steps (idx,step_type,status,metadata) VALUES (3,23,3,?)",
		join(at(1, 8), blob(9, varint(1, 1535), varint(2, 4), varint(10, 6), varint(9, 2), str(11, "summary-a"))))

	ad := New()
	if !ad.Match(path) || ad.Match(path+"-wal") || ad.Match(filepath.Join(filepath.Dir(path), "conversation_summaries.db")) {
		t.Fatal("only conversation database files should match")
	}
	var records []model.Record
	src := model.SourceFile{Path: path, Agent: model.AgentAgy}
	res, err := ad.ParseSnapshot(t.Context(), src, func(r model.Record) { records = append(records, r) })
	if err != nil || len(res.UnknownTypes) != 0 {
		t.Fatalf("parse: %v, %+v", err, res)
	}
	var requests []model.Request
	var turn model.Turn
	var tool model.ToolCall
	var session model.Session
	for _, r := range records {
		switch x := r.(type) {
		case model.Request:
			requests = append(requests, x)
		case model.Turn:
			turn = x
		case model.ToolCall:
			tool = x
		case model.Session:
			session = x
		}
	}
	if session.Cwd != filepath.FromSlash("/work/sample repo") || turn.PromptChars != 16 ||
		session.StartedAt != fixtureUnix*1000 || session.LastAt != (fixtureUnix+8)*1000 {
		t.Fatalf("session or turn fields: %+v, %+v", session, turn)
	}
	if len(requests) != 3 {
		t.Fatalf("want the reply, retry, and step-only usage, got %+v", requests)
	}
	main := requests[0]
	if main.TurnID != turn.ID || main.Model != "gemini-4-neon" || main.Effort != "xhigh" ||
		main.TS != (fixtureUnix+5)*1000 || main.DurationMS == nil || *main.DurationMS != 3000 ||
		main.TTFTMS == nil || *main.TTFTMS != 1000 ||
		main.InputTokens != 40 || main.OutputTokens != 12 || main.ReasoningTokens != 8 ||
		main.CacheReadTokens != 90 || main.CacheWriteTokens != 9 || main.GenMS != nil || main.GenTokens != nil {
		t.Fatalf("reply: %+v", main)
	}
	if requests[1].InputTokens != 3 || requests[2].OutputTokens != 8 || requests[2].Model != main.Model {
		t.Fatalf("retry and step-only usage: %+v", requests[1:])
	}
	if tool.OK == nil || *tool.OK || tool.TurnID != turn.ID || tool.Kind != model.ToolRead {
		t.Fatalf("tool: %+v", tool)
	}
	text, err := TurnTexts(t.Context(), path)
	if err != nil || text[turn.ID] != (TurnText{Prompt: "Read the sample.", Reply: "The sample is ready."}) {
		t.Fatalf("turn text: %+v, %v", text, err)
	}
	if span, ok, err := ReadSpan(t.Context(), path, main.ID, false); err != nil || !ok || span.Output != "The sample is ready." {
		t.Fatalf("request text: %+v, %v, %v", span, ok, err)
	}
	if span, ok, err := ReadSpan(t.Context(), path, tool.ID, true); err != nil || !ok || span.Output != "File not found" {
		t.Fatalf("tool text: %+v, %v, %v", span, ok, err)
	}
}

func TestGenerationSpeedUsesStreamWithoutFirstTokenWait(t *testing.T) {
	p := parser{session: model.Session{ID: "agy:fixture"}}
	g := generation{label: label{name: "gemini-4-neon"}, start: fixtureUnix * 1000, ttft: 5000, stream: 2000}
	u := usage{output: 280, think: 200}
	r, ok := p.request(u, "agy:r:streamed", nil, g, false)
	if !ok || r.GenTokens == nil || *r.GenTokens != 279 || r.GenMS == nil || *r.GenMS != 2000 ||
		r.DurationMS == nil || *r.DurationMS != 7000 || r.TTFTMS == nil || *r.TTFTMS != 5000 {
		t.Fatalf("generation fields: %+v", r)
	}
	r, _ = p.request(u, "agy:r:retry", nil, g, true)
	if r.GenTokens != nil || r.GenMS != nil {
		t.Fatalf("retry inherited the final attempt's timing: %+v", r)
	}
}

func TestSyncDetectsWALOnlyChanges(t *testing.T) {
	db, path := fixtureDB(t)
	putReply(t, db, 1, "reply-a", 5, false)
	execSQL(t, db, "PRAGMA wal_checkpoint(TRUNCATE)")

	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "tokendot.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	prices, err := pricing.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	newIngest := func() *ingest.Service {
		return ingest.New(ingest.Options{Adapters: []model.Adapter{New()}, Store: st, Prices: prices,
			Debounce: 20 * time.Millisecond, RescanEvery: time.Hour})
	}
	ctx, cancel := context.WithCancel(t.Context())
	s := newIngest()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	filter := store.Filter{Agent: model.AgentAgy}
	waitFor := func(want int64) store.Totals {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			sum, err := st.Summary(t.Context(), filter)
			if err != nil {
				t.Fatal(err)
			}
			if sum.Current.Requests == want {
				return sum.Current
			}
			if time.Now().After(deadline) {
				t.Fatalf("got %+v, want %d requests; ingest progress %+v", sum.Current, want, s.Progress())
			}
			time.Sleep(15 * time.Millisecond)
		}
	}
	waitFor(1)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	putReply(t, db, 2, "reply-b", 12, false)
	got := waitFor(2)
	if got.Tokens != (store.Tokens{Input: 80, Output: 24, CacheRead: 180, CacheWrite: 18}) || got.UnpricedRequests != 0 || got.CostUSD <= 0 {
		t.Fatalf("usage or pricing: %+v", got)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("the test commit unexpectedly changed the main SQLite file")
	}
	execSQL(t, db, "PRAGMA wal_checkpoint(TRUNCATE)")
	if err := newIngest().SyncOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if again := waitFor(2); !reflect.DeepEqual(again, got) {
		t.Fatalf("reload changed the same usage: %+v vs %+v", got, again)
	}
}

func TestSnapshotUpgradeKeepsCompactedUsage(t *testing.T) {
	db, path := fixtureDB(t)
	putReply(t, db, 1, "reply-a", 5, false)
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "tokendot.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := ingest.New(ingest.Options{Adapters: []model.Adapter{New()}, Store: st})
	if err := svc.SyncOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	state, ok, err := st.File(t.Context(), path)
	if err != nil || !ok {
		t.Fatalf("source state: %v, %v", ok, err)
	}
	state.ParserVersion--
	if err := st.Apply(t.Context(), store.Batch{File: state}); err != nil {
		t.Fatal(err)
	}
	execSQL(t, db, "DELETE FROM gen_metadata WHERE idx = 1")
	execSQL(t, db, "DELETE FROM steps WHERE idx = 1")
	if err := svc.SyncOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	sum, err := st.Summary(t.Context(), store.Filter{Agent: model.AgentAgy})
	if err != nil || sum.Current.Requests != 1 || sum.Current.Tokens.Output != 12 {
		t.Fatalf("upgrading after compaction lost usage: %+v, %v", sum.Current, err)
	}
}
