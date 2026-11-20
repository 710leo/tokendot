package codex

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

// TestMain keeps the tests away from the user's real session index unless
// the opt-in real-data test is running.
func TestMain(m *testing.M) {
	if os.Getenv("TOKENDOT_REAL") != "1" {
		dir, err := os.MkdirTemp("", "codex-home")
		if err != nil {
			panic(err)
		}
		os.Setenv("CODEX_HOME", dir)
		code := m.Run()
		os.RemoveAll(dir)
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func writeIndex(t *testing.T, home, content string, mtime time.Time) {
	t.Helper()
	path := filepath.Join(home, "session_index.jsonl")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func sessionTitle(t *testing.T, a *Adapter, data []byte) string {
	t.Helper()
	var title string
	n := 0
	_, err := a.Parse(t.Context(), model.SourceFile{Path: syntheticFn, Agent: model.AgentCodex}, bytes.NewReader(data), 0, func(r model.Record) {
		if s, ok := r.(model.Session); ok {
			title = s.Title
			n++
		}
	})
	// Errorf, not Fatalf: this also runs on goroutines.
	if err != nil || n != 1 {
		t.Errorf("parse: err %v, %d sessions", err, n)
	}
	return title
}

func TestSessionTitles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	a := New()
	data := joinLines(lMeta, lStart, lRec)

	if got := sessionTitle(t, a, data); got != "" {
		t.Errorf("missing index: title %q", got)
	}

	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	writeIndex(t, home, `{"id":"sess-1","thread_name":"First name","updated_at":"2026-11-01T10:00:00Z"}
not json
{"id":"other","thread_name":"Other thread","updated_at":"2026-11-01T10:00:01Z"}
{"id":"sess-1","thread_name":"Renamed","updated_at":"2026-11-01T10:00:02Z"}
{"id":"sess-1","thread_name":`, t0)
	if got := sessionTitle(t, a, data); got != "Renamed" {
		t.Errorf("title %q, want the last complete line for the id", got)
	}

	// A changed index is picked up on the next parse.
	writeIndex(t, home, `{"id":"sess-1","thread_name":"Third","updated_at":"2026-11-01T11:00:00Z"}`+"\n", t0.Add(time.Hour))
	if got := sessionTitle(t, a, data); got != "Third" {
		t.Errorf("after index change: title %q", got)
	}

	writeIndex(t, home, "\x00garbage\n", t0.Add(2*time.Hour))
	if got := sessionTitle(t, a, data); got != "" {
		t.Errorf("malformed index: title %q", got)
	}

	os.Remove(filepath.Join(home, "session_index.jsonl"))
	if got := sessionTitle(t, a, data); got != "" {
		t.Errorf("removed index: title %q", got)
	}
}

func TestSessionTitlesConcurrent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	writeIndex(t, home, `{"id":"sess-1","thread_name":"Shared","updated_at":"2026-11-01T10:00:00Z"}`+"\n", time.Now())
	a := New()
	data := joinLines(lMeta, lStart, lRec)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if got := sessionTitle(t, a, data); got != "Shared" {
				t.Errorf("title %q", got)
			}
		})
	}
	wg.Wait()
}
