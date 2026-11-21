package detect

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/pricing"
	"github.com/710leo/tokendot/internal/store"
)

// TestToolStatsAgreeWithFindings checks §16.9: over the findings page's
// current window, the tool table's loop failures add up to tool_failure_loop's
// failures, and Claude Code's Bash row has large_command_output's count.
func TestToolStatsAgreeWithFindings(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	prices, err := pricing.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, db: db, prices: prices, agents: map[string]string{}}

	start := at("2026-11-14 08:00")
	f.session(S{ID: "s1", Started: start})
	f.session(S{ID: "s1/sub", Parent: "s1", Started: start})
	f.session(S{ID: "s2", Started: start})
	f.session(S{ID: "c1", Agent: "codex", Started: start})
	ts := start
	call := func(c C) {
		ts += minute
		c.TS = ts
		f.tool(c)
	}
	// Loops: 3 failures across s1 and its subagent, 4 in s2, 3 in Codex.
	call(C{S: "s1", Kind: "exec", Hash: "h1", Fail: true})
	call(C{S: "s1", Kind: "exec", Hash: "h1", Fail: true})
	call(C{S: "s1/sub", Kind: "exec", Hash: "h1", Fail: true})
	for range 4 {
		call(C{S: "s2", Kind: "read", Hash: "hx", Fail: true})
	}
	for range 3 {
		call(C{S: "c1", Name: "exec", Kind: "exec", Hash: "h1", Fail: true, Chars: 30_000})
	}
	// Not loops: twice only, or without a hash.
	call(C{S: "s2", Kind: "exec", Hash: "h2", Fail: true})
	call(C{S: "s2", Kind: "exec", Hash: "h2", Fail: true})
	for range 3 {
		call(C{S: "s2", Kind: "exec", Fail: true})
	}
	// Large outputs.
	for _, n := range []int{25_000, 25_000, store.LargeResultChars, store.LargeResultChars - 1} {
		call(C{S: "s1", Kind: "exec", Chars: n})
	}

	// The current window as the findings page computes it; large output is
	// below its threshold, so read the window rather than the page.
	loops, large := f.current(ToolFailureLoop).params, f.current(LargeCommandOutput).params
	if loops["failures"] != 10 || large["count"] != 3 {
		t.Fatalf("findings: loops %v, large %v", loops, large)
	}
	w := gridWindows(testNow, time.UTC)[3]
	rows, err := st.ToolStats(ctx, store.Filter{From: w.from, To: w.to})
	if err != nil {
		t.Fatal(err)
	}
	var loopFailures, bashLarge int64
	for _, r := range rows {
		loopFailures += r.LoopFailures
		if r.Agent == "claude-code" && r.Name == "Bash" {
			bashLarge = r.LargeResults
		}
	}
	if loopFailures != int64(loops["failures"]) || bashLarge != int64(large["count"]) {
		t.Errorf("tool table: %d loop failures, %d large Bash results; findings %v and %v (rows %+v)",
			loopFailures, bashLarge, loops["failures"], large["count"], rows)
	}
}
