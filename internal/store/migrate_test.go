package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

// openRaw opens a database file without the store, to build old versions.
func openRaw(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+uriPath(path))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	return db
}

func execAll(t *testing.T, db *sql.DB, stmts ...string) {
	t.Helper()
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func userVersion(t *testing.T, db interface {
	QueryRow(string, ...any) *sql.Row
}) int {
	t.Helper()
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// v1Database writes a version 1 database holding one session with a turn,
// a tool call and a request, plus rollups and a setting.
func v1Database(t *testing.T, extra ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "v1.db")
	db := openRaw(t, path)
	defer db.Close()
	execAll(t, db, schemaSQL, "PRAGMA user_version = 1",
		`INSERT INTO sessions(id, agent, started_at, last_at, file_path) VALUES('claude-code:old', 'claude-code', 1000, 2000, '/old.jsonl')`,
		`INSERT INTO turns(id, session_id, agent, started_at, duration_ms, origin, ended, prompt_chars, src_off)
			VALUES('t1', 'claude-code:old', 'claude-code', 1000, 500, 'human', 'completed', 42, 1)`,
		`INSERT INTO tool_calls(id, session_id, ts, name, kind, origin, ok, src_off)
			VALUES('c1', 'claude-code:old', 1100, 'Bash', 'exec', 'human', 1, 2)`,
		`INSERT INTO requests(id, session_id, agent, ts, model, origin, kind, input_tokens, cost_usd, src_off)
			VALUES('r1', 'claude-code:old', 'claude-code', 1200, 'opus', 'human', 'message', 77, 0.5, 3)`,
		`INSERT INTO rollup_hourly VALUES(0, 'claude-code', 'opus', 0, 'human', 'message', 1, 0, 77, 0, 0, 0, 0, 0.5, 0)`,
		`INSERT INTO settings VALUES('theme', 'dark')`)
	execAll(t, db, extra...)
	return path
}

func TestMigrateFromV1(t *testing.T) {
	ctx := context.Background()
	path := v1Database(t)
	for range 2 { // the second open must find nothing to do
		s, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		if v := userVersion(t, s.r); v != schemaVersion {
			t.Fatalf("user_version = %d", v)
		}
		if countRows(t, s, "SELECT prompt_chars FROM turns WHERE id = 't1'") != 42 ||
			countRows(t, s, "SELECT prompt_flags FROM turns WHERE id = 't1'") != 0 ||
			countRows(t, s, "SELECT verify FROM tool_calls WHERE id = 'c1'") != 0 ||
			countRows(t, s, "SELECT input_tokens FROM requests WHERE id = 'r1'") != 77 ||
			countRows(t, s, "SELECT COUNT(*) FROM rollup_hourly") != 1 ||
			countRows(t, s, "SELECT COUNT(*) FROM finding_states") != 0 ||
			countRows(t, s, "SELECT COUNT(*) FROM session_reviews") != 0 ||
			countRows(t, s, "SELECT COUNT(*) FROM reports") != 0 {
			t.Fatal("data or new columns wrong after migration")
		}
		if v, ok, _ := s.Setting(ctx, "theme"); !ok || v != "dark" {
			t.Fatal("setting lost")
		}
		// The migrated database accepts new records with the new fields.
		applyOK(t, s, Batch{Turns: []model.Turn{{ID: "t2", SessionID: "claude-code:old", Agent: "claude-code",
			StartedAt: 1500, Origin: model.OriginHuman, Ended: model.TurnOpen, PromptFlags: 3}}})
		if countRows(t, s, "SELECT prompt_flags FROM turns WHERE id = 't2'") != 3 {
			t.Fatal("prompt_flags not stored after migration")
		}
		s.Close()
	}
}

func TestMigrateFailureKeepsOldVersion(t *testing.T) {
	// tool_calls already has a verify column, so the second ALTER of
	// migrate_002 fails after the first one ran.
	path := v1Database(t, "ALTER TABLE tool_calls ADD COLUMN verify INTEGER")
	_, err := Open(context.Background(), path)
	if err == nil || !strings.Contains(err.Error(), "version 1 to 2") {
		t.Fatalf("open = %v", err)
	}
	db := openRaw(t, path)
	defer db.Close()
	if v := userVersion(t, db); v != 1 {
		t.Fatalf("user_version = %d after failed migration", v)
	}
	var n int
	db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('turns') WHERE name = 'prompt_flags'").Scan(&n)
	if n != 0 {
		t.Fatal("first ALTER of the failed migration was kept")
	}
	db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE name = 'finding_states'").Scan(&n)
	if n != 0 {
		t.Fatal("finding_states created by the failed migration")
	}
}

func TestNewerVersionRefused(t *testing.T) {
	newer := schemaVersion + 1
	path := v1Database(t, fmt.Sprintf("PRAGMA user_version = %d", newer))
	_, err := Open(context.Background(), path)
	if err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("open = %v", err)
	}
	db := openRaw(t, path)
	defer db.Close()
	var n int
	db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('turns') WHERE name = 'prompt_flags'").Scan(&n)
	if userVersion(t, db) != newer || n != 0 {
		t.Fatal("newer database was modified")
	}
}

