package detect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// synthWindows builds four grid windows as of testNow in UTC with every
// detector at metric 0, not hit; set adjusts them.
func synthWindows(set func(i int, id string, r *detResult)) []*windowResult {
	var out []*windowResult
	for i, w := range gridWindows(testNow, time.UTC) {
		wr := &windowResult{from: w.from, to: w.to, det: map[string]*detResult{}, good: []Good{}}
		for _, d := range detectorList {
			r := newResult()
			r.metric = num(0)
			if set != nil {
				set(i, d.id, r)
			}
			wr.det[d.id] = r
		}
		out = append(out, wr)
	}
	return out
}

func stateOf(res Result, id string) (Finding, bool) {
	for _, f := range res.Findings {
		if f.ID == id {
			return f, true
		}
	}
	return Finding{}, false
}

const day = 24 * 60 * minute

func TestStateTable(t *testing.T) {
	cases := []struct {
		name     string
		decision *State
		current  *float64 // metric of the current window
		hit      bool
		want     string // "" means not returned
	}{
		{"no decision, hit", nil, num(3), true, StateNew},
		{"no decision, not hit", nil, num(2), false, ""},
		{"ignored, not hit", &State{State: StateIgnored, Reason: "noise"}, num(0), false, StateIgnored},
		{"ignored, hit", &State{State: StateIgnored}, num(9), true, StateIgnored},
		{"adopted 6 days 23 hours ago", &State{State: StateAdopted, AdoptedAt: testNow - 7*day + 60*minute, Baseline: num(10)}, num(0), false, StateAdopted},
		{"adopted 7 days ago, exactly 80%", &State{State: StateAdopted, AdoptedAt: testNow - 7*day, Baseline: num(10)}, num(8), true, StateImproved},
		{"adopted 7 days ago, just over 80%", &State{State: StateAdopted, AdoptedAt: testNow - 7*day, Baseline: num(10)}, num(8.0001), true, StateNotImproved},
		{"baseline 0, still 0", &State{State: StateAdopted, AdoptedAt: testNow - 8*day, Baseline: num(0)}, num(0), false, StateImproved},
		{"baseline 0, now 1", &State{State: StateAdopted, AdoptedAt: testNow - 8*day, Baseline: num(0)}, num(1), false, StateNotImproved},
		{"nothing to measure now", &State{State: StateAdopted, AdoptedAt: testNow - 8*day, Baseline: num(5)}, nil, false, StateNotImproved},
		{"nothing measured at adoption", &State{State: StateAdopted, AdoptedAt: testNow - 8*day}, num(0), false, StateNotImproved},
		{"unknown stored state", &State{State: "bogus"}, num(3), true, StateNew},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ws := synthWindows(func(i int, id string, r *detResult) {
				if i == 3 && id == CacheRebuild {
					r.metric, r.hit = c.current, c.hit
				}
			})
			var stored []State
			if c.decision != nil {
				s := *c.decision
				s.Detector = CacheRebuild
				stored = append(stored, s)
			}
			res := assemble(ws, stored, testNow, time.UTC)
			f, ok := stateOf(res, CacheRebuild)
			if c.want == "" {
				if ok {
					t.Fatalf("returned as %s", f.State)
				}
				return
			}
			if !ok || f.State != c.want {
				t.Fatalf("state = %q (returned %v), want %q", f.State, ok, c.want)
			}
			if c.decision != nil && c.decision.State == StateAdopted {
				if f.AdoptedAt != c.decision.AdoptedAt || fmtPtr(f.Baseline) != fmtPtr(c.decision.Baseline) {
					t.Errorf("adopted_at %d baseline %v not echoed", f.AdoptedAt, fmtPtr(f.Baseline))
				}
			}
			if c.decision != nil && c.decision.State == StateIgnored && f.Reason != c.decision.Reason {
				t.Errorf("reason = %q", f.Reason)
			}
		})
	}
}

