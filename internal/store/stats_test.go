package store

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

const day = 24 * hourMS

func statsStore(t *testing.T) *Store {
	t.Helper()
	s := openTest(t)
	s.SetPricer(testPricer)
	return s
}

var statsProjects = map[string]ProjectInfo{
	"/w/a": {Root: "/w/a", Name: "alpha", Kind: "repo"},
	"/w/b": {Root: "/w/b", Name: "beta", Kind: "repo"},
}

func nearPtr(got, want *float64) bool {
	return (got == nil && want == nil) || (got != nil && want != nil && near(*got, *want))
}

func fmtF(p *float64) string {
	if p == nil {
		return "nil"
	}
	return fmt.Sprint(*p)
}

func fmtI(p *int64) string {
	if p == nil {
		return "nil"
	}
	return fmt.Sprint(*p)
}

// ------------------------------------------------------------- CacheStats

// cacheFixture holds, with testPricer (input $1, cache read $0.10, 5-minute
// write $1.25, 1-hour write $2 per million), the cause of every request in
// [from, from+2 days) and its day bucket.
func cacheFixture(t *testing.T) (*Store, int64) {
	s := statsStore(t)
	from := base + day
	b := Batch{Projects: statsProjects, Sessions: []model.Session{
		sess("claude-code:a", "", "/w/a", "/a.jsonl", from-2*hourMS, from),
		sess("claude-code:b", "", "/w/b", "/b.jsonl", base-5*day, from),
		sess("claude-code:p", "", "/w/b", "/p.jsonl", from, from),
		sess("claude-code:p/s1", "claude-code:p", "/w/b", "/p/s1.jsonl", from, from),
		sess("codex:root", "", "/w/a", "/root.jsonl", from, from),
		sess("codex:child", "codex:root", "/w/a", "/child.jsonl", from, from),
		sess("codex:grand", "codex:child", "/w/a", "/grand.jsonl", from, from),
		sess("codex:c", "", "", "/c.jsonl", from, from),
	}}
	add := func(r model.Request) { b.Requests = append(b.Requests, r) }
	sub := func(r model.Request) model.Request { r.Origin = model.OriginSubagent; return r }

	// a: the first request is in the previous period. a4 has another model
	// and is still a5's previous request under a model filter. The error and
	// the advisor call between a3 and a4 are not in the sequence.
	add(rq("a1", "claude-code:a", from-2*hourMS, "m1", 0, 0, 0, 30_000))       // start (previous period)
	add(rq("a2", "claude-code:a", from+10*minute, "m1", 0, 0, 0, 50_000))      // long: 2h10m after a1
	add(rq("a3", "claude-code:a", from+12*minute, "m1", 10, 0, 50_000, 1_000)) // append
	failed := rq("ax", "claude-code:a", from+39*minute+30_000, "m1", 0, 0, 0, 0)
	failed.ErrorType = model.ErrServerError
	add(failed)
	adv := rq("av", "claude-code:a", from+39*minute+50_000, "m1", 0, 0, 0, 90_000)
	adv.Kind = model.KindAdvisor
	add(adv)
	add(rq("a4", "claude-code:a", from+40*minute, "m2", 0, 0, 50_000, 60_000)) // short: 28 minutes
	add(rq("a5", "claude-code:a", from+41*minute, "m1", 0, 0, 10_000, 25_000)) // other: a minute after a4

	// b: the previous request is before the whole span.
	add(rq("b1", "claude-code:b", base-5*day, "m1", 100, 0, 0, 0))         // start (outside)
	add(rq("b2", "claude-code:b", from+day+hourMS, "m1", 0, 0, 0, 40_000)) // long

	// p and its subagent, which has its own cache.
	add(rq("p1", "claude-code:p", from+hourMS, "m1", 100, 0, 0, 0))                          // start
	add(rq("p2", "claude-code:p", from+day+3*hourMS, "m1", 0, 0, 0, 30_000))                 // long
	add(sub(rq("s1a", "claude-code:p/s1", from+2*hourMS, "m1", 100, 0, 0, 0)))               // start
	add(sub(rq("s1b", "claude-code:p/s1", from+2*hourMS+10*minute, "m1", 0, 0, 0, 100_000))) // short
	add(rq("g1", "codex:grand", from+5*hourMS, "m1", 1_000, 0, 0, 0))                        // start
	add(rq("g2", "codex:grand", from+6*hourMS, "m1", 80_000, 0, 0, 0))                       // long, uncached input
	for i := range 20 {                                                                      // c0 start, then append
		add(rq(fmt.Sprintf("c%d", i), "codex:c", from+day+10*hourMS+int64(i)*minute, "m1", 100, 0, 900, 0))
	}
	applyOK(t, s, b)
	return s, from
}

func checkCacheTotals(t *testing.T, label string, got, want CacheTotals) {
	t.Helper()
	if got.Requests != want.Requests || got.InputSideTokens != want.InputSideTokens || got.CacheReadTokens != want.CacheReadTokens ||
		got.Rebuilds != want.Rebuilds || got.RebuildTokens != want.RebuildTokens || !nearPtr(got.HitRate, want.HitRate) ||
		!near(got.MissCostUSD, want.MissCostUSD) || !near(got.RebuildCostUSD, want.RebuildCostUSD) || !near(got.RebuildExtraUSD, want.RebuildExtraUSD) {
		t.Errorf("%s:\n got %+v hit %s\nwant %+v hit %s", label, got, fmtF(got.HitRate), want, fmtF(want.HitRate))
	}
}

func causeOf(t *testing.T, c CacheStats, cause string) MissSeries {
	t.Helper()
	for _, m := range c.Miss {
		if m.Cause == cause {
			return m
		}
	}
	t.Fatalf("cause %s missing", cause)
	return MissSeries{}
}

