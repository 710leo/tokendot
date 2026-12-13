package opencode

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/ingest"
	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/store"
)

// TestReal parses the user's real OpenCode database when TOKENDOT_REAL=1,
// read only. Set XDG_DATA_HOME or OPENCODE_DB to read a copy instead. Only
// aggregate counts and timings are logged, never paths or conversation text.
func TestReal(t *testing.T) {
	if os.Getenv("TOKENDOT_REAL") == "" {
		t.Skip("set TOKENDOT_REAL=1 to run against a real OpenCode database")
	}
	a := New()
	var files int
	for _, root := range a.Roots() {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			path := filepath.Join(root, e.Name())
			if !e.Type().IsRegular() || !a.Match(path) {
				continue
			}
			files++
			var sessions, subagents, turns, open, interrupted, reqs, errs, tools, toolFails, events, ttft, gen, withModel int
			emit := func(r model.Record) {
				switch v := r.(type) {
				case model.Session:
					sessions++
					if v.ParentID != "" {
						subagents++
					}
				case model.Turn:
					turns++
					switch v.Ended {
					case model.TurnOpen:
						open++
					case model.TurnInterrupted:
						interrupted++
					}
				case model.Request:
					reqs++
					if v.ErrorType != "" {
						errs++
					}
					if v.TTFTMS != nil {
						ttft++
					}
					if v.GenTokens != nil {
						gen++
					}
					if v.Model != "" {
						withModel++
					}
				case model.ToolCall:
					tools++
					if v.OK != nil && !*v.OK {
						toolFails++
					}
				case model.SessionEvent:
					events++
				}
			}
			f := model.SourceFile{Path: path, Agent: model.AgentOpenCode}
			start := time.Now()
			res, err := a.ParseSnapshotSince(context.Background(), f, 0, emit)
			full := time.Since(start)
			if err != nil {
				t.Errorf("parse: %v", err)
				continue
			}
			t.Logf("full read: sessions=%d subagents=%d turns=%d open=%d interrupted=%d reqs=%d errs=%d with-model=%d tools=%d tool-fails=%d events=%d ttft=%d gen=%d unknown=%v in %v",
				sessions, subagents, turns, open, interrupted, reqs, errs, withModel, tools, toolFails, events, ttft, gen, res.UnknownTypes, full.Round(time.Millisecond))

			sessions, turns, reqs = 0, 0, 0
			start = time.Now()
			if _, err := a.ParseSnapshotSince(context.Background(), f, res.NextOffset, emit); err != nil {
				t.Errorf("parse since: %v", err)
			}
			t.Logf("read at the cursor: sessions=%d turns=%d reqs=%d in %v", sessions, turns, reqs, time.Since(start).Round(time.Millisecond))
		}
	}
	t.Logf("databases=%d", files)
}

// TestScale times reads of a large synthetic database when
// TOKENDOT_OC_SCALE is a session count: a first read stored through ingest,
// then a read after one session gains a turn.
func TestScale(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("TOKENDOT_OC_SCALE"))
	if n <= 0 {
		t.Skip("set TOKENDOT_OC_SCALE to a session count to time a large database")
	}
	f := newFixture(t)
	start := time.Now()
	tx, err := f.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("x", 400)
	for s := range n {
		sid := fmt.Sprintf("ses_%05d", s)
		base := t0 + int64(s)*3_600_000
		if _, err := tx.Exec(`INSERT INTO session_v2 (id, project_id, slug, directory, version, time_created, time_updated)
			VALUES (?, 'prj', 'slug', '/work/sample', '2.5.1', ?, ?)`, sid, base, base+600_000); err != nil {
			t.Fatal(err)
		}
		seq := 0
		add := func(typ string, at int64, data obj) {
			seq++
			id := fmt.Sprintf("msg_%05d%04d", s, seq)
			data["type"] = typ
			if _, err := tx.Exec(`INSERT INTO session_message VALUES (?, ?, ?, ?, ?, ?, ?)`, id, sid, typ, seq, at, at, js(data)); err != nil {
				t.Fatal(err)
			}
		}
		for turn := range 20 {
			at := base + int64(turn)*30_000
			add("user", at, obj{"text": text, "time": obj{"created": at}})
			for step := range 8 {
				st := at + 1000 + int64(step)*3000
				add("assistant", st, obj{"model": sonnet, "finish": "tool-calls", "tokens": tokens(100, 300, 50, 1000, 200),
					"content": []obj{{"type": "text", "text": text}, toolPart("call", "shell", "completed", obj{"command": "go test ./..."}, text, st+500, st+600, st+900)},
					"time":    obj{"created": st, "firstToken": st + 200, "streamed": st + 800, "completed": st + 1000}})
			}
			add("idle", at+29_000, obj{"outcome": "succeeded", "time": obj{"created": at + 29_000}})
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	f.exec("PRAGMA wal_checkpoint(TRUNCATE)")
	info, _ := os.Stat(f.path)
	t.Logf("built %d sessions, %d messages, %d MB in %v", n, n*20*10, info.Size()>>20, time.Since(start).Round(time.Millisecond))

	ctx := t.Context()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "tokendot.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := ingest.New(ingest.Options{Adapters: []model.Adapter{New()}, Store: st, Workers: 1})
	var reqs int
	count := func(r model.Record) {
		if _, ok := r.(model.Request); ok {
			reqs++
		}
	}
	src := model.SourceFile{Path: f.path, Agent: model.AgentOpenCode}
	start = time.Now()
	res, err := New().ParseSnapshotSince(ctx, src, 0, count)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("parse everything: %d requests in %v", reqs, time.Since(start).Round(time.Millisecond))
	start = time.Now()
	if err := svc.SyncOnce(ctx); err != nil {
		t.Fatal(err)
	}
	t.Logf("first sync (parse and store everything): %v", time.Since(start).Round(time.Millisecond))

	// The last session gains a turn.
	last := fmt.Sprintf("ses_%05d", n-1)
	at := t0 + int64(n)*3_600_000
	f.msg(last, "msg_new1", "user", 1000, at, at, obj{"text": "more"})
	f.msg(last, "msg_new2", "assistant", 1001, at+100, at+900, obj{"model": sonnet, "finish": "stop", "tokens": tokens(1, 2, 0, 0, 0),
		"content": []obj{}, "time": obj{"created": at + 100, "completed": at + 900}})
	reqs = 0
	start = time.Now()
	if _, err := New().ParseSnapshotSince(ctx, src, res.NextOffset, count); err != nil {
		t.Fatal(err)
	}
	t.Logf("parse at the cursor: %d requests in %v", reqs, time.Since(start).Round(time.Millisecond))
	start = time.Now()
	if err := svc.SyncOnce(ctx); err != nil {
		t.Fatal(err)
	}
	t.Logf("next sync: %v", time.Since(start).Round(time.Millisecond))
	reqs = 0
	start = time.Now()
	if _, err := New().ParseSnapshotSince(ctx, src, 0, count); err != nil {
		t.Fatal(err)
	}
	t.Logf("for comparison, parse everything again: %d requests in %v", reqs, time.Since(start).Round(time.Millisecond))
}