// The recheck uses the latest grid window lying wholly after the adoption,
// not the window the adoption fell in.
func TestLatestFullWindowAfterAdoption(t *testing.T) {
	adopted := at("2026-11-08 12:00") // inside window 2, [Nov 5, Nov 12)
	ws := synthWindows(func(i int, id string, r *detResult) {
		if id == CacheRebuild {
			r.metric = num([]float64{9, 9, 1, 10}[i])
		}
	})
	stored := []State{{Detector: CacheRebuild, State: StateAdopted, AdoptedAt: adopted, Baseline: num(5)}}
	f, _ := stateOf(assemble(ws, stored, testNow, time.UTC), CacheRebuild)
	if f.State != StateNotImproved {
		t.Errorf("state = %s, want not_improved from the current window (10 > 4)", f.State)
	}
	// Seven days to the minute after adopting at 10:00, with now at 10:00:
	// the current window started at midnight six days ago and qualifies.
	now := at("2026-11-18 10:00")
	stored[0].AdoptedAt = now - 7*day
	ws = synthWindows(func(i int, id string, r *detResult) {
		if id == CacheRebuild {
			r.metric = num([]float64{9, 9, 9, 4}[i])
		}
	})
	if f, _ := stateOf(assemble(ws, stored, now, time.UTC), CacheRebuild); f.State != StateImproved {
		t.Errorf("state = %s, want improved", f.State)
	}
}

func TestOrdering(t *testing.T) {
	ws := synthWindows(func(i int, id string, r *detResult) {
		if i != 3 {
			return
		}
		switch id {
		case CacheRebuild:
			r.hit, r.impact = true, Impact{Kind: ImpactConfirmed, USD: 3}
		case PremiumReadonly:
			r.hit, r.impact = true, Impact{Kind: ImpactEstimated, Low: 2, High: 5}
		case RateLimited, LargeCommandOutput:
			r.hit = true
		case ContextPressure:
			r.metric = num(0)
		case LongSessions:
			r.metric = num(7)
		}
	})
	old := testNow - 10*day
	stored := []State{
		{Detector: ToolFailureLoop, State: StateAdopted, AdoptedAt: testNow - day, Baseline: num(1)},
		{Detector: LongSessions, State: StateAdopted, AdoptedAt: old, Baseline: num(1)},
		{Detector: ContextPressure, State: StateAdopted, AdoptedAt: old, Baseline: num(1)},
		{Detector: UnverifiedEdits, State: StateIgnored},
		{Detector: AdvisorCost, State: StateIgnored},
	}
	res := assemble(ws, stored, testNow, time.UTC)
	var got []string
	for _, f := range res.Findings {
		got = append(got, f.ID+":"+f.State)
	}
	want := []string{
		"premium_readonly:new", "cache_rebuild:new", "large_command_output:new", "rate_limited:new",
		"tool_failure_loop:adopted", "long_sessions:not_improved", "context_pressure:improved",
		"advisor_cost:ignored", "unverified_edits:ignored",
	}
	if !slices.Equal(got, want) {
		t.Errorf("order:\n got %v\nwant %v", got, want)
	}
}

func TestGoodOrder(t *testing.T) {
	f := newFixture(t)
	// All four good patterns at once.
	for i := range 5 {
		id := "s" + string(rune('a'+i))
		ts := at("2026-11-14 08:00") + int64(i)*3*60*minute
		f.editSession(id, ts, 1, true)
		f.reqs(id, ts+minute, 100)
		f.turn(T{ID: id + "-t", S: id, TS: ts, Chars: 40, Flags: 1})
		for j := range 40 {
			f.tool(C{S: id, TS: ts + 2*minute + int64(j)*1000})
		}
	}
	for i := range 5 {
		id := "o" + string(rune('a'+i))
		f.session(S{ID: id, Started: at("2026-11-16 08:00")})
		f.turn(T{ID: id + "-t", S: id, TS: at("2026-11-16 08:00") + int64(i)*minute, Chars: 40, Flags: 2})
	}
	res, err := f.engine(nil).Findings(context.Background(), Query{Now: testNow})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, g := range res.Good {
		got = append(got, g.ID)
	}
	want := []string{GoodVerifiedEdits, GoodAnchoredOpens, GoodNoFailureLoop, GoodNoRebuilds}
	if !slices.Equal(got, want) {
		t.Errorf("good = %v, want %v", got, want)
	}
}