func TestCacheStats(t *testing.T) {
	ctx := context.Background()
	s, from := cacheFixture(t)
	q := StatsQuery{Filter: Filter{From: from, To: from + 2*day}, Bucket: BucketDay}
	got, err := s.CacheStats(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Buckets) != 2 || len(got.HitRate) != 2 || len(got.Miss) != len(MissCauses) {
		t.Fatalf("shape: %d buckets, %d hit rates, %d causes", len(got.Buckets), len(got.HitRate), len(got.Miss))
	}
	// Bucket 0 has 9 requests, too few for a rate. Bucket 1 has 22: b2 and
	// p2 read nothing from the cache, the 20 c requests read 900 of 1,000.
	if got.HitRate[0] != nil || !nearPtr(got.HitRate[1], f64(18_000*100.0/90_000)) {
		t.Errorf("hit rate = [%s %s], want [nil 20]", fmtF(got.HitRate[0]), fmtF(got.HitRate[1]))
	}
	want := []MissSeries{
		{Cause: MissAppend, Values: []float64{0.00126, 0.0019}, Tokens: 1_010 + 19*100, Requests: 20},
		{Cause: MissStart, Values: []float64{0.0012, 0.0001}, Tokens: 1_300, Requests: 4},
		{Cause: MissIdleLong, Values: []float64{0.0625 + 0.08, 0.05 + 0.0375}, Tokens: 200_000, Requests: 4},
		{Cause: MissIdleShort, Values: []float64{0.075 + 0.125, 0}, Tokens: 160_000, Requests: 2},
		{Cause: MissOther, Values: []float64{0.03125, 0}, Tokens: 25_000, Requests: 1},
	}
	for i, w := range want {
		g := got.Miss[i]
		if g.Cause != w.Cause || g.Tokens != w.Tokens || g.Requests != w.Requests || len(g.Values) != 2 ||
			!near(g.Values[0], w.Values[0]) || !near(g.Values[1], w.Values[1]) || !near(g.CostUSD, w.Values[0]+w.Values[1]) {
			t.Errorf("miss[%d] = %+v, want %+v", i, g, w)
		}
	}
	checkCacheTotals(t, "current", got.Current, CacheTotals{
		Requests: 31, InputSideTokens: 517_210, CacheReadTokens: 128_000, HitRate: f64(128_000 * 100.0 / 517_210),
		MissCostUSD: 0.00316 + 0.0013 + 0.23 + 0.2 + 0.03125,
		Rebuilds:    7, RebuildTokens: 385_000, RebuildCostUSD: 0.46125, RebuildExtraUSD: 0.42275,
	})
	checkCacheTotals(t, "previous", got.Previous, CacheTotals{
		Requests: 1, InputSideTokens: 30_000, HitRate: f64(0), MissCostUSD: 0.0375,
	})
	// The subagent's rebuild counts for p, and codex:grand's for the root of
	// its chain. b ($0.046) is fourth.
	wantSessions := []RebuildSession{
		{SessionID: "claude-code:a", Title: "t claude-code:a", Project: "alpha", Rebuilds: 3, Tokens: 135_000,
			ExtraUSD: 0.0575 + 0.069 + 0.02875, LastTS: from + 41*minute},
		{SessionID: "claude-code:p", Title: "t claude-code:p", Project: "beta", Rebuilds: 2, Tokens: 130_000,
			ExtraUSD: 0.0345 + 0.115, LastTS: from + day + 3*hourMS},
		{SessionID: "codex:root", Title: "t codex:root", Project: "alpha", Rebuilds: 1, Tokens: 80_000,
			ExtraUSD: 0.072, LastTS: from + 6*hourMS},
	}
	if len(got.Sessions) != len(wantSessions) {
		t.Fatalf("sessions = %+v", got.Sessions)
	}
	for i, w := range wantSessions {
		g := got.Sessions[i]
		gx, wx := g.ExtraUSD, w.ExtraUSD
		g.ExtraUSD, w.ExtraUSD = 0, 0
		if g != w || !near(gx, wx) {
			t.Errorf("sessions[%d] = %+v extra %v, want %+v extra %v", i, g, gx, w, wx)
		}
	}

	// A model filter keeps a4 as a5's previous request: a5 stays a rebuild
	// without an idle gap rather than becoming a short one after a3.
	q.Model = "m1"
	got, err = s.CacheStats(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if o, sh := causeOf(t, got, MissOther), causeOf(t, got, MissIdleShort); o.Requests != 1 || o.Tokens != 25_000 || sh.Requests != 1 || sh.Tokens != 100_000 {
		t.Errorf("model filter: other %+v, short %+v", o, sh)
	}
	if got.Current.Requests != 30 || got.Sessions[0].SessionID != "claude-code:p" || got.Sessions[1].SessionID != "claude-code:a" ||
		got.Sessions[1].Rebuilds != 2 || !near(got.Sessions[1].ExtraUSD, 0.0575+0.02875) || got.Sessions[2].SessionID != "codex:root" {
		t.Errorf("model filter: %d requests, sessions %+v", got.Current.Requests, got.Sessions)
	}

	// An origin filter on the subagent's requests: its first request is a
	// start, its second a short rebuild, credited to the parent.
	q.Model, q.Origin = "", string(model.OriginSubagent)
	got, err = s.CacheStats(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if got.Current.Requests != 2 || causeOf(t, got, MissStart).Requests != 1 || causeOf(t, got, MissIdleShort).Requests != 1 ||
		len(got.Sessions) != 1 || got.Sessions[0].SessionID != "claude-code:p" || got.Previous.Requests != 0 || got.Previous.HitRate != nil {
		t.Errorf("origin filter: %+v", got)
	}

	// Session-level filters.
	q.Origin, q.Agent = "", model.AgentCodex
	got, err = s.CacheStats(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if got.Current.Requests != 22 || got.Current.Rebuilds != 1 || len(got.Sessions) != 1 || got.Sessions[0].SessionID != "codex:root" {
		t.Errorf("agent filter: %+v", got)
	}
	ps, _ := s.Projects(ctx)
	q.Agent, q.ProjectID = "", ps[1].ID // beta: b, p and p's subagent
	got, err = s.CacheStats(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if got.Current.Requests != 5 || causeOf(t, got, MissIdleLong).Requests != 2 || causeOf(t, got, MissStart).Requests != 2 ||
		len(got.Sessions) != 2 || got.Sessions[0].SessionID != "claude-code:p" || got.Sessions[1].SessionID != "claude-code:b" {
		t.Errorf("project filter: %+v", got)
	}

	// Nothing in range: every cause, every bucket, no sessions.
	got, err = s.CacheStats(ctx, StatsQuery{Filter: Filter{From: base + 30*day, To: base + 31*day}, Bucket: BucketHour})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Buckets) != 24 || len(got.Miss) != 5 || len(got.Miss[4].Values) != 24 || got.Sessions == nil || len(got.Sessions) != 0 ||
		got.Current.HitRate != nil {
		t.Errorf("empty range: %+v", got)
	}
}

// Rebuilds of an unpriced model count with no cost; one whose model makes
// cache reads dearer than writes adds nothing to the surcharge.
func TestCacheStatsPrices(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	s.SetPricer(func(r model.Request) *float64 {
		switch r.Model {
		case "unpriced":
			return nil
		case "odd": // cache reads at $5, writes at $1.25
			c := (float64(r.CacheReadTokens)*5 + float64(r.CacheWriteTokens)*1.25) / 1e6
			return &c
		}
		return testPricer(r)
	})
	b := Batch{Sessions: []model.Session{sess("claude-code:u", "", "", "/u.jsonl", base, base)}}
	b.Requests = []model.Request{
		rq("u1", "claude-code:u", base, "unpriced", 0, 0, 0, 0),
		rq("u2", "claude-code:u", base+2*hourMS, "unpriced", 0, 0, 0, 50_000),
		rq("u3", "claude-code:u", base+4*hourMS, "odd", 0, 0, 0, 40_000),
		rq("u4", "claude-code:u", base+6*hourMS, "m1", 0, 0, 0, 20_000),
	}
	applyOK(t, s, b)
	got, err := s.CacheStats(ctx, StatsQuery{Filter: Filter{From: base, To: base + day}, Bucket: BucketDay})
	if err != nil {
		t.Fatal(err)
	}
	// u3 costs $0.05 at its write price and $0.20 at its read price: no
	// surcharge. u4: 20k × (1.25 − 0.1) = $0.023.
	checkCacheTotals(t, "prices", got.Current, CacheTotals{
		Requests: 4, InputSideTokens: 110_000, HitRate: f64(0), MissCostUSD: 0.05 + 0.025,
		Rebuilds: 3, RebuildTokens: 110_000, RebuildCostUSD: 0.05 + 0.025, RebuildExtraUSD: 0.023,
	})
	if l := causeOf(t, got, MissIdleLong); l.Requests != 3 || !near(l.CostUSD, 0.075) {
		t.Errorf("long = %+v", l)
	}
	s.SetPricer(nil)
	got, err = s.CacheStats(ctx, StatsQuery{Filter: Filter{From: base, To: base + day}, Bucket: BucketDay})
	if err != nil {
		t.Fatal(err)
	}
	if got.Current.Rebuilds != 3 || got.Current.MissCostUSD != 0 || got.Current.RebuildExtraUSD != 0 {
		t.Errorf("no pricer: %+v", got.Current)
	}
}

// ----------------------------------------------------------- ContextStats

func TestContextStats(t *testing.T) {
	ctx := context.Background()
	s := statsStore(t)
	from := base + day
	b := Batch{Projects: statsProjects, Sessions: []model.Session{
		sess("claude-code:c1", "", "/w/a", "/c1.jsonl", from, from),
		sess("claude-code:c1/sub", "claude-code:c1", "/w/a", "/c1/sub.jsonl", from, from),
		sess("claude-code:c2", "", "/w/a", "/c2.jsonl", from, from),
		sess("claude-code:old", "", "/w/b", "/old.jsonl", base, from),
		sess("codex:x1", "", "/w/b", "/x1.jsonl", from, from),
	}}
	add := func(r model.Request) { b.Requests = append(b.Requests, r) }
	// Bucket 0: input sides of 10k to 250k in steps of 10k, all cache reads.
	// The first of c1 and of c2 start their sessions; the subagent's and
	// old's do not count as starts. Some know their first token.
	ttfts := map[int64]int64{1: 1000, 2: 3001, 10: 4000, 20: 6000, 21: 7000, 22: 8000}
	for i := int64(1); i <= 25; i++ {
		sid, m := "claude-code:c1", "m1"
		switch {
		case i == 12:
			sid = "claude-code:c1/sub"
		case i == 13:
			sid, m = "claude-code:c2", "m2"
		case i > 13 && i < 25:
			sid = "claude-code:c2"
		case i == 25:
			sid = "claude-code:old"
		}
		r := rq(fmt.Sprintf("r%d", i), sid, from+i*minute, m, 0, 0, i*10_000, 0)
		if v, ok := ttfts[i]; ok {
			r.TTFTMS = i64(v)
		}
		add(r)
	}
	// Neither a failed request nor an advisor call counts, first token or not.
	failed := rq("fail", "claude-code:c1", from+30*minute, "m1", 0, 0, 999_000, 0)
	failed.ErrorType, failed.TTFTMS = model.ErrRateLimit, i64(9999)
	adv := rq("adv", "claude-code:c1", from+31*minute, "m1", 0, 0, 999_000, 0)
	adv.Kind, adv.TTFTMS = model.KindAdvisor, i64(9999)
	add(failed)
	add(adv)
	// Bucket 1: 450k, and an unpriced 100k on the lower bound of its band.
	add(rq("x1", "codex:x1", from+day+hourMS, "gpt", 0, 0, 450_000, 0))
	add(rq("x2", "codex:x1", from+day+2*hourMS, "unpriced", 0, 0, 100_000, 0))
	// Bucket 2 is empty. The previous period holds old's first requests.
	for i := int64(1); i <= 3; i++ {
		r := rq(fmt.Sprintf("o%d", i), "claude-code:old", base+i*hourMS, "m1", 0, 0, i*1_000, 0)
		r.TTFTMS = i64(50) // the previous period has no bands
		add(r)
	}
	applyOK(t, s, b)

	q := StatsQuery{Filter: Filter{From: from, To: from + 3*day}, Bucket: BucketDay}
	got, err := s.ContextStats(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	wantP50 := []*int64{i64(130_000), i64(275_000), nil}
	wantP90 := []*int64{i64(230_000), nil, nil}
	for i := range 3 {
		if !eqPtr(got.P50[i], wantP50[i]) || !eqPtr(got.P90[i], wantP90[i]) {
			t.Errorf("bucket %d: p50 %s p90 %s, want %s %s", i, fmtI(got.P50[i]), fmtI(got.P90[i]), fmtI(wantP50[i]), fmtI(wantP90[i]))
		}
	}
	if c := got.Current; c.Requests != 27 || !eqPtr(c.P50, i64(130_000)) || !eqPtr(c.P90, i64(240_000)) {
		t.Errorf("current = %d %s %s", c.Requests, fmtI(c.P50), fmtI(c.P90))
	}
	if p := got.Previous; p.Requests != 3 || !eqPtr(p.P50, i64(2_000)) || p.P90 != nil {
		t.Errorf("previous = %d %s %s", p.Requests, fmtI(p.P50), fmtI(p.P90))
	}
	// Costs are $0.10 per million cache-read tokens; x2 has no price. The
	// first band's two first tokens average to 2000.5, rounded down.
	wantBands := []ContextBand{
		{Min: 0, Max: 50_000, Requests: 4, CostUSD: 0.01, TTFTTimed: 2, TTFTP50MS: i64(2000)},
		{Min: 50_000, Max: 100_000, Requests: 5, CostUSD: 0.035},
		{Min: 100_000, Max: 200_000, Requests: 11, CostUSD: 0.145, TTFTTimed: 1, TTFTP50MS: i64(4000)},
		{Min: 200_000, Max: 400_000, Requests: 6, CostUSD: 0.135, TTFTTimed: 3, TTFTP50MS: i64(7000)},
		{Min: 400_000, Max: 0, Requests: 1, CostUSD: 0.045},
	}
	checkBands := func(label string, got []ContextBand, want []ContextBand) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: bands = %+v", label, got)
		}
		for i, w := range want {
			g := got[i]
			if g.Min != w.Min || g.Max != w.Max || g.Requests != w.Requests || !near(g.CostUSD, w.CostUSD) ||
				g.TTFTTimed != w.TTFTTimed || !eqPtr(g.TTFTP50MS, w.TTFTP50MS) {
				t.Errorf("%s: band %d = %+v ttft p50 %s, want %+v ttft p50 %s", label, i, g, fmtI(g.TTFTP50MS), w, fmtI(w.TTFTP50MS))
			}
		}
	}
	checkBands("all", got.Bands, wantBands)
	wantStart := []StartContext{{Agent: "claude-code", Sessions: 2, P50: 70_000}, {Agent: "codex", Sessions: 1, P50: 450_000}}
	if fmt.Sprint(got.Start) != fmt.Sprint(wantStart) {
		t.Errorf("start = %+v, want %+v", got.Start, wantStart)
	}

	// The model filter applies to the first request itself: c2 began with
	// m2, so it is not a start under m1 although it has m1 requests.
	q.Model = "m1"
	got, err = s.ContextStats(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if want := []StartContext{{Agent: "claude-code", Sessions: 1, P50: 10_000}}; fmt.Sprint(got.Start) != fmt.Sprint(want) {
		t.Errorf("start under m1 = %+v", got.Start)
	}
	if got.Current.Requests != 24 {
		t.Errorf("requests under m1 = %d", got.Current.Requests)
	}
	// Neither r13 (m2) nor x2 has a first token: the band keeps r10's.
	if b := got.Bands[2]; b.Requests != 9 || b.TTFTTimed != 1 || !eqPtr(b.TTFTP50MS, i64(4000)) {
		t.Errorf("band 2 under m1 = %+v", b)
	}
	q.Model, q.Agent = "", model.AgentCodex
	got, err = s.ContextStats(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if want := []StartContext{{Agent: "codex", Sessions: 1, P50: 450_000}}; fmt.Sprint(got.Start) != fmt.Sprint(want) || got.Current.Requests != 2 {
		t.Errorf("codex = %+v", got)
	}
	checkBands("codex", got.Bands, []ContextBand{
		{Min: 0, Max: 50_000}, {Min: 50_000, Max: 100_000}, {Min: 100_000, Max: 200_000, Requests: 1},
		{Min: 200_000, Max: 400_000}, {Min: 400_000, Max: 0, Requests: 1, CostUSD: 0.045},
	})
	got, err = s.ContextStats(ctx, StatsQuery{Filter: Filter{From: base + 30*day, To: base + 31*day}, Bucket: BucketDay})
	if err != nil {
		t.Fatal(err)
	}
	if got.Start == nil || len(got.Start) != 0 || len(got.Bands) != 5 || got.Current.P50 != nil || got.P50[0] != nil {
		t.Errorf("empty range = %+v", got)
	}
}

// ------------------------------------------------------------------ Heads

func TestHeads(t *testing.T) {
	ctx := context.Background()
	s := statsStore(t)
	from := base + day
	const sid, subID = "claude-code:h", "claude-code:h/sub"
	b := Batch{Projects: statsProjects, Sessions: []model.Session{
		sess(sid, "", "/w/a", "/h.jsonl", base, from),
		sess(subID, sid, "/w/a", "/h/sub.jsonl", from, from),
	}}
	turn := func(id, session string, origin model.Origin, ended string, start int64, dur *int64) {
		b.Turns = append(b.Turns, model.Turn{ID: id, SessionID: session, Agent: model.AgentClaudeCode, StartedAt: start,
			DurationMS: dur, Model: "m1", Origin: origin, Ended: ended})
	}
	tool := func(id string, origin model.Origin, ts int64, ok *bool) {
		b.ToolCalls = append(b.ToolCalls, model.ToolCall{ID: id, SessionID: sid, TS: ts, Name: "Bash", Kind: model.ToolExec,
			Model: "m1", Origin: origin, OK: ok})
	}
	// Current period: 25 timed human turns of 1 to 25 s, two interrupted;
	// one more finished without a duration; one still open; three automation
	// turns; four subagent turns.
	for i := int64(1); i <= 25; i++ {
		ended := model.TurnCompleted
		if i == 3 || i == 7 {
			ended = model.TurnInterrupted
		}
		turn(fmt.Sprintf("h%d", i), sid, model.OriginHuman, ended, from+i*minute, i64(i*1000))
	}
	turn("nodur", sid, model.OriginHuman, model.TurnCompleted, from+30*minute, nil)
	turn("open", sid, model.OriginHuman, model.TurnOpen, from+31*minute, nil)
	for i := int64(0); i < 3; i++ {
		turn(fmt.Sprintf("auto%d", i), sid, model.OriginAutomation, model.TurnCompleted, from+40*minute+i, i64(5000+i*1000))
	}
	for i := int64(0); i < 4; i++ {
		turn(fmt.Sprintf("sub%d", i), subID, model.OriginSubagent, model.TurnCompleted, from+50*minute+i, i64(100_000))
	}
	// Tools: 27 succeeded and one failed for the human, two failed for
	// automation, five with no known outcome.
	for i := int64(0); i < 35; i++ {
		origin, ok := model.OriginHuman, bptr(true)
		switch {
		case i == 27:
			ok = bptr(false)
		case i == 28 || i == 29:
			origin, ok = model.OriginAutomation, bptr(false)
		case i >= 30:
			ok = nil
		}
		tool(fmt.Sprintf("tc%d", i), origin, from+hourMS+i*minute, ok)
	}
	// Previous period: five human turns and ten tool calls.
	for i := int64(1); i <= 5; i++ {
		turn(fmt.Sprintf("p%d", i), sid, model.OriginHuman, model.TurnCompleted, base+i*minute, i64(i*1000))
	}
	for i := int64(0); i < 10; i++ {
		tool(fmt.Sprintf("pt%d", i), model.OriginHuman, base+hourMS+i*minute, bptr(true))
	}
	// Costs in both periods, including subagent, automation and advisor rows.
	b.Requests = []model.Request{
		rq("r1", sid, from+minute, "m1", 1_000_000, 100_000, 0, 0),
		rq("r2", sid, from+2*hourMS+17*minute, "m2", 300_000, 0, 2_000_000, 50_000),
		rq("r3", sid, base+3*hourMS, "m1", 500_000, 0, 0, 0),
	}
	auto := rq("r4", sid, from+40*minute, "m1", 200_000, 0, 0, 0)
	auto.Origin = model.OriginAutomation
	subReq := rq("r5", subID, from+50*minute, "m1", 400_000, 0, 0, 0)
	subReq.Origin = model.OriginSubagent
	adv := rq("r6", sid, from+3*hourMS, "m1", 0, 300_000, 0, 0)
	adv.Kind = model.KindAdvisor
	b.Requests = append(b.Requests, auto, subReq, adv)
	applyOK(t, s, b)

	f := Filter{From: from, To: from + day}
	got, err := s.Heads(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	sum, _ := s.Summary(ctx, f)
	if got.From != f.From || got.To != f.To || got.Current.CostUSD != sum.Current.CostUSD || got.Previous.CostUSD != sum.Previous.CostUSD {
		t.Fatalf("cost = %v / %v, summary %v / %v", got.Current.CostUSD, got.Previous.CostUSD, sum.Current.CostUSD, sum.Previous.CostUSD)
	}
	if got.Current.Tokens == 0 || got.Current.Tokens != tokenValue(sum.Current.Tokens, "") || got.Previous.Tokens != tokenValue(sum.Previous.Tokens, "") {
		t.Fatalf("tokens = %d / %d, summary %+v / %+v", got.Current.Tokens, got.Previous.Tokens, sum.Current.Tokens, sum.Previous.Tokens)
	}
	c := got.Current
	if c.Turns != 29 || c.CostPerTurnUSD == nil || !near(*c.CostPerTurnUSD, c.CostUSD/29) || c.WaitedTurns != 26 || c.TurnTimed != 25 ||
		!eqPtr(c.TurnP50MS, i64(13_000)) || !eqPtr(c.TurnP90MS, i64(23_000)) || c.InterruptedTurns != 2 ||
		!nearPtr(c.InterruptRate, f64(200.0/26)) || c.ToolCalls != 30 || c.ToolFailures != 3 || !nearPtr(c.ToolFailureRate, f64(10)) {
		t.Errorf("current = %+v p50 %s p90 %s interrupt %s tools %s", c, fmtI(c.TurnP50MS), fmtI(c.TurnP90MS), fmtF(c.InterruptRate), fmtF(c.ToolFailureRate))
	}
	p := got.Previous
	if p.Turns != 5 || p.WaitedTurns != 5 || p.TurnTimed != 5 || !eqPtr(p.TurnP50MS, i64(3_000)) || p.TurnP90MS != nil ||
		p.InterruptRate != nil || p.ToolCalls != 10 || p.ToolFailures != 0 || p.ToolFailureRate != nil {
		t.Errorf("previous = %+v", p)
	}

	// With an origin filter the turns are that origin's, and so are the
	// waited ones.
	f.Origin = string(model.OriginAutomation)
	got, err = s.Heads(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	sum, _ = s.Summary(ctx, f)
	c = got.Current
	if c.CostUSD != sum.Current.CostUSD || c.Turns != 3 || c.WaitedTurns != 3 || c.TurnTimed != 3 || !eqPtr(c.TurnP50MS, i64(6_000)) ||
		c.TurnP90MS != nil || c.InterruptRate != nil || c.ToolCalls != 2 || c.ToolFailures != 2 || c.ToolFailureRate != nil {
		t.Errorf("automation = %+v", c)
	}
	f.Origin = string(model.OriginSubagent)
	if got, _ = s.Heads(ctx, f); got.Current.Turns != 4 || got.Current.WaitedTurns != 4 {
		t.Errorf("subagent = %+v", got.Current)
	}

	// An unaligned range reads the detail rows, as Summary does.
	f = Filter{From: from + 17*minute, To: from + day - 3*minute}
	got, _ = s.Heads(ctx, f)
	sum, _ = s.Summary(ctx, f)
	if got.Current.CostUSD != sum.Current.CostUSD || got.Previous.CostUSD != sum.Previous.CostUSD {
		t.Errorf("unaligned cost = %v / %v, summary %v / %v", got.Current.CostUSD, got.Previous.CostUSD, sum.Current.CostUSD, sum.Previous.CostUSD)
	}

	// No turns: no cost per turn and no rates.
	got, err = s.Heads(ctx, Filter{From: base + 5*day, To: base + 6*day})
	if err != nil {
		t.Fatal(err)
	}
	if c := got.Current; c.Turns != 0 || c.CostPerTurnUSD != nil || c.TurnP50MS != nil || c.InterruptRate != nil || c.ToolFailureRate != nil {
		t.Errorf("empty = %+v", c)
	}
}

// ------------------------------------------------------------- new groups

func TestTokenTypeGroup(t *testing.T) {
	ctx := context.Background()
	s := statsStore(t)
	const sid = "claude-code:t"
	const M = 1_000_000
	b := Batch{Projects: statsProjects, Sessions: []model.Session{sess(sid, "", "/w/a", "/t.jsonl", base, base)}}
	// Hour 0, one cell (m1): $1 input, $2 + $1 output (with the advisor
	// call), $0.10 cache read, $1.25 cache write; the error row adds nothing.
	all := rq("t1", sid, base+10*minute, "m1", M, M, M, M)
	adv := rq("t2", sid, base+20*minute, "m1", 0, M/2, 0, 0)
	adv.Kind = model.KindAdvisor
	failed := rq("t3", sid, base+25*minute, "m1", 0, 0, 0, 0)
	failed.ErrorType = model.ErrServerError
	// Hour 1: m1 writes 1M, 400k of it to the 1-hour tier ($1.55); m2 was
	// recorded at twice the pricer's cost, which scales its split; a model
	// without a price now but with a recorded cost puts it all on output.
	tier := rq("t4", sid, base+70*minute, "m1", 0, 0, 0, M)
	tier.CacheWrite1hTokens = 400_000
	tier.CostUSD = testPricer(tier)
	double := rq("t5", sid, base+75*minute, "m2", M, M, 0, 0)
	double.CostUSD = f64(6)
	lost := rq("t6", sid, base+80*minute, "unpriced", M, 0, 0, 0)
	lost.CostUSD = f64(0.5)
	b.Requests = []model.Request{all, adv, failed, tier, double, lost}
	applyOK(t, s, b)

	for _, f := range []Filter{{From: base, To: base + 2*hourMS}, {From: base + minute, To: base + 2*hourMS - minute}} {
		q := SeriesQuery{Filter: f, Measure: MeasureCost, Group: GroupTokenType, Bucket: BucketHour}
		got, err := s.Series(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string][2]float64{
			TokenOutput: {3, 4.5}, TokenInput: {1, 2}, TokenCacheWrite: {1.25, 1.55}, TokenCacheRead: {0.1, 0},
		}
		order := []string{TokenOutput, TokenInput, TokenCacheWrite, TokenCacheRead}
		if len(got.Series) != 4 || got.Unit != "usd" {
			t.Fatalf("cost series = %+v", got)
		}
		var total float64
		for i, it := range got.Series {
			w := want[it.Key]
			if it.Key != order[i] || it.Name != it.Key || !near(*it.Values[0], w[0]) || !near(*it.Values[1], w[1]) {
				t.Errorf("%+v: series %d = %s %s [%v %v], want %s %v", f, i, it.Key, it.Name, *it.Values[0], *it.Values[1], order[i], w)
			}
			total += *it.Values[0] + *it.Values[1]
		}
		sum, _ := s.Summary(ctx, f)
		if !near(total, sum.Current.CostUSD) || !near(total, 13.4) {
			t.Errorf("%+v: parts add to %v, summary %v", f, total, sum.Current.CostUSD)
		}

		q.Measure = MeasureTokens
		got, err = s.Series(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		wantTok := map[string][2]float64{TokenInput: {M, 2 * M}, TokenOutput: {1.5 * M, M}, TokenCacheRead: {M, 0}, TokenCacheWrite: {M, M}}
		for _, it := range got.Series {
			if w := wantTok[it.Key]; *it.Values[0] != w[0] || *it.Values[1] != w[1] {
				t.Errorf("%+v: tokens %s = [%v %v], want %v", f, it.Key, *it.Values[0], *it.Values[1], w)
			}
		}

		rows, err := s.Table(ctx, TableQuery{Filter: f, Group: GroupTokenType})
		if err != nil {
			t.Fatal(err)
		}
		wantRows := []TableRow{
			{Key: TokenOutput, Name: TokenOutput, Totals: Totals{CostUSD: 7.5, Tokens: Tokens{Output: 2.5 * M}}},
			{Key: TokenInput, Name: TokenInput, Totals: Totals{CostUSD: 3, Tokens: Tokens{Input: 3 * M}}},
			{Key: TokenCacheWrite, Name: TokenCacheWrite, Totals: Totals{CostUSD: 2.8, Tokens: Tokens{CacheWrite: 2 * M}}},
			{Key: TokenCacheRead, Name: TokenCacheRead, Totals: Totals{CostUSD: 0.1, Tokens: Tokens{CacheRead: M}}},
		}
		if len(rows) != len(wantRows) {
			t.Fatalf("%+v: table = %+v", f, rows)
		}
		total = 0
		for i, w := range wantRows {
			g := rows[i]
			gc, wc := g.CostUSD, w.CostUSD
			g.CostUSD, w.CostUSD = 0, 0
			if fmtTotals(g.Totals) != fmtTotals(w.Totals) || g.Key != w.Key || g.Name != w.Name || !near(gc, wc) {
				t.Errorf("%+v: row %d = %s %s %s, want %s %s", f, i, g.Key, fmtTotals(g.Totals), fmt.Sprint(gc), w.Key, fmt.Sprint(wc))
			}
			total += gc
		}
		if !near(total, sum.Current.CostUSD) {
			t.Errorf("%+v: table adds to %v, summary %v", f, total, sum.Current.CostUSD)
		}
	}

	// One day bucket splits per (day, model) and gives the same totals.
	got, err := s.Series(ctx, SeriesQuery{Filter: Filter{From: base, To: base + day}, Measure: MeasureCost, Group: GroupTokenType, Bucket: BucketDay})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range got.Series {
		if w := map[string]float64{TokenOutput: 7.5, TokenInput: 3, TokenCacheWrite: 2.8, TokenCacheRead: 0.1}[it.Key]; !near(*it.Values[0], w) {
			t.Errorf("day %s = %v, want %v", it.Key, *it.Values[0], w)
		}
	}
	// Classes with neither cost nor tokens are left out.
	rows, err := s.Table(ctx, TableQuery{Filter: Filter{From: base, To: base + day, Model: "m2"}, Group: GroupTokenType})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Key != TokenOutput || !near(rows[0].CostUSD, 4) || rows[1].Key != TokenInput || !near(rows[1].CostUSD, 2) {
		t.Errorf("m2 table = %+v", rows)
	}
	if rows[0].APIErrors != nil || rows[0].RequestP50MS != nil || rows[0].Requests != 0 {
		t.Errorf("token_type row carries other fields: %+v", rows[0])
	}
}

func TestEffortGroup(t *testing.T) {
	ctx := context.Background()
	s := statsStore(t)
	const sid = "claude-code:e"
	b := Batch{Projects: statsProjects, Sessions: []model.Session{sess(sid, "", "/w/a", "/e.jsonl", base, base)}}
	req := func(id string, ts int64, m, effort string, in int64, dur *int64) model.Request {
		r := rq(id, sid, ts, m, in, 0, 0, 0)
		r.Effort, r.DurationMS = effort, dur
		return r
	}
	failed := req("e2", base+2*minute, "m1", "high", 0, nil)
	failed.ErrorType = model.ErrRateLimit
	b.Requests = []model.Request{
		req("e1", base+minute, "m1", "high", 1_000_000, i64(100)),
		failed,
		req("e3", base+3*minute, "m1", "low", 2_000_000, i64(300)),
		req("e4", base+4*minute, "m1", "", 500_000, i64(200)),
		req("e5", base+5*minute, "unpriced", "low", 100, nil),
	}
	b.Turns = []model.Turn{{ID: "turn", SessionID: sid, Agent: model.AgentClaudeCode, StartedAt: base, DurationMS: i64(9000),
		Model: "m1", Origin: model.OriginHuman, Ended: model.TurnCompleted}}
	b.ToolCalls = []model.ToolCall{{ID: "tool", SessionID: sid, TS: base, Name: "Bash", Kind: model.ToolExec, Model: "m1",
		Origin: model.OriginHuman, OK: bptr(false)}}
	applyOK(t, s, b)

	// The range is whole hours, where other groups read rollups.
	f := Filter{From: base, To: base + hourMS}
	rows, err := s.Table(ctx, TableQuery{Filter: f, Group: GroupEffort})
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		key                        string
		cost                       float64
		requests, errors, unpriced int64
		input                      int64
		p50                        int64
	}
	wants := []want{{"low", 2, 2, 0, 1, 2_000_100, 300}, {"high", 1, 1, 1, 0, 1_000_000, 100}, {"", 0.5, 1, 0, 0, 500_000, 200}}
	if len(rows) != len(wants) {
		t.Fatalf("rows = %+v", rows)
	}
	for i, w := range wants {
		g := rows[i]
		if g.Key != w.key || g.Name != w.key || !near(g.CostUSD, w.cost) || g.Requests != w.requests || g.APIErrors == nil ||
			*g.APIErrors != w.errors || g.UnpricedRequests != w.unpriced || g.Tokens.Input != w.input || !eqPtr(g.RequestP50MS, i64(w.p50)) ||
			g.ToolFailures != 0 || g.Turns != 0 || g.TurnP50MS != nil || g.TTFTP50MS != nil {
			t.Errorf("row %d = %s %s, want %+v", i, g.Key, fmtTotals(g.Totals), w)
		}
	}

	got, err := s.Series(ctx, SeriesQuery{Filter: f, Measure: MeasureRequests, Group: GroupEffort, Bucket: BucketHour})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Series) != 3 || got.Series[0].Key != "low" || *got.Series[0].Values[0] != 2 || got.Series[1].Key != "" ||
		*got.Series[1].Values[0] != 1 || got.Series[2].Key != "high" || *got.Series[2].Values[0] != 1 {
		t.Errorf("requests by effort = %+v", got.Series)
	}
	got, err = s.Series(ctx, SeriesQuery{Filter: f, Measure: MeasureCost, Group: GroupEffort, Bucket: BucketDay})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Series) != 3 || got.Series[0].Key != "low" || !near(*got.Series[0].Values[0], 2) {
		t.Errorf("cost by effort = %+v", got.Series)
	}
	got, err = s.Series(ctx, SeriesQuery{Filter: f, Measure: MeasureTokens, TokenType: TokenInput, Group: GroupEffort, Bucket: BucketHour})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Series) != 3 || got.Series[0].Key != "low" || *got.Series[0].Values[0] != 2_000_100 {
		t.Errorf("input tokens by effort = %+v", got.Series)
	}
}

// ---------------------------------------------------------------- errors

func TestStatsBadQueries(t *testing.T) {
	ctx := context.Background()
	s := statsStore(t)
	r := Filter{From: base, To: base + day}
	for i, f := range []Filter{{}, {To: base}, {From: base}, {From: base, To: base}, {From: base, To: base - 1}} {
		if _, err := s.Heads(ctx, f); !errors.Is(err, ErrBadQuery) {
			t.Errorf("heads %d: %v", i, err)
		}
	}
	for i, q := range []StatsQuery{
		{Filter: r},
		{Filter: r, Bucket: "month"},
		{Filter: r, Bucket: BucketDay, TZ: "Mars/Olympus"},
		{Filter: Filter{To: base}, Bucket: BucketDay},
		{Filter: Filter{From: base, To: base}, Bucket: BucketDay},
		{Filter: Filter{From: base, To: base + 100*day}, Bucket: Bucket5Min},
	} {
		if _, err := s.CacheStats(ctx, q); !errors.Is(err, ErrBadQuery) {
			t.Errorf("cache %d: %v", i, err)
		}
		if _, err := s.ContextStats(ctx, q); !errors.Is(err, ErrBadQuery) {
			t.Errorf("context %d: %v", i, err)
		}
	}
	for i, q := range []SeriesQuery{
		{Measure: MeasureRequests, Group: GroupTokenType},
		{Measure: MeasureErrors, Group: GroupTokenType},
		{Measure: MeasureTurnP50, Group: GroupTokenType},
		{Measure: MeasureTokens, Group: GroupTokenType, TokenType: TokenInput},
		{Measure: MeasureErrors, Group: GroupEffort},
		{Measure: MeasureToolFailures, Group: GroupEffort},
		{Measure: MeasureTurnP50, Group: GroupEffort},
	} {
		q.Filter, q.Bucket = r, BucketHour
		if _, err := s.Series(ctx, q); !errors.Is(err, ErrBadQuery) {
			t.Errorf("series %d: %v", i, err)
		}
	}
	if _, err := s.Table(ctx, TableQuery{Filter: Filter{From: 10, To: 5}, Group: GroupTokenType}); !errors.Is(err, ErrBadQuery) {
		t.Errorf("token_type table with a reversed range: %v", err)
	}
}

// -------------------------------------------------------------- ModelStats

func TestModelStats(t *testing.T) {
	ctx := context.Background()
	s := statsStore(t)
	from := base + day
	b := Batch{Projects: statsProjects, Sessions: []model.Session{
		sess("claude-code:a", "", "/w/a", "/a.jsonl", from, from),
		sess("codex:c", "", "/w/b", "/c.jsonl", from, from),
	}}
	add := func(id, sid, m, effort string, in, out, cr, cw int64) *model.Request {
		r := rq(id, sid, from+hourMS, m, in, out, cr, cw)
		r.Effort = effort
		b.Requests = append(b.Requests, r)
		return &b.Requests[len(b.Requests)-1]
	}
	add("a1", "claude-code:a", "m1", "high", 1_000_000, 0, 0, 0)                          // $1
	add("a2", "claude-code:a", "m1", "high", 1_000_000, 0, 0, 0)                          // $1
	add("a3", "claude-code:a", "m1", "", 0, 1_000_000, 0, 0)                              // $2
	add("a4", "claude-code:a", "m2", "low", 100, 200, 300, 400)                           // tiny
	add("a5", "claude-code:a", "unpriced", "low", 10, 20, 30, 40)                         // no price
	add("c1", "codex:c", "m1", "high", 2_000_000, 0, 0, 0)                                // $2, another agent
	add("c2", "codex:c", "m2", "low", 100, 200, 300, 400)                                 // same as a4
	add("x1", "claude-code:a", "m1", "high", 0, 0, 0, 0).ErrorType = model.ErrRateLimit   // failed: left out
	add("x2", "claude-code:a", "m1", "high", 5_000_000, 0, 0, 0).Kind = model.KindAdvisor // not a model request
	late := add("x3", "claude-code:a", "m1", "high", 5_000_000, 0, 0, 0)                  // outside the period
	late.TS = from + 2*day
	for i := range b.Requests {
		b.Requests[i].CostUSD = testPricer(b.Requests[i])
	}
	applyOK(t, s, b)

	got, err := s.ModelStats(ctx, Filter{From: from, To: from + day})
	if err != nil {
		t.Fatal(err)
	}
	want := []ModelEffortRow{
		{Agent: "claude-code", Model: "m1", Effort: "", Requests: 1, CostUSD: 2, InputSideTokens: 0, OutputTokens: 1_000_000},
		{Agent: "codex", Model: "m1", Effort: "high", Requests: 1, CostUSD: 2, InputSideTokens: 2_000_000},
		{Agent: "claude-code", Model: "m1", Effort: "high", Requests: 2, CostUSD: 2, InputSideTokens: 2_000_000},
		{Agent: "claude-code", Model: "m2", Effort: "low", Requests: 1, CostUSD: 0.00103, InputSideTokens: 800, OutputTokens: 200},
		{Agent: "codex", Model: "m2", Effort: "low", Requests: 1, CostUSD: 0.00103, InputSideTokens: 800, OutputTokens: 200},
		{Agent: "claude-code", Model: "unpriced", Effort: "low", Requests: 1, Unpriced: 1, InputSideTokens: 80, OutputTokens: 20},
	}
	// Equal costs of $2 tie-break on requests (2 first), then the model, the
	// effort ("" before "high") and the agent.
	want[0], want[1], want[2] = want[2], want[0], want[1]
	if len(got) != len(want) {
		t.Fatalf("rows = %+v", got)
	}
	for i := range want {
		g, w := got[i], want[i]
		w.CostUSD, g.CostUSD = 0, 0
		if g != w || !near(got[i].CostUSD, want[i].CostUSD) {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	// a4 and c2 cost the same tiny amount and tie down to the agent.
	if got[3].Agent != "claude-code" || got[4].Agent != "codex" || got[3].CostUSD != got[4].CostUSD {
		t.Errorf("tie on everything but the agent: %+v %+v", got[3], got[4])
	}

	got, err = s.ModelStats(ctx, Filter{From: from, To: from + day, Agent: model.AgentCodex, Model: "m2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Agent != "codex" || got[0].Model != "m2" {
		t.Errorf("filtered rows = %+v", got)
	}
	got, err = s.ModelStats(ctx, Filter{From: from + 3*day, To: from + 4*day})
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("empty period: %v %v", got, err)
	}
}

// --------------------------------------------------------------- ToolStats

func TestToolStats(t *testing.T) {
	ctx := context.Background()
	s := statsStore(t)
	from := base + day
	b := Batch{Projects: statsProjects, Sessions: []model.Session{
		sess("claude-code:p", "", "/w/a", "/p.jsonl", from-day, from),
		sess("claude-code:p/sub", "claude-code:p", "/w/b", "/p/sub.jsonl", from, from),
		sess("claude-code:q", "", "/w/b", "/q.jsonl", from, from),
		sess("codex:c", "", "/w/b", "/c.jsonl", from, from),
	}}
	n := 0
	call := func(sid, name, kind string, ok *bool, hash string, chars int, dur *int64) *model.ToolCall {
		n++
		b.ToolCalls = append(b.ToolCalls, model.ToolCall{ID: fmt.Sprintf("c%d", n), SessionID: sid, TS: from + int64(n)*minute,
			Name: name, Kind: kind, Origin: model.OriginHuman, OK: ok, InputHash: hash, ResultChars: chars, DurationMS: dur, SrcOff: 1})
		return &b.ToolCalls[len(b.ToolCalls)-1]
	}
	fail, pass := bptr(false), bptr(true)
	// The same call failing twice in p and once in its subagent: one loop of 3.
	call("claude-code:p", "Bash", model.ToolExec, fail, "h1", 0, i64(100))
	call("claude-code:p", "Bash", model.ToolExec, fail, "h1", 0, i64(300))
	call("claude-code:p/sub", "Bash", model.ToolExec, fail, "h1", 0, i64(200))
	// Twice is not a loop, and neither is another session's or the period
	// before's same call.
	call("claude-code:p", "Bash", model.ToolExec, fail, "h2", 0, nil)
	call("claude-code:p", "Bash", model.ToolExec, fail, "h2", 0, nil)
	call("claude-code:q", "Bash", model.ToolExec, fail, "h2", 0, nil)
	call("claude-code:p", "Bash", model.ToolExec, fail, "h2", 0, nil).TS = from - hourMS
	// Without an input hash, failures never form a loop.
	for range 3 {
		call("claude-code:p", "Bash", model.ToolExec, fail, "", 0, nil)
	}
	call("claude-code:p", "Bash", model.ToolExec, pass, "", LargeResultChars, nil)
	call("claude-code:p", "Bash", model.ToolExec, pass, "", LargeResultChars-1, nil)
	call("claude-code:p", "Bash", model.ToolExec, nil, "", 50_000, nil) // outcome unknown
	// Codex's exec is a row of its own, with its own loop.
	for range 3 {
		call("codex:c", "exec", model.ToolExec, fail, "h1", 30_000, nil)
	}
	// Read: 25 outcomes, 5 failures, so a failure rate.
	for i := range 25 {
		ok := pass
		if i < 5 {
			ok = fail
		}
		call("claude-code:q", "Read", model.ToolRead, ok, "r", 10, i64(int64(i)))
	}
	call("claude-code:q", "Read", model.ToolRead, pass, "", 10, nil).Origin = model.OriginAutomation
	applyOK(t, s, b)

	f := Filter{From: from, To: from + day}
	got, err := s.ToolStats(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("rows = %+v", got)
	}
	read, bash, exec := got[0], got[1], got[2]
	if read.Name != "Read" || read.Agent != "claude-code" || read.Kind != model.ToolRead || read.Calls != 26 || read.Outcomes != 26 ||
		read.Failures != 5 || fmtF(read.FailureRate) != fmt.Sprint(5.0*100/26) || read.LoopFailures != 5 || read.Timed != 25 ||
		fmtI(read.P50MS) != "12" || read.ResultChars != 260 || read.LargeResults != 0 {
		t.Errorf("Read = %+v rate %s p50 %s", read, fmtF(read.FailureRate), fmtI(read.P50MS))
	}
	if bash.Name != "Bash" || bash.Kind != model.ToolExec || bash.Calls != 12 || bash.Outcomes != 11 || bash.Failures != 9 ||
		bash.FailureRate != nil || bash.LoopFailures != 3 || bash.Timed != 3 || fmtI(bash.P50MS) != "200" ||
		bash.ResultChars != 2*LargeResultChars-1+50_000 || bash.LargeResults != 2 {
		t.Errorf("Bash = %+v p50 %s", bash, fmtI(bash.P50MS))
	}
	if exec.Agent != "codex" || exec.Name != "exec" || exec.Calls != 3 || exec.Failures != 3 || exec.LoopFailures != 3 ||
		exec.Timed != 0 || exec.P50MS != nil || exec.LargeResults != 3 {
		t.Errorf("exec = %+v", exec)
	}

	// Filters apply to the calls that loops are counted from: without the
	// subagent, whose project is another, p's loop is a failure short.
	ps, err := s.Projects(ctx)
	if err != nil || len(ps) != 2 || ps[0].Name != "alpha" {
		t.Fatalf("projects = %+v %v", ps, err)
	}
	got, err = s.ToolStats(ctx, Filter{From: from, To: from + day, ProjectID: ps[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "Bash" || got[0].Failures != 7 || got[0].LoopFailures != 0 {
		t.Errorf("alpha rows = %+v", got)
	}
	got, err = s.ToolStats(ctx, Filter{From: from, To: from + day, Origin: string(model.OriginAutomation)})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "Read" || got[0].Calls != 1 {
		t.Errorf("automation rows = %+v", got)
	}
	got, err = s.ToolStats(ctx, Filter{From: from, To: from + day, Agent: model.AgentCodex})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "exec" || got[0].LoopFailures != 3 {
		t.Errorf("codex rows = %+v", got)
	}
	got, err = s.ToolStats(ctx, Filter{From: from + 3*day, To: from + 4*day})
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("empty period: %v %v", got, err)
	}
}

func TestPhase2BadQueries(t *testing.T) {
	ctx := context.Background()
	s := statsStore(t)
	r := Filter{From: base, To: base + day}
	for i, f := range []Filter{{}, {To: base}, {From: base}, {From: base, To: base}, {From: base, To: base - 1}} {
		if _, err := s.ModelStats(ctx, f); !errors.Is(err, ErrBadQuery) {
			t.Errorf("models %d: %v", i, err)
		}
		if _, err := s.ToolStats(ctx, f); !errors.Is(err, ErrBadQuery) {
			t.Errorf("tools %d: %v", i, err)
		}
	}
	for i, q := range []StatsQuery{
		{Filter: r},
		{Filter: r, Bucket: "month"},
		{Filter: r, Bucket: BucketDay, TZ: "Mars/Olympus"},
		{Filter: Filter{To: base}, Bucket: BucketDay},
		{Filter: Filter{From: base, To: base}, Bucket: BucketDay},
		{Filter: Filter{From: base, To: base + 100*day}, Bucket: Bucket5Min},
	} {
		if _, err := s.TurnStats(ctx, q); !errors.Is(err, ErrBadQuery) {
			t.Errorf("turns %d: %v", i, err)
		}
		if _, err := s.ErrorStats(ctx, q); !errors.Is(err, ErrBadQuery) {
			t.Errorf("errors %d: %v", i, err)
		}
		if _, err := s.OutputStats(ctx, q); !errors.Is(err, ErrBadQuery) {
			t.Errorf("output %d: %v", i, err)
		}
	}
}
