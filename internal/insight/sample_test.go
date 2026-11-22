package insight

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/detect"
	"github.com/710leo/tokendot/internal/model"
)

func ids(rows []*sessionRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.id
	}
	return out
}

func TestWindows(t *testing.T) {
	cur, prev := windows(testNow, time.UTC)
	if cur.from != day(14, 0, 0) || cur.to != day(21, 0, 0) || prev.from != day(7, 0, 0) || prev.to != cur.from {
		t.Fatalf("cur %+v prev %+v", cur, prev)
	}
	// Across a daylight-saving change the boundaries stay on local midnight.
	ny, _ := time.LoadLocation("America/New_York")
	cur, prev = windows(time.Date(2026, 11, 3, 12, 0, 0, 0, ny), ny)
	if got := time.UnixMilli(prev.from).In(ny); got.Hour() != 0 || got.Day() != 21 {
		t.Fatalf("prev.from %v", got)
	}
	if cur.to-cur.from != 7*24*3600*1000+3600*1000 || prev.to-prev.from != 7*24*3600*1000 {
		t.Fatalf("lengths %d %d", cur.to-cur.from, prev.to-prev.from)
	}
}

func TestEligibility(t *testing.T) {
	f := newFixture(t)
	start := day(18, 10, 0)
	f.eligible("claude-code:ok", model.AgentClaudeCode, 0, start)
	f.eligible("codex:ok", model.AgentCodex, 0, start)

	// A subagent is not a session of its own, but its requests count.
	f.eligible("claude-code:sub-helps", model.AgentClaudeCode, 0, start)
	f.exec(`DELETE FROM requests WHERE id = 'claude-code:sub-helps-r2'`)
	f.session("claude-code:sub-helps/agent-1", model.AgentClaudeCode, "claude-code:sub-helps", 0, start, start+10, "/x")
	f.request("sub-r", "claude-code:sub-helps/agent-1", start+5, "subagent", "message", 0, "")

	f.eligible("claude-code:early", model.AgentClaudeCode, 0, day(13, 23, 59))
	f.eligible("claude-code:prevweek", model.AgentClaudeCode, 0, day(10, 9, 0))

	f.eligible("claude-code:automated", model.AgentClaudeCode, 0, start)
	for i := range 4 {
		f.request(fmt.Sprintf("auto-%d", i), "claude-code:automated", start+int64(i), "automation", "message", 0, "")
	}

	f.eligible("claude-code:oneturn", model.AgentClaudeCode, 0, start)
	f.exec(`UPDATE turns SET origin = 'automation' WHERE id = 'cc:t:claude-code:oneturn-u2'`)

	// Two requests plus an error and an unrecorded row are still too few.
	f.eligible("claude-code:fewreqs", model.AgentClaudeCode, 0, start)
	f.exec(`DELETE FROM requests WHERE id = 'claude-code:fewreqs-r2'`)
	f.request("few-err", "claude-code:fewreqs", start+9, "human", "message", 0, "rate_limit")
	f.request("few-unrec", "claude-code:fewreqs", start+9, "human", "unrecorded", 0, "")

	f.eligible("claude-code:nofile", model.AgentClaudeCode, 0, start)
	f.exec(`UPDATE sessions SET file_path = '/does/not/exist.jsonl' WHERE id = 'claude-code:nofile'`)

	e := newEngine(t, f, newFakeRunner(), nil)
	all := map[string]bool{model.AgentClaudeCode: true, model.AgentCodex: true}
	sp, err := e.sample(context.Background(), testNow, time.UTC, 30, all)
	if err != nil {
		t.Fatal(err)
	}
	got := ids(sp.picked)
	slices.Sort(got)
	want := []string{"claude-code:ok", "claude-code:sub-helps", "codex:ok"}
	if !slices.Equal(got, want) || sp.eligible != 3 {
		t.Fatalf("eligible %d: %v, want %v", sp.eligible, got, want)
	}

	// An agent without a command line contributes nothing.
	sp, _ = e.sample(context.Background(), testNow, time.UTC, 30, map[string]bool{model.AgentCodex: true})
	if got := ids(sp.picked); !slices.Equal(got, []string{"codex:ok"}) {
		t.Fatalf("codex only: %v", got)
	}

	// The previous week's session is eligible when its week is current.
	sp, _ = e.sample(context.Background(), testNow.AddDate(0, 0, -7), time.UTC, 30, all)
	if got := ids(sp.picked); !slices.Contains(got, "claude-code:prevweek") || !slices.Contains(got, "claude-code:early") {
		t.Fatalf("previous week: %v", got)
	}
}