// rebuild adds one cache rebuild at ts to session s.
func (f *fixture) rebuild(s string, ts int64) {
	f.t.Helper()
	f.req(R{S: s, TS: ts - 61*minute})
	f.req(R{S: s, TS: ts, CW: 100_000})
}

func TestSetState(t *testing.T) {
	f := newFixture(t)
	f.session(S{ID: "s", Started: at("2026-11-01 00:00")})
	f.rebuild("s", at("2026-11-11 11:00")) // more than 7 days before now
	f.rebuild("s", at("2026-11-11 13:00")) // inside the 7 days before now, previous grid window
	f.rebuild("s", at("2026-11-15 10:00"))
	f.rebuild("s", at("2026-11-18 14:00")) // after now: in the current window, not in the baseline
	states := &fakeStates{}
	e := f.engine(states)
	ctx := context.Background()
	q := Query{Now: testNow}

	res, err := e.SetState(ctx, CacheRebuild, StateAdopted, "ignored reason", q)
	if err != nil {
		t.Fatal(err)
	}
	st := states.rows[CacheRebuild]
	if st.State != StateAdopted || st.AdoptedAt != testNow || st.UpdatedAt != testNow || fmtPtr(st.Baseline) != "2" || st.Reason != "" {
		t.Errorf("stored %+v baseline %v, want adopted at now with baseline 2", st, fmtPtr(st.Baseline))
	}
	fd, ok := stateOf(res, CacheRebuild)
	if !ok || fd.State != StateAdopted || fd.Hit || fmtPtr(fd.Baseline) != "2" || fd.AdoptedAt != testNow {
		t.Errorf("finding = %+v", fd)
	}
	checkMetrics(t, fd.Metric.Values, 0, 0, 2, 2)

	res, err = e.SetState(ctx, CacheRebuild, StateIgnored, "not now", q)
	if err != nil {
		t.Fatal(err)
	}
	if st := states.rows[CacheRebuild]; st.State != StateIgnored || st.Reason != "not now" || st.AdoptedAt != 0 || st.Baseline != nil {
		t.Errorf("stored %+v", st)
	}
	if fd, _ := stateOf(res, CacheRebuild); fd.State != StateIgnored || fd.Reason != "not now" || fd.Baseline != nil {
		t.Errorf("finding = %+v", fd)
	}

	res, err = e.SetState(ctx, CacheRebuild, StateNew, "", q)
	if err != nil {
		t.Fatal(err)
	}
	if len(states.rows) != 0 {
		t.Errorf("rows = %v, want deleted", states.rows)
	}
	if _, ok := stateOf(res, CacheRebuild); ok {
		t.Error("returned without a decision and below the threshold")
	}

	sets := states.sets
	for _, bad := range []struct{ id, state, tz string }{
		{"nope", StateIgnored, ""},
		{GoodVerifiedEdits, StateIgnored, ""},
		{CacheRebuild, StateImproved, ""},
		{CacheRebuild, "", ""},
		{CacheRebuild, StateIgnored, "Mars/Olympus"},
	} {
		_, err := e.SetState(ctx, bad.id, bad.state, "", Query{Now: testNow, TZ: bad.tz})
		if !errors.Is(err, ErrBadRequest) {
			t.Errorf("SetState(%q, %q, tz %q) = %v, want ErrBadRequest", bad.id, bad.state, bad.tz, err)
		}
	}
	if states.sets != sets {
		t.Error("a bad request was stored")
	}
	if _, err := e.Findings(ctx, Query{Now: testNow, TZ: "Mars/Olympus"}); !errors.Is(err, ErrBadRequest) {
		t.Errorf("Findings with a bad zone = %v", err)
	}
}

