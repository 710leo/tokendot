package detect

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
)

func scan(t *testing.T, f *fixture, q ScanQuery) (Scan, map[string]Signal) {
	t.Helper()
	q.Now, q.TZ = testNow, "UTC"
	if q.From == 0 {
		q.From, q.To = at("2026-10-01 00:00"), testNow
	}
	s, err := f.engine(nil).Scan(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]Signal{}
	for _, x := range s.Signals {
		by[x.ID] = x
	}
	if len(s.Signals)+len(s.Clear) != len(scanList) {
		t.Errorf("%d signals and %d clear, want %d together", len(s.Signals), len(s.Clear), len(scanList))
	}
	return s, by
}

func (f *fixture) projectID(name string) int64 {
	f.t.Helper()
	var id int64
	if err := f.db.QueryRow(`SELECT id FROM projects WHERE name = ?`, name).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func TestScanRework(t *testing.T) {
	f := newFixture(t)
	from := at("2026-10-20 10:00") // outside the weeks of the findings page
	f.session(S{ID: "claude-code:a", Project: "a", Started: from})
	f.session(S{ID: "claude-code:a:sub", Parent: "claude-code:a", Project: "a", Started: from})
	f.session(S{ID: "codex:b", Agent: "codex", Project: "b", Started: from})
	for i, x := range []struct {
		edit, stopped bool
	}{{}, {edit: true}, {edit: true}, {stopped: true}, {edit: true, stopped: true}} {
		id, ts := "a"+string(rune('0'+i)), from+int64(i)*10*minute
		f.turn(T{ID: id, S: "claude-code:a", TS: ts, Stopped: x.stopped})
		f.req(R{S: "claude-code:a", Turn: id, TS: ts + 1000, Cost: usd(1)})
		if x.edit {
			f.tool(C{S: "claude-code:a", Turn: id, TS: ts + 2000, Kind: "edit"})
		}
	}
	// Turn 3 started a subagent, whose cost is the turn's too.
	f.req(R{S: "claude-code:a:sub", TS: from + 22*minute, Origin: "subagent", Cost: usd(10)})
	// An edit that failed is no correction, and neither is a script's.
	f.turn(T{ID: "b0", S: "codex:b", TS: from})
	f.turn(T{ID: "b1", S: "codex:b", TS: from + minute})
	f.turn(T{ID: "b2", S: "codex:b", TS: from + 2*minute, Origin: "automation"})
	f.req(R{S: "codex:b", Turn: "b0", TS: from + 1})
	f.tool(C{S: "codex:b", Turn: "b0", TS: from + 1, Kind: "exec", Lines: 3})
	f.tool(C{S: "codex:b", Turn: "b1", TS: from + minute + 1, Kind: "edit", Fail: true})
	f.tool(C{S: "codex:b", Turn: "b2", TS: from + 2*minute + 1, Kind: "edit"})

	s, by := scan(t, f, ScanQuery{})
	if s.Sessions != 2 {
		t.Errorf("sessions = %d", s.Sessions)
	}
	x := by[CorrectionTurns]
	if x.Value == nil || *x.Value != 2 || x.Impact != (Impact{Kind: ImpactUpperBound, High: 12}) {
		t.Errorf("corrections = %+v", x)
	}
	checkEvidence(t, x.Evidence, ev{"claude-code:a", 3, 11}, ev{"claude-code:a", 5, 1})
	if want := []ProjectCount{{f.projectID("a"), "a", 2, 12}}; !slices.Equal(x.Projects, want) {
		t.Errorf("projects = %+v", x.Projects)
	}
	x = by[InterruptedTurns]
	if x.Value == nil || *x.Value != 2 || x.Impact.High != 2 {
		t.Errorf("stopped = %+v", x)
	}

	// The change in Codex's script counts as an edit that nothing checked.
	_, by = scan(t, f, ScanQuery{ProjectID: f.projectID("b")})
	if x := by[UnverifiedEdits]; x.Value == nil || *x.Value != 100 || len(x.Evidence) != 1 || x.Evidence[0].SessionID != "codex:b" {
		t.Errorf("unverified = %+v", x)
	}
}

func TestScanFilters(t *testing.T) {
	f := newFixture(t)
	from := at("2026-11-01 10:00")
	for _, p := range []string{"a", "b"} {
		agent := map[string]string{"a": "claude-code", "b": "codex"}[p]
		sid := agent + ":" + p
		f.session(S{ID: sid, Agent: agent, Project: p, Started: from})
		f.turn(T{ID: p, S: sid, TS: from})
		f.req(R{S: sid, Turn: p, TS: from + 1000, In: 1000, Cost: usd(6)})
		f.req(R{S: sid, Turn: p, TS: from + 2000, Kind: "advisor", In: 1000, Cost: usd(4)})
	}
	for _, c := range []struct {
		q        ScanQuery
		sessions int64
		usd      float64
		projects int
	}{
		{ScanQuery{}, 2, 8, 2},
		{ScanQuery{ProjectID: f.projectID("a")}, 1, 4, 1},
		{ScanQuery{Agent: "codex"}, 1, 4, 1},
		{ScanQuery{Agent: "codex", ProjectID: f.projectID("a")}, 0, 0, 0},
		{ScanQuery{From: from + 1500, To: testNow}, 0, 8, 2},
		{ScanQuery{From: from, To: from + 1500}, 2, 0, 0},
	} {
		s, by := scan(t, f, c.q)
		if x := by[AdvisorCost]; s.Sessions != c.sessions || x.Params["cost"] != c.usd || len(x.Projects) != c.projects {
			t.Errorf("%+v: %d sessions, %+v", c.q, s.Sessions, x)
		}
	}
	for _, q := range []ScanQuery{{From: 5, To: 5}, {From: 1, To: testNow}, {To: testNow}} {
		q.Now = testNow
		if _, err := f.engine(nil).Scan(context.Background(), q); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%d to %d: %v", q.From, q.To, err)
		}
	}
}

