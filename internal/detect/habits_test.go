package detect

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestHabitWindows(t *testing.T) {
	to := at("2026-11-19 00:00")
	got := habitWindows(to-30*day, to, time.UTC)
	want := []window{
		{at("2026-10-22 00:00"), at("2026-10-29 00:00")},
		{at("2026-10-29 00:00"), at("2026-11-05 00:00")},
		{at("2026-11-05 00:00"), at("2026-11-12 00:00")},
		{at("2026-11-12 00:00"), to},
	}
	if !slices.Equal(got, want) {
		t.Errorf("30 days = %v, want %v", got, want)
	}
	if got := habitWindows(to-10*day, to, time.UTC); !slices.Equal(got, []window{{to - 10*day, to}}) {
		t.Errorf("10 days = %v", got)
	}
	if got := habitWindows(to-14*day, to, time.UTC); len(got) != 2 || got[0].from != to-14*day {
		t.Errorf("14 days = %v", got)
	}
	if got := habitWindows(to-14*day+1, to, time.UTC); !slices.Equal(got, []window{{to - 14*day + 1, to}}) {
		t.Errorf("14 days less a millisecond = %v", got)
	}
	// An end that is not midnight steps back by calendar days from it.
	odd := at("2026-11-18 15:30")
	if got := habitWindows(odd-21*day, odd, time.UTC); len(got) != 3 || got[0].from != odd-21*day || got[2].to != odd {
		t.Errorf("21 days to 15:30 = %v", got)
	}

	// Ending at tomorrow's local midnight, the windows are the findings
	// page's, daylight-saving change included.
	for _, loc := range []*time.Location{time.UTC, mustLoad(t, "America/New_York")} {
		grid := gridWindows(testNow, loc)
		if got := habitWindows(grid[0].from, grid[3].to, loc); !slices.Equal(got, grid) {
			t.Errorf("%s: habit windows %v, grid %v", loc, got, grid)
		}
	}
}