// Adopting through SetState and rechecking a week later uses the baseline
// stored then and the current window now.
func TestAdoptThenRecheck(t *testing.T) {
	f := newFixture(t)
	f.session(S{ID: "s", Started: at("2026-10-20 00:00")})
	for _, ts := range []string{"2026-11-02 08:00", "2026-11-03 08:00", "2026-11-04 08:00", "2026-11-06 08:00", "2026-11-07 08:00"} {
		f.rebuild("s", at(ts))
	}
	f.rebuild("s", at("2026-11-14 08:00"))
	states := &fakeStates{}
	e := f.engine(states)
	ctx := context.Background()
	adopted := at("2026-11-08 12:00")
	if _, err := e.SetState(ctx, CacheRebuild, StateAdopted, "", Query{Now: adopted}); err != nil {
		t.Fatal(err)
	}
	if b := states.rows[CacheRebuild].Baseline; fmtPtr(b) != "5" {
		t.Fatalf("baseline = %v, want 5", fmtPtr(b))
	}
	res, err := e.Findings(ctx, Query{Now: testNow})
	if err != nil {
		t.Fatal(err)
	}
	if fd, _ := stateOf(res, CacheRebuild); fd.State != StateImproved {
		t.Errorf("state = %s, want improved (1 <= 4)", fd.State)
	}
}

func TestCache(t *testing.T) {
	f := newFixture(t)
	f.session(S{ID: "s", Started: at("2026-11-01 00:00")})
	f.rebuild("s", at("2026-11-13 10:00"))
	states := &fakeStates{}
	e := f.engine(states)
	clock := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	e.clock = func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
	advance := func(d time.Duration) { mu.Lock(); clock = clock.Add(d); mu.Unlock() }
	ctx := context.Background()
	q := Query{Now: testNow}

	if _, err := e.Findings(ctx, q); err != nil {
		t.Fatal(err)
	}
	n := e.queries.Load()
	if n == 0 {
		t.Fatal("no queries counted")
	}
	// Later the same day the window end is the same, so the cache serves.
	f.rebuild("s", at("2026-11-14 10:00"))
	f.rebuild("s", at("2026-11-15 10:00"))
	advance(59 * time.Second)
	res, err := e.Findings(ctx, Query{Now: testNow + 59000})
	if err != nil {
		t.Fatal(err)
	}
	if e.queries.Load() != n {
		t.Errorf("queries %d -> %d within 60 s", n, e.queries.Load())
	}
	if _, ok := stateOf(res, CacheRebuild); ok {
		t.Error("new data visible from the cache")
	}

	// A decision shows up at once although the windows come from the cache.
	res, err = e.SetState(ctx, CacheRebuild, StateIgnored, "", q)
	if err != nil {
		t.Fatal(err)
	}
	if fd, ok := stateOf(res, CacheRebuild); !ok || fd.State != StateIgnored {
		t.Errorf("state after SetState = %+v", fd)
	}
	if e.queries.Load() != n {
		t.Errorf("ignoring queried the database")
	}

	// A different zone is a different key.
	if _, err := e.Findings(ctx, Query{Now: testNow, TZ: "Asia/Tokyo"}); err != nil {
		t.Fatal(err)
	}
	if e.queries.Load() == n {
		t.Error("another zone served from the cache")
	}
	n = e.queries.Load()

	advance(2 * time.Second)
	res, err = e.Findings(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if e.queries.Load() == n {
		t.Error("expired entry served")
	}
	if fd, _ := stateOf(res, CacheRebuild); !fd.Hit {
		t.Error("new data not visible after expiry")
	}

	// Concurrent use, including expiry, under -race.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				advance(31 * time.Second)
			}
			res, err := e.Findings(ctx, q)
			if err != nil {
				t.Error(err)
				return
			}
			// Mutating a result must not reach the cache.
			for _, fd := range res.Findings {
				fd.Params["count"] = -1
				if len(fd.Evidence) > 0 {
					fd.Evidence[0].Value = -1
				}
			}
		}()
	}
	wg.Wait()
	res, _ = e.Findings(ctx, q)
	if fd, _ := stateOf(res, CacheRebuild); fd.Params["count"] != 3 || fd.Evidence[0].Value != 100_000 {
		t.Errorf("cached result was mutated: %v %+v", fd.Params, fd.Evidence)
	}
}