func TestReader(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	r := s.Reader()
	if _, err := r.ExecContext(ctx, "INSERT INTO settings VALUES('x', 'y')"); err == nil {
		t.Fatal("write through Reader succeeded")
	}
	// Turning query_only off does not help: the file is opened read-only.
	conn, err := r.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA query_only = 0"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, "INSERT INTO settings VALUES('x', 'y')"); err == nil {
		t.Fatal("write through Reader succeeded with query_only off")
	}
	conn.Close()

	// Committed writes are visible at once.
	var before int
	r.QueryRowContext(ctx, "SELECT COUNT(*) FROM requests").Scan(&before)
	applyOK(t, s, sampleBatch())
	var after int
	if err := r.QueryRowContext(ctx, "SELECT COUNT(*) FROM requests").Scan(&after); err != nil {
		t.Fatal(err)
	}
	if before != 0 || after == 0 {
		t.Fatalf("requests before %d after %d", before, after)
	}
}

func TestFindingStates(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if got, err := s.FindingStates(ctx); err != nil || len(got) != 0 || got == nil {
		t.Fatalf("empty = %v %v", got, err)
	}
	b := 0.25
	set := func(f FindingState) {
		t.Helper()
		if err := s.SetFindingState(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	set(FindingState{Detector: "z-retry", State: "ignored", Reason: "noise", UpdatedAt: 5})
	set(FindingState{Detector: "a-verify", State: "adopted", AdoptedAt: 100, Baseline: &b})
	got, _ := s.FindingStates(ctx)
	if len(got) != 2 || got[0].Detector != "a-verify" || *got[0].Baseline != 0.25 || got[0].AdoptedAt != 100 ||
		got[0].UpdatedAt < time.Now().Add(-time.Minute).UnixMilli() || got[1].Baseline != nil || got[1].Reason != "noise" || got[1].UpdatedAt != 5 {
		t.Fatalf("states = %+v", got)
	}
	set(FindingState{Detector: "z-retry", State: "adopted", UpdatedAt: 9})
	got, _ = s.FindingStates(ctx)
	if got[1].State != "adopted" || got[1].Reason != "" || got[1].UpdatedAt != 9 {
		t.Fatalf("after upsert = %+v", got[1])
	}
	for _, bad := range []FindingState{{State: "adopted"}, {Detector: "x", State: "maybe"}} {
		if err := s.SetFindingState(ctx, bad); !errors.Is(err, ErrBadQuery) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}

	// ResetFile and Prune leave decisions alone.
	applyOK(t, s, sampleBatch())
	if err := s.ResetFile(ctx, pFile); err != nil {
		t.Fatal(err)
	}
	if err := s.Prune(ctx, base+100*hourMS); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.FindingStates(ctx); len(got) != 2 {
		t.Fatalf("states after reset and prune = %+v", got)
	}

	set(FindingState{Detector: "z-retry"}) // empty state deletes
	if got, _ := s.FindingStates(ctx); len(got) != 1 || got[0].Detector != "a-verify" {
		t.Fatalf("after delete = %+v", got)
	}
}

func TestMigrateFromV2(t *testing.T) {
	ctx := context.Background()
	path := v1Database(t, migrate002SQL, "PRAGMA user_version = 2",
		"UPDATE turns SET prompt_flags = 5 WHERE id = 't1'",
		"UPDATE tool_calls SET verify = 1 WHERE id = 'c1'",
		`INSERT INTO finding_states(detector, state, adopted_at, baseline, reason, updated_at)
			VALUES('retry', 'adopted', 10, 0.5, 'why', 11)`)
	for range 2 {
		s, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		if v := userVersion(t, s.r); v != schemaVersion {
			t.Fatalf("user_version = %d", v)
		}
		fs, err := s.FindingStates(ctx)
		if err != nil || len(fs) != 1 || fs[0].Reason != "why" || *fs[0].Baseline != 0.5 {
			t.Fatalf("finding states = %+v %v", fs, err)
		}
		if countRows(t, s, "SELECT prompt_flags FROM turns WHERE id = 't1'") != 5 ||
			countRows(t, s, "SELECT verify FROM tool_calls WHERE id = 'c1'") != 1 ||
			countRows(t, s, "SELECT input_tokens FROM requests WHERE id = 'r1'") != 77 ||
			countRows(t, s, "SELECT COUNT(*) FROM session_reviews") != 0 ||
			countRows(t, s, "SELECT COUNT(*) FROM reports") != 0 {
			t.Fatal("data lost or new tables missing after migration from version 2")
		}
		s.Close()
	}
}

// TestMigrateFromV4 opens a version 4 database whose rows predate the
// columns of version 5. Until ingest rereads their files, they read as
// requests without a time to first token and calls without output.
func TestMigrateFromV4(t *testing.T) {
	ctx := context.Background()
	path := v1Database(t, migrate002SQL, migrate003SQL, migrate004SQL, "PRAGMA user_version = 4",
		`INSERT INTO turns(id, session_id, agent, started_at, duration_ms, origin, ended, prompt_chars, src_off)
			VALUES('t4', 'claude-code:old', 'claude-code', 10000, 4000, 'human', 'completed', 0, 4)`,
		`INSERT INTO requests(id, session_id, turn_id, agent, ts, model, origin, kind, output_tokens, cost_usd,
				started_at, duration_ms, src_off)
			VALUES('r4', 'claude-code:old', 't4', 'claude-code', 11500, 'opus', 'human', 'message', 900, 0.1, 10000, 2000, 5)`,
		`INSERT INTO tool_calls(id, session_id, turn_id, ts, name, kind, origin, ok, duration_ms, verify, src_off)
			VALUES('c4', 'claude-code:old', 't4', 12000, 'Edit', 'edit', 'human', 1, 1000, 0, 6)`)
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := userVersion(t, s.r); v != schemaVersion {
		t.Fatalf("user_version = %d", v)
	}
	if countRows(t, s, "SELECT COUNT(*) FROM requests WHERE ttft_ms IS NULL AND thinking_ms IS NULL") != 2 ||
		countRows(t, s, `SELECT COUNT(*) FROM tool_calls WHERE lines_added IS NULL AND lines_removed IS NULL
			AND git_commit = 0 AND pr_create = 0`) != 2 {
		t.Fatal("new columns of old rows are not NULL and 0")
	}

	f := Filter{From: 1, To: 20000}
	q := StatsQuery{Filter: f, Bucket: BucketDay}
	sp, err := s.Spans(ctx, SpanQuery{Filter: f, By: SpanByType})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(sp.Spans, func(r SpanRow) bool { return r.Key == SpanLLM })
	if i < 0 || sp.Spans[i].Count != 2 || sp.Spans[i].TTFTTimed != 0 || sp.Spans[i].TTFTP50MS != nil || sp.Spans[i].GenTPS != nil {
		t.Fatalf("spans of old rows = %+v", sp.Spans)
	}
	spans, err := s.TurnSpans(ctx, "t4")
	if err != nil || len(spans) != 2 || spans[0].ID != "r4" || spans[0].TTFTMS != nil {
		t.Fatalf("turn spans of old rows = %+v %v", spans, err)
	}
	ts, err := s.TurnStats(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	// t4 runs [10000, 14000): r4 covers [10000, 12000), c4 [12000, 13000).
	// t1 has no spans: its 500 ms are other.
	if c := ts.Current; c.WaitMS != 0 || c.ModelMS != 2000 || c.ToolMS != 1000 || c.OtherMS != 1500 {
		t.Fatalf("turn stats of old rows = %+v", c)
	}
	cs, err := s.ContextStats(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range cs.Bands {
		if b.TTFTTimed != 0 || b.TTFTP50MS != nil {
			t.Fatalf("context band of old rows = %+v", b)
		}
	}
	out, err := s.OutputStats(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if out.Current != (OutputTotals{}) || out.LinesAdded[0] != 0 || out.Commits[0] != 0 {
		t.Fatalf("output of old rows = %+v", out)
	}

	// The reread replaces the old rows with ones that carry the new fields.
	r := rq("r4", "claude-code:old", 11500, "opus", 0, 900, 0, 0)
	r.TurnID, r.StartedAt, r.DurationMS, r.TTFTMS, r.ThinkingMS = "t4", 10000, i64(2000), i64(500), i64(300)
	applyOK(t, s, Batch{Requests: []model.Request{r}, ToolCalls: []model.ToolCall{{ID: "c4", SessionID: "claude-code:old",
		TurnID: "t4", TS: 12000, Name: "Edit", Kind: model.ToolEdit, Origin: model.OriginHuman, OK: bptr(true),
		DurationMS: i64(1000), LinesAdded: intp(7), LinesRemoved: intp(2), SrcOff: 6}}})
	if got, _ := requestRow(t, s, "r4"); !eqPtr(got.TTFTMS, i64(500)) || !eqPtr(got.ThinkingMS, i64(300)) {
		t.Fatalf("reread request = %+v", got)
	}
	if ts, err = s.TurnStats(ctx, q); err != nil {
		t.Fatal(err)
	}
	if c := ts.Current; c.WaitMS != 500 || c.ModelMS != 1500 {
		t.Fatalf("turn stats after the reread = %+v", c)
	}
	if out, err = s.OutputStats(ctx, q); err != nil {
		t.Fatal(err)
	}
	if want := (OutputTotals{EditCalls: 1, LinesAdded: 7, LinesRemoved: 2}); out.Current != want {
		t.Fatalf("output after the reread = %+v", out.Current)
	}
}

// TestMigrateFromV5 opens a version 5 database whose requests predate the
// timed generation stretch of version 6. Until ingest rereads their files
// they have no speed, not even the Claude Code request that the speed of
// version 5, output over the time after the first token, would have timed.
func TestMigrateFromV5(t *testing.T) {
	ctx := context.Background()
	path := v1Database(t, migrate002SQL, migrate003SQL, migrate004SQL, migrate005SQL, "PRAGMA user_version = 5",
		`INSERT INTO requests(id, session_id, agent, ts, model, origin, kind, output_tokens, cost_usd,
				started_at, duration_ms, ttft_ms, thinking_ms, src_off)
			VALUES('r5', 'claude-code:old', 'claude-code', 11500, 'opus', 'human', 'message', 900, 0.1, 9500, 2000, 500, 300, 5)`)
	for range 2 { // the second open must find nothing to do
		s, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		if v := userVersion(t, s.r); v != schemaVersion {
			t.Fatalf("user_version = %d", v)
		}
		if countRows(t, s, "SELECT COUNT(*) FROM requests WHERE gen_tokens IS NULL AND gen_ms IS NULL") != 2 ||
			countRows(t, s, "SELECT ttft_ms FROM requests WHERE id = 'r5'") != 500 {
			t.Fatal("new columns of old rows are not NULL, or old data lost")
		}
		if got, _ := requestRow(t, s, "r5"); got.GenTokens != nil || got.GenMS != nil || !eqPtr(got.TTFTMS, i64(500)) {
			t.Fatalf("old request = %+v", got)
		}
		sp, err := s.Spans(ctx, SpanQuery{Filter: Filter{From: 1, To: 20000}, By: SpanByType})
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(sp.Spans, func(r SpanRow) bool { return r.Key == SpanLLM })
		if i < 0 || sp.Spans[i].Count != 2 || sp.Spans[i].TTFTTimed != 1 || sp.Spans[i].GenTimed != 0 || sp.Spans[i].GenTPS != nil {
			t.Fatalf("spans of old rows = %+v", sp.Spans)
		}
		s.Close()
	}

	// The reread replaces the old row with one that carries the stretch.
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := rq("r5", "claude-code:old", 11500, "opus", 0, 900, 0, 0)
	r.StartedAt, r.DurationMS, r.TTFTMS, r.ThinkingMS, r.GenTokens, r.GenMS = 9500, i64(2000), i64(500), i64(300), i64(900), i64(1500)
	applyOK(t, s, Batch{Requests: []model.Request{r}})
	sp, err := s.Spans(ctx, SpanQuery{Filter: Filter{From: 1, To: 20000}, By: SpanByType})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(sp.Spans, func(r SpanRow) bool { return r.Key == SpanLLM })
	if i < 0 || sp.Spans[i].GenTimed != 1 || fmtF(sp.Spans[i].GenTPS) != "600" {
		t.Fatalf("spans after the reread = %+v", sp.Spans)
	}
}

func TestMigrateFromV6(t *testing.T) {
	ctx := context.Background()
	path := v1Database(t, migrate002SQL, migrate003SQL, migrate004SQL, migrate005SQL, migrate006SQL, "PRAGMA user_version = 6",
		`INSERT INTO rate_limits(agent, name, ts, used_percent, window_minutes, resets_at, plan_type) VALUES
			('claude-code', 'five_hour', 1000, 30, 300, 9000, NULL),
			('claude-code', 'seven_day', 1000, 100, 10080, 900, NULL),
			('codex', 'primary', 2000, 12, 0, 0, 'plus')`)
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := userVersion(t, s.r); v != schemaVersion {
		t.Fatalf("user_version = %d", v)
	}
	// Only the snapshot that is in force and has a window length starts the history.
	if got := samples(t, s, "claude-code", 300); len(got) != 1 || got[0] != (sampleRow{1000, 30, 9000}) {
		t.Fatalf("samples = %+v", got)
	}
	if n := countRows(t, s, "SELECT COUNT(*) FROM rate_limit_samples"); n != 1 {
		t.Fatalf("%d samples, want 1", n)
	}
}

func TestMigrateFromV8NormalizesDecodeSamples(t *testing.T) {
	ctx := t.Context()
	path := v1Database(t, migrate002SQL, migrate003SQL, migrate004SQL, migrate005SQL, migrate006SQL,
		migrate007SQL, migrate008SQL, "PRAGMA user_version = 8",
		`INSERT INTO sessions (id, agent, started_at, last_at, file_path) VALUES
			('claude-code:s', 'claude-code', 1000, 2000, '/cc'),
			('agy:s', 'agy', 1000, 2000, '/agy'),
			('codex:s', 'codex', 1000, 2000, '/cx'),
			('codex:gone', 'codex', 1000, 2000, '/gone')`,
		`INSERT INTO source_files (path, agent, session_id, size, mtime_ms, committed_off, parser_version, missing_since) VALUES
			('/cc', 'claude-code', 'claude-code:s', 100, 1020, 100, 6, NULL),
			('/agy', 'agy', 'agy:s', 100, 1020, 0, 2, NULL),
			('/cx', 'codex', 'codex:s', 100, 1020, 100, 7, NULL),
			('/gone', 'codex', 'codex:gone', 100, 1020, 100, 7, 2010)`,
		`INSERT INTO requests (id, session_id, agent, ts, model, origin, kind, output_tokens, gen_tokens, gen_ms, src_off)
			SELECT id, id, agent, 2000, 'model', 'human', 'message', 301, 250, 1000, 1 FROM sessions`)
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	for _, sid := range []string{"claude-code:s", "agy:s", "codex:s", "codex:gone"} {
		r, ok := requestRow(t, s, sid)
		if !ok || r.OutputTokens != 301 || !eqPtr(r.GenTokens, i64(249)) || !eqPtr(r.GenMS, i64(1000)) {
			t.Errorf("normalized request %q: %+v", sid, r)
		}
	}
	for _, want := range []struct {
		path                  string
		version               int
		mtime, off, missingAt int64
	}{{"/cc", 7, 1020, 100, 0}, {"/agy", 3, 1020, 0, 0}, {"/cx", 8, -1, 0, 0}, {"/gone", 8, -1, 0, 2010}} {
		file, ok, err := s.File(ctx, want.path)
		if err != nil || !ok || file.ParserVersion != want.version || file.MtimeMS != want.mtime ||
			file.CommittedOff != want.off || file.MissingSince != want.missingAt {
			t.Errorf("upgraded source %q: %+v, %v", want.path, file, err)
		}
	}
}
