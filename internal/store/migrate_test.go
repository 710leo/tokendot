package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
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
		if v := userVersion(t, s.r); v != 4 {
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
	path := v1Database(t, "PRAGMA user_version = 9")
	_, err := Open(context.Background(), path)
	if err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("open = %v", err)
	}
	db := openRaw(t, path)
	defer db.Close()
	var n int
	db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('turns') WHERE name = 'prompt_flags'").Scan(&n)
	if userVersion(t, db) != 9 || n != 0 {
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
		if v := userVersion(t, s.r); v != 4 {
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