func mustLoad(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// habitData fills the four grid windows as of testNow with edits, openers,
// compactions and long sessions, every detector hit in the current window.
func habitData(f *fixture) {
	f.t.Helper()
	for i, w := range gridWindows(testNow, time.UTC) {
		edits, verified := []int{2, 3, 4, 6}[i], []int{1, 2, 1, 1}[i]
		for k := range edits {
			sid := fmt.Sprintf("e%d-%d", i, k)
			start := w.from + int64(k)*60*minute + 60*minute
			f.session(S{ID: sid, Started: start, Project: "alpha"})
			f.req(R{S: sid, TS: start})
			f.tool(C{S: sid, Kind: "edit", TS: start + minute})
			if k < verified {
				f.tool(C{S: sid, Kind: "exec", Verify: true, TS: start + 2*minute})
			}
			if k < []int{0, 1, 1, 2}[i] {
				f.compaction(sid, start+3*minute)
				f.compaction(sid, start+4*minute)
			}
		}
		openers, anchored := []int{3, 4, 5, 10}[i], []int{3, 2, 1, 5}[i]
		for k := range openers {
			sid := fmt.Sprintf("o%d-%d", i, k)
			start := w.from + int64(k)*60*minute + 30*minute
			f.session(S{ID: sid, Agent: "codex", Started: start})
			flags := 0
			if k < anchored {
				flags = 1
			}
			f.turn(T{ID: sid + "-t", S: sid, TS: start, Chars: 50, Flags: flags})
		}
		if i >= 2 {
			sid := fmt.Sprintf("long%d", i)
			f.session(S{ID: sid, Started: w.from + 2*day})
			f.reqs(sid, w.from+2*day, 300+10*i)
		}
	}
}

// TestHabitsMatchFindings is the acceptance check of §16.12: without a filter
// and ending where the findings page's current window ends, the habit windows
// hold the findings page's numbers.
func TestHabitsMatchFindings(t *testing.T) {
	f := newFixture(t)
	habitData(f)
	ctx := context.Background()
	res, err := f.engine(nil).Findings(ctx, Query{Now: testNow})
	if err != nil {
		t.Fatal(err)
	}
	h, err := f.engine(nil).Habits(ctx, HabitQuery{From: res.To - 28*day, To: res.To})
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Windows) != 4 {
		t.Fatalf("windows = %+v", h.Windows)
	}
	last := h.Windows[3]
	if last.From != res.From || last.To != res.To {
		t.Errorf("latest window [%d, %d), findings [%d, %d)", last.From, last.To, res.From, res.To)
	}
	metric := map[string]func(HabitWindow) *float64{
		UnverifiedEdits:     func(w HabitWindow) *float64 { return w.UnverifiedShare },
		OpenerWithoutAnchor: func(w HabitWindow) *float64 { return w.UnanchoredShare },
		ContextPressure:     func(w HabitWindow) *float64 { return num(float64(w.PressureSessions)) },
		LongSessions:        func(w HabitWindow) *float64 { return num(float64(w.LongSessions)) },
	}
	for id, m := range metric {
		fd, ok := stateOf(res, id)
		if !ok {
			t.Fatalf("%s not hit by the fixture", id)
		}
		var got []*float64
		for _, w := range h.Windows {
			got = append(got, m(w))
		}
		for i := range got {
			if (got[i] == nil) != (fd.Metric.Values[i] == nil) || (got[i] != nil && !near(*got[i], *fd.Metric.Values[i])) {
				t.Errorf("%s window %d: habits %s, findings %s", id, i, fmtPtr(got[i]), fmtPtr(fd.Metric.Values[i]))
			}
		}
	}
	params := func(id string) map[string]float64 {
		fd, _ := stateOf(res, id)
		return fd.Params
	}
	checkParams(t, params(UnverifiedEdits), map[string]float64{
		"total": float64(last.EditSessions), "count": float64(last.UnverifiedEdits), "share": val(last.UnverifiedShare)})
	checkParams(t, params(OpenerWithoutAnchor), map[string]float64{
		"total": float64(last.Openers), "count": float64(last.Unanchored), "share": val(last.UnanchoredShare)})
	checkParams(t, params(ContextPressure), map[string]float64{"count": float64(last.PressureSessions)})
	checkParams(t, params(LongSessions), map[string]float64{"count": float64(last.LongSessions), "threshold": float64(last.LongThreshold)})

	// The older windows' numbers match too, threshold included.
	for i, w := range f.windows(testNow) {
		hw := h.Windows[i]
		checkParams(t, w.det[UnverifiedEdits].params, map[string]float64{
			"total": float64(hw.EditSessions), "count": float64(hw.UnverifiedEdits), "share": val(hw.UnverifiedShare)})
		checkParams(t, w.det[OpenerWithoutAnchor].params, map[string]float64{
			"total": float64(hw.Openers), "count": float64(hw.Unanchored), "share": val(hw.UnanchoredShare)})
		checkParams(t, w.det[LongSessions].params, map[string]float64{"count": float64(hw.LongSessions), "threshold": float64(hw.LongThreshold)})
	}
	// The fixture's own numbers, so the comparison is not of two empty sets.
	want := HabitWindow{From: res.From, To: res.To, EditSessions: 6, UnverifiedEdits: 5, Openers: 10, Unanchored: 5,
		Sessions: 6 + 10 + 1, PressureSessions: 2, LongSessions: 1, LongThreshold: 320}
	got := last
	got.UnverifiedShare, got.UnanchoredShare = nil, nil
	if got != want || val(last.UnverifiedShare) != 5*100.0/6 || val(last.UnanchoredShare) != 50 {
		t.Errorf("latest window = %+v, want %+v", last, want)
	}
	if h.Windows[0].UnverifiedShare == nil || *h.Windows[0].UnverifiedShare != 50 || h.Windows[0].LongThreshold != 300 {
		t.Errorf("oldest window = %+v", h.Windows[0])
	}
}

func TestHabitsEmptyShares(t *testing.T) {
	f := newFixture(t)
	h, err := f.engine(nil).Habits(context.Background(), HabitQuery{From: testNow - 3*day, To: testNow})
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Windows) != 1 {
		t.Fatalf("windows = %+v", h.Windows)
	}
	w := h.Windows[0]
	if w.From != testNow-3*day || w.To != testNow || w.UnverifiedShare != nil || w.UnanchoredShare != nil || w.LongThreshold != 300 {
		t.Errorf("empty window = %+v", w)
	}
}

