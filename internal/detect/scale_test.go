package detect

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"testing"
	"time"
)

// TestScale fills the database like the store's TestScale, about 300,000
// requests across 1,000 sessions over 180 days, and times the findings page
// and the habit windows. Run with -v to see the numbers.
func TestScale(t *testing.T) {
	if testing.Short() {
		t.Skip("scale check skipped with -short")
	}
	f := newFixture(t)
	ctx := context.Background()
	rng := rand.New(rand.NewPCG(42, 42))
	end := at("2026-11-19 00:00") // the findings window end as of testNow
	start := end - 180*day

	tx, err := f.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	prep := func(q string) func(args ...any) {
		st, err := tx.Prepare(q)
		if err != nil {
			t.Fatal(err)
		}
		return func(args ...any) {
			if _, err := st.Exec(args...); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := range 6 {
		prep(`INSERT INTO projects(id, root, name, kind) VALUES (?, ?, ?, 'repo')`)(i+1, fmt.Sprintf("/w/%d", i), fmt.Sprintf("p%d", i))
	}
	session := prep(`INSERT INTO sessions(id, agent, parent_id, project_id, title, started_at, last_at, file_path) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	request := prep(`INSERT INTO requests(id, session_id, turn_id, agent, ts, model, origin, kind, input_tokens, output_tokens,
		cache_read_tokens, cache_write_tokens, cost_usd, src_off) VALUES (?, ?, ?, ?, ?, ?, ?, 'message', ?, ?, ?, ?, ?, 0)`)
	turn := prep(`INSERT INTO turns(id, session_id, agent, started_at, duration_ms, model, origin, ended, prompt_chars, prompt_flags, src_off)
		VALUES (?, ?, ?, ?, ?, ?, ?, 'completed', ?, ?, 0)`)
	tool := prep(`INSERT INTO tool_calls(id, session_id, turn_id, ts, name, kind, origin, ok, result_chars, input_hash, verify, src_off)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`)
	event := prep(`INSERT INTO session_events(id, session_id, ts, kind, src_off) VALUES (?, ?, ?, 'compaction', 0)`)
	kinds := [][2]string{{"Read", "read"}, {"Grep", "search"}, {"Edit", "edit"}, {"Bash", "exec"}}
	requests := 0
	var lastParent string
	for i := range 1000 {
		codex := i%5 == 4
		sub := !codex && i%5 == 1 && lastParent != ""
		agent, origin := "claude-code", "human"
		var sid string
		var parent any
		switch {
		case codex:
			agent, sid = "codex", fmt.Sprintf("codex:s%04d", i)
		case sub:
			sid, parent, origin = fmt.Sprintf("%s/agent-%d", lastParent, i), lastParent, "subagent"
		default:
			sid = fmt.Sprintf("claude-code:s%04d", i)
			lastParent = sid
		}
		sessStart := start + rng.Int64N(180*day-8*60*minute)
		session(sid, agent, parent, 1+rng.IntN(6), "t", sessStart, sessStart, "/f/"+sid)
		n := 150 + rng.IntN(300)
		var turnID string
		ts := sessStart
		for k := range n {
			ts = sessStart + int64(k)*int64(30_000+rng.IntN(60_000))
			if k%10 == 0 {
				turnID = fmt.Sprintf("%s:t%d", sid, k)
				turn(turnID, sid, agent, ts, 5000+rng.Int64N(300000), "test-premium", origin, 10+rng.IntN(200), rng.IntN(32))
			}
			request(fmt.Sprintf("%s:r%d", sid, k), sid, turnID, agent, ts, "test-premium", origin,
				rng.Int64N(50), rng.Int64N(3000), 20000+rng.Int64N(200000), rng.Int64N(5000), 0.01)
			requests++
			if rng.IntN(3) == 0 {
				kd := kinds[rng.IntN(len(kinds))]
				verify := kd[1] == "exec" && rng.IntN(4) == 0
				tool(fmt.Sprintf("%s:c%d", sid, k), sid, turnID, ts, kd[0], kd[1], origin, rng.IntN(10) != 0,
					rng.IntN(30_000), fmt.Sprintf("h%d", k%7), verify)
			}
		}
		for range rng.IntN(4) {
			event(fmt.Sprintf("%s:e%d", sid, rng.Int()), sid, sessStart+rng.Int64N(ts-sessStart+1))
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	timeIt := func(name string, fn func() error) time.Duration {
		if err := fn(); err != nil {
			t.Fatal(err)
		}
		best := time.Duration(1 << 62)
		for range 3 {
			t0 := time.Now()
			if err := fn(); err != nil {
				t.Fatal(err)
			}
			best = min(best, time.Since(t0))
		}
		t.Logf("%-28s %8.2f ms (best of 3)", name, float64(best.Microseconds())/1000)
		return best
	}
	// A new engine each time, so its cache never serves.
	timeIt("Findings", func() error { _, err := f.engine(nil).Findings(ctx, Query{Now: testNow}); return err })
	timeIt("Habits 30 days", func() error {
		_, err := f.engine(nil).Habits(ctx, HabitQuery{From: end - 30*day, To: end})
		return err
	})
	habits90 := timeIt("Habits 90 days", func() error {
		_, err := f.engine(nil).Habits(ctx, HabitQuery{From: end - 90*day, To: end})
		return err
	})
	timeIt("Habits 90 days, one agent", func() error {
		_, err := f.engine(nil).Habits(ctx, HabitQuery{From: end - 90*day, To: end, Agent: "codex"})
		return err
	})
	t.Logf("requests %d, sessions 1000", requests)
	// Shared CI runners are slower than a developer machine and vary from run
	// to run, so the budget is enforced only off CI; the log has the numbers.
	if habits90 > time.Second && os.Getenv("CI") == "" {
		t.Errorf("90-day habits took %v", habits90)
	}
}