// Over the week the findings page shows, both must say the same.
func TestScanAgreesWithFindings(t *testing.T) {
	f := newFixture(t)
	from := at("2026-11-13 10:00")
	f.session(S{ID: "claude-code:a", Project: "a", Started: from})
	for i := range 40 {
		id := f.id("t")
		ts := from + int64(i)*2*minute
		f.turn(T{ID: id, S: "claude-code:a", TS: ts, Chars: 100})
		f.req(R{S: "claude-code:a", Turn: id, TS: ts + 1000, In: 60_000, CW: 60_000, Out: 100, Cost: usd(1)})
		f.tool(C{S: "claude-code:a", Turn: id, TS: ts + 2000, Kind: []string{"read", "edit"}[i%2], Hash: "h", Fail: i%4 == 0})
	}
	grid := f.windows(testNow)
	page := grid[len(grid)-1]
	_, by := scan(t, f, ScanQuery{From: page.from, To: page.to})
	found := 0
	for _, d := range detectorList {
		want, x := page.det[d.id], by[d.id]
		if x.ID == "" {
			continue
		}
		found++
		if fmtPtr(x.Value) != fmtPtr(want.metric) || x.Impact != want.impact || !reflect.DeepEqual(x.Evidence, want.evidence) {
			t.Errorf("%s: the scan says %s %+v, the page %s %+v", d.id, fmtPtr(x.Value), x.Impact, fmtPtr(want.metric), want.impact)
		}
	}
	if found == 0 {
		t.Error("the scan found nothing")
	}
}

func TestAdopt(t *testing.T) {
	f := newFixture(t)
	from := at("2026-11-13 10:00")
	f.session(S{ID: "claude-code:a", Project: "a", Started: from})
	f.req(R{S: "claude-code:a", TS: from + 1000, In: 1000, Cost: usd(6)})
	f.req(R{S: "claude-code:a", TS: from + 2000, Kind: "advisor", In: 1000, Cost: usd(4)})
	states := &fakeStates{}
	e := f.engine(states)
	ctx, q := context.Background(), Query{Now: testNow, TZ: "UTC"}

	res, err := e.Adopt(ctx, AdvisorCost, q)
	if err != nil {
		t.Fatal(err)
	}
	if x, ok := stateOf(res, AdvisorCost); !ok || x.State != StateAdopted || x.AdoptedAt != testNow {
		t.Errorf("adopted = %+v", x)
	}
	s, err := e.Scan(ctx, ScanQuery{Query: q, From: from, To: testNow})
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(s.Signals, func(x Signal) bool { return x.ID == AdvisorCost }); i < 0 || s.Signals[i].State != StateAdopted || len(s.Signals[i].Weeks) != 4 {
		t.Errorf("the scan does not show the decision: %+v", s.Signals)
	}
	if _, err := e.Adopt(ctx, "nope", q); !errors.Is(err, ErrBadRequest) {
		t.Errorf("unknown finding: %v", err)
	}
	// What the user said about a finding stays.
	for _, state := range []string{StateAdopted, StateIgnored} {
		if _, err := e.SetState(ctx, AdvisorCost, state, "", q); err != nil {
			t.Fatal(err)
		}
		sets := states.sets
		if _, err := e.Adopt(ctx, AdvisorCost, q); !errors.Is(err, ErrDecided) || states.sets != sets {
			t.Errorf("already %s: %v", state, err)
		}
	}
}