func TestHabitsFilter(t *testing.T) {
	f := newFixture(t)
	from := at("2026-11-12 00:00")
	start := from + day
	f.session(S{ID: "a1", Agent: "claude-code", Started: start, Project: "alpha"})
	// The subagent's project is another; it follows its top-level session.
	f.session(S{ID: "a1/sub", Agent: "claude-code", Parent: "a1", Started: start + hourMS(1), Project: "beta"})
	f.session(S{ID: "b1", Agent: "codex", Started: start, Project: "beta"})
	f.session(S{ID: "a2", Agent: "claude-code", Started: start, Project: "beta"})
	// Requests: a1 300 + 100 in its subagent, b1 1000, a2 10.
	f.reqs("a1", start, 300)
	f.reqs("a1/sub", start+hourMS(1), 100)
	f.reqs("b1", start, 1000)
	f.reqs("a2", start, 10)
	// Edits: a1 and a2 unverified, b1 verified.
	for _, sid := range []string{"a1", "b1", "a2"} {
		f.tool(C{S: sid, Kind: "edit", TS: start + minute})
	}
	f.tool(C{S: "b1", Kind: "exec", Verify: true, TS: start + 2*minute})
	// Compactions: twice in a1's subagent and twice in b1.
	for _, sid := range []string{"a1/sub", "b1"} {
		f.compaction(sid, start+hourMS(2))
		f.compaction(sid, start+hourMS(3))
	}
	// Openers: a1's has no anchor.
	f.turn(T{ID: "a1-t", S: "a1", TS: start, Chars: 50})
	f.turn(T{ID: "b1-t", S: "b1", TS: start, Chars: 50, Flags: 2})
	f.turn(T{ID: "a2-t", S: "a2", TS: start, Chars: 50, Flags: 4})

	projects := map[string]int64{}
	for _, name := range []string{"alpha", "beta"} {
		var id int64
		if err := f.db.QueryRow(`SELECT id FROM projects WHERE name = ?`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		projects[name] = id
	}
	type want struct {
		edits, unverified, openers, unanchored, sessions, pressure, long, threshold int64
	}
	for _, c := range []struct {
		agent   string
		project string
		want    want
	}{
		// All: the 95th percentile of {400, 1000, 10} is 1000.
		{"", "", want{3, 2, 3, 1, 3, 2, 1, 1000}},
		// Claude Code: of {400, 10} it is 400, which a1 reaches.
		{"claude-code", "", want{2, 2, 2, 1, 2, 1, 1, 400}},
		{"codex", "", want{1, 0, 1, 0, 1, 1, 1, 1000}},
		// alpha holds a1 with its subagent, beta does not.
		{"", "alpha", want{1, 1, 1, 1, 1, 1, 1, 400}},
		{"", "beta", want{2, 1, 2, 0, 2, 1, 1, 1000}},
		{"claude-code", "beta", want{1, 1, 1, 0, 1, 0, 0, 300}},
	} {
		h, err := f.engine(nil).Habits(context.Background(), HabitQuery{From: from, To: from + 7*day, Agent: c.agent, ProjectID: projects[c.project]})
		if err != nil {
			t.Fatal(err)
		}
		if len(h.Windows) != 1 {
			t.Fatalf("windows = %+v", h.Windows)
		}
		w := h.Windows[0]
		got := want{w.EditSessions, w.UnverifiedEdits, w.Openers, w.Unanchored, w.Sessions, w.PressureSessions, w.LongSessions, w.LongThreshold}
		if got != c.want {
			t.Errorf("agent %q project %q: %+v, want %+v", c.agent, c.project, got, c.want)
		}
	}
}

func hourMS(n int64) int64 { return n * 60 * minute }

func TestHabitsBadRequest(t *testing.T) {
	e := newFixture(t).engine(nil)
	for _, q := range []HabitQuery{
		{},
		{From: testNow, To: testNow},
		{From: testNow, To: testNow - 1},
		{From: testNow - day, To: testNow, TZ: "Nowhere/City"},
		{From: 1, To: testNow}, // thousands of windows
	} {
		if _, err := e.Habits(context.Background(), q); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%+v: err = %v, want ErrBadRequest", q, err)
		}
	}
}