func TestDaylightSaving(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip(err)
	}
	// Fall back on Nov 1, 2026: the current window is 169 hours long.
	now := atIn(ny, "2026-11-03 12:00")
	ws := gridWindows(now, ny)
	cur := ws[3]
	if cur.from != atIn(ny, "2026-10-28 00:00") || cur.to != atIn(ny, "2026-11-04 00:00") || cur.to-cur.from != 169*60*minute {
		t.Errorf("current window = %v .. %v", time.UnixMilli(cur.from).In(ny), time.UnixMilli(cur.to).In(ny))
	}
	for i, w := range ws {
		for _, b := range []int64{w.from, w.to} {
			if h := time.UnixMilli(b).In(ny).Hour(); h != 0 {
				t.Errorf("window %d boundary at %d:00", i, h)
			}
		}
		if i > 0 && ws[i-1].to != w.from {
			t.Errorf("windows %d and %d are not contiguous", i-1, i)
		}
	}
	// Spring forward on Mar 8, 2026: 167 hours.
	ws = gridWindows(atIn(ny, "2026-03-10 12:00"), ny)
	if d := ws[3].to - ws[3].from; d != 167*60*minute {
		t.Errorf("spring window = %d h", d/(60*minute))
	}

	f := newFixture(t)
	for i, ts := range []string{
		"2026-10-27 23:30", // previous window
		"2026-10-28 00:30", // current window
		"2026-11-03 23:30", // current window, after the change
	} {
		id := string(rune('a' + i))
		f.session(S{ID: id, Started: atIn(ny, "2026-10-20 00:00")})
		f.rebuild(id, atIn(ny, ts))
	}
	res, err := f.engine(nil).Findings(context.Background(), Query{Now: now, TZ: "America/New_York"})
	if err != nil {
		t.Fatal(err)
	}
	if res.From != cur.from || res.To != cur.to {
		t.Errorf("result bounds %d..%d", res.From, res.To)
	}
	wr, err := f.engine(nil).gridResults(context.Background(), now, ny)
	if err != nil {
		t.Fatal(err)
	}
	var got []*float64
	for _, w := range wr {
		got = append(got, w.det[CacheRebuild].metric)
	}
	checkMetrics(t, got, 0, 0, 1, 2)
	// The same rows in UTC fall differently: 23:30 EDT on Oct 27 is Oct 28 UTC.
	wr, err = f.engine(nil).gridResults(context.Background(), now, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	got = got[:0]
	for _, w := range wr {
		got = append(got, w.det[CacheRebuild].metric)
	}
	checkMetrics(t, got, 0, 0, 0, 2)
}

func TestEmptyResultEncoding(t *testing.T) {
	f := newFixture(t)
	states := &fakeStates{rows: map[string]State{AdvisorCost: {Detector: AdvisorCost, State: StateIgnored}}}
	res, err := f.engine(states).Findings(context.Background(), Query{Now: testNow})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`"good":[]`, `"evidence":[]`, `"labels":{"model":""}`, `"values":[null,null,null,null]`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}

	res, err = f.engine(nil).Findings(context.Background(), Query{Now: testNow})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(res); !strings.Contains(string(b), `"findings":[]`) {
		t.Errorf("no findings: %s", b)
	}
}