func TestSignals(t *testing.T) {
	f := newFixture(t)
	start := day(18, 10, 0)
	for _, id := range []string{"quiet1", "quiet2", "quiet3", "intr", "comp", "err", "fail", "evid", "sub"} {
		f.eligible("claude-code:"+id, model.AgentClaudeCode, 0, start)
	}
	f.event("e1", "claude-code:intr", start+1, "interrupt")
	f.event("e2", "claude-code:comp", start+1, "compaction")
	f.event("e3", "claude-code:comp", start+2, "compaction")
	f.event("e4", "claude-code:comp", start+3, "compaction")
	f.request("err1", "claude-code:err", start+1, "human", "message", 0, "server_error")
	f.request("err2", "claude-code:err", start+2, "human", "message", 0, "server_error")
	f.tool("tf", "claude-code:fail", "", start+1, "exec", 0, 0)
	f.event("e5", "claude-code:intr", start+2, "mode_change") // not a signal
	// A subagent's failure counts for its parent.
	f.session("claude-code:sub/agent-1", model.AgentClaudeCode, "claude-code:sub", 0, start, start+10, "/x")
	f.tool("tf2", "claude-code:sub/agent-1", "", start+1, "exec", 0, 0)
	ff := &fakeFindings{res: detect.Result{Findings: []detect.Finding{
		{ID: detect.ToolFailureLoop, Hit: true, State: detect.StateNew, Evidence: []detect.Evidence{{SessionID: "claude-code:evid"}, {SessionID: "claude-code:evid"}}},
		// Ignored and not-hit findings do not mark their evidence.
		{ID: detect.CacheRebuild, Hit: true, State: detect.StateIgnored, Evidence: []detect.Evidence{{SessionID: "claude-code:quiet1"}}},
		{ID: detect.LongSessions, Hit: false, State: detect.StateAdopted, Evidence: []detect.Evidence{{SessionID: "claude-code:quiet2"}}},
	}}}
	e := newEngine(t, f, newFakeRunner(), ff)
	sp, err := e.sample(context.Background(), testNow, time.UTC, 12, map[string]bool{model.AgentClaudeCode: true})
	if err != nil {
		t.Fatal(err)
	}
	// Six signal sessions fill the signal half, strongest first; the rest
	// comes from the three quiet ones.
	got := ids(sp.picked)
	if len(got) != 9 || got[0] != "claude-code:comp" || got[1] != "claude-code:err" {
		t.Fatalf("picked %v", got)
	}
	half := got[:6]
	slices.Sort(half)
	want := []string{"claude-code:comp", "claude-code:err", "claude-code:evid", "claude-code:fail", "claude-code:intr", "claude-code:sub"}
	if !slices.Equal(half, want) {
		t.Fatalf("signal half %v, want %v", half, want)
	}
}

func cands(spec ...string) []candidate {
	// spec items are "id:project:signal"
	var out []candidate
	for _, s := range spec {
		var id string
		var p int64
		var sig int
		fmt.Sscanf(s, "%s %d %d", &id, &p, &sig)
		out = append(out, candidate{s: &sessionRow{id: id, projectID: p}, signal: sig})
	}
	return out
}

func TestPick(t *testing.T) {
	t.Run("signal half then random half", func(t *testing.T) {
		c := cands("s1 1 5", "s2 1 4", "s3 1 3", "s4 1 2", "q1 1 0", "q2 1 0", "q3 1 0", "q4 1 0")
		got := ids(pick(c, 4, 42))
		if !slices.Equal(got[:2], []string{"s1", "s2"}) {
			t.Fatalf("signal half %v", got)
		}
		// s3 and s4 are back in the pool for the random half.
		if len(got) != 4 || slices.Contains(got[2:], "s1") || slices.Contains(got[2:], "s2") {
			t.Fatalf("random half %v", got)
		}
	})

	t.Run("deterministic for a window, different across windows", func(t *testing.T) {
		var spec []string
		for i := range 40 {
			spec = append(spec, fmt.Sprintf("q%02d %d 0", i, i%3))
		}
		a := ids(pick(cands(spec...), 12, 1000))
		// Order of the input does not matter.
		rev := cands(spec...)
		slices.Reverse(rev)
		b := ids(pick(rev, 12, 1000))
		if !slices.Equal(a, b) {
			t.Fatalf("same window: %v vs %v", a, b)
		}
		differs := false
		for seed := uint64(1001); seed < 1010; seed++ {
			if !slices.Equal(a, ids(pick(cands(spec...), 12, seed))) {
				differs = true
			}
		}
		if !differs {
			t.Fatal("the seed changes nothing")
		}
	})

	t.Run("round robin across projects", func(t *testing.T) {
		c := cands("a1 1 9", "a2 1 8", "a3 1 7", "b1 2 1", "c1 3 1",
			"x1 1 0", "x2 1 0", "x3 1 0", "x4 1 0", "y1 2 0", "z1 3 0")
		got := ids(pick(c, 6, 7))
		if !slices.Equal(got[:3], []string{"a1", "b1", "c1"}) {
			t.Fatalf("signal half %v", got)
		}
		projects := map[byte]int{}
		for _, id := range got[3:] {
			projects[id[0]]++
		}
		// The random half also takes one per project in turn: y1 and z1
		// are the only sessions of their projects, so both are taken.
		if projects['y'] != 1 || projects['z'] != 1 {
			t.Fatalf("random half %v", got)
		}
	})

	t.Run("size 0 takes them all, signals first", func(t *testing.T) {
		got := ids(pick(cands("s1 1 5", "s2 2 4", "q1 1 0", "q2 2 0", "q3 1 0"), 0, 7))
		if len(got) != 5 || got[0] != "s1" || got[1] != "s2" {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("fewer eligible than the sample", func(t *testing.T) {
		got := ids(pick(cands("a 1 1", "b 2 0", "c 1 0"), 12, 1))
		slices.Sort(got)
		if !slices.Equal(got, []string{"a", "b", "c"}) {
			t.Fatalf("got %v", got)
		}
		if len(pick(nil, 12, 1)) != 0 {
			t.Fatal("empty")
		}
	})
}

func TestSampleSizeSetting(t *testing.T) {
	f := newFixture(t)
	for i := range 40 {
		f.eligible(fmt.Sprintf("claude-code:s%02d", i), model.AgentClaudeCode, 0, day(18, 10, 0))
	}
	e := newEngine(t, f, newFakeRunner(), nil)
	// Every eligible session by default; a number is clamped to 4..30.
	for v, want := range map[string]int{"": 40, "all": 40, "8": 8, "2": 4, "99": 30, "junk": 40} {
		f.store.set(settingSample, v)
		st, err := e.Status(context.Background(), "UTC")
		if err != nil || st.Estimate.Sampled != want || st.Estimate.Eligible != 40 {
			t.Fatalf("sample=%q: %+v %v", v, st.Estimate, err)
		}
	}
}