// TokenDot's own requests, and sessions made only of them, change nothing.
func TestTokenDotRowsIgnored(t *testing.T) {
	f := newFixture(t)
	day := at("2026-11-14 08:00")

	// Ordinary data with a few findings near their thresholds.
	f.session(S{ID: "h", Started: day})
	f.turn(T{ID: "h-t1", S: "h", TS: day, Chars: 50})
	f.req(R{S: "h", Turn: "h-t1", TS: day, Cost: usd(50)})
	f.req(R{S: "h", Turn: "h-t1", TS: day + minute, Kind: "advisor", Model: "test-mid", In: 1000, Cost: usd(5)})
	f.req(R{S: "h", TS: day + 2*60*minute, CW: 100_000}) // a rebuild
	f.req(R{S: "h", TS: day + 4*60*minute})
	f.req(R{S: "h", TS: day + 6*60*minute, CW: 100_000}) // a rebuild, unless the TokenDot request below counted
	f.tool(C{S: "h", Turn: "h-t1", Kind: "edit", TS: day + 2*minute})
	f.compaction("h", day+3*minute)
	for i := range 4 {
		f.req(R{S: "h", TS: day + 7*60*minute + int64(i)*minute, Err: "rate_limit"})
	}
	// 19 top-level sessions in the lookback: 16 × 1, 13 (h), 360 (l), 400.
	// P95 is the 19th value, 400; one more session, even with 0 requests,
	// would make it the 19th of 20, 360, and l a long session.
	f.session(S{ID: "l", Started: day})
	f.reqs("l", day, 360)
	f.session(S{ID: "m", Started: at("2026-11-01 08:00")})
	f.reqs("m", at("2026-11-01 08:00"), 400)
	for i := range 16 {
		id := fmt.Sprintf("small%d", i)
		f.session(S{ID: id, Started: at("2026-10-01 08:00")})
		f.reqs(id, at("2026-10-01 08:00"), 1)
	}
	for i := range 9 {
		f.mkTurn("h", fmt.Sprintf("ro%d", i), day+8*60*minute+int64(i)*minute, "test-premium", "human", 10, 0.1, "read")
	}

	snapshot := func() string {
		t.Helper()
		states := &fakeStates{rows: map[string]State{}}
		for _, d := range detectorList {
			states.rows[d.id] = State{Detector: d.id, State: StateIgnored}
		}
		res, err := f.engine(states).Findings(context.Background(), Query{Now: testNow})
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	before := snapshot()

	// A TokenDot request inside the ordinary session: costly, an advisor
	// call, a rate limit, and one that breaks the idle gap before a rebuild.
	f.req(R{S: "h", Origin: "tokendot", TS: day + 5*60*minute + 30*minute, Model: "test-ultra", Cost: usd(1000)})
	f.req(R{S: "h", Origin: "tokendot", TS: day + 5*60*minute, Kind: "advisor", Cost: usd(100)})
	f.req(R{S: "h", Origin: "tokendot", TS: day + 7*60*minute, Err: "rate_limit"})

	// A TokenDot session. Its turns, tool calls and events are marked human
	// on purpose: the session is excluded as a whole.
	f.session(S{ID: "td", Started: day})
	f.session(S{ID: "td/sub", Parent: "td", Started: day})
	for i := range 20 {
		f.req(R{S: "td", Origin: "tokendot", TS: day + int64(i)*100*minute, CW: 200_000, Cost: usd(10)})
	}
	tx := func(sid string, n int, from int64) {
		for i := range n {
			f.req(R{S: sid, Origin: "tokendot", TS: from + int64(i)*1000, Model: "test-ultra"})
		}
	}
	tx("td", 600, day)
	tx("td/sub", 10, day)
	for i := range 6 {
		f.req(R{S: "td", Origin: "tokendot", TS: day + int64(i)*minute, Err: "rate_limit"})
		f.req(R{S: "td", Origin: "tokendot", TS: day + int64(i)*minute, Kind: "advisor", Cost: usd(20)})
		f.compaction("td", day+int64(i)*minute)
	}
	for i := range 12 {
		id := fmt.Sprintf("td-t%d", i)
		ts := day + int64(i)*40*minute
		f.turn(T{ID: id, S: "td", TS: ts, Chars: 50, Model: "test-ultra"})
		f.tool(C{S: "td", Turn: id, Kind: "read", TS: ts + 1000})
		f.tool(C{S: "td", Kind: "exec", Chars: 50_000, TS: ts + 2000})
		f.tool(C{S: "td", Kind: "exec", Hash: "x", Fail: true, TS: ts + 3000})
		f.tool(C{S: "td", Kind: "edit", TS: ts + 4000})
		f.tool(C{S: "td/sub", Kind: "exec", Hash: "y", Fail: true, Origin: "tokendot", TS: ts + 5000})
	}
	for i := range 200 {
		f.tool(C{S: "td", TS: day + int64(i)*1000})
	}

	// Without the exclusion several detectors would move: the check below
	// fails if any row of the batch leaks in.
	if after := snapshot(); after != before {
		t.Errorf("result changed:\nbefore %s\n after %s", before, after)
	}
}
