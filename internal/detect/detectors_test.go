package detect

import (
	"fmt"
	"testing"
)

// ---- cache_rebuild ----

func TestCacheRebuildThreshold(t *testing.T) {
	f := newFixture(t)
	f.session(S{ID: "a", Started: at("2026-11-15 08:00")})
	f.req(R{S: "a", TS: at("2026-11-15 08:00")})
	f.req(R{S: "a", TS: at("2026-11-15 09:00"), CW: 100_000})
	f.req(R{S: "a", TS: at("2026-11-15 10:00"), CW: 100_000})
	if r := f.current(CacheRebuild); r.hit || *r.metric != 2 {
		t.Fatalf("two rebuilds: hit=%v metric=%v, want not hit, 2", r.hit, *r.metric)
	}
	f.req(R{S: "a", TS: at("2026-11-15 11:00"), CW: 100_000})
	if r := f.current(CacheRebuild); !r.hit || *r.metric != 3 {
		t.Fatalf("three rebuilds: hit=%v metric=%v, want hit, 3", r.hit, *r.metric)
	}
}

func TestCacheRebuildRules(t *testing.T) {
	f := newFixture(t)
	// Gaps, test-premium (cache write $12.50, cache read $1 per million).
	// Exactly 60 minutes is a long idle: 100k × 11.5 = $1.15. A millisecond
	// short of it is a short idle: 40k × 11.5 = $0.46. Exactly 5 minutes is
	// still short: 20k × 11.5 = $0.23. A millisecond short of that is a
	// rebuild without an idle gap, which this detector does not count.
	f.session(S{ID: "gap", Started: at("2026-11-15 08:00")})
	f.req(R{S: "gap", TS: at("2026-11-15 08:00")})
	f.req(R{S: "gap", TS: at("2026-11-15 09:00"), CW: 100_000})
	f.req(R{S: "gap", TS: at("2026-11-15 09:59:59.999"), CW: 40_000})
	f.req(R{S: "gap", TS: at("2026-11-15 10:04:59.999"), CW: 20_000})
	f.req(R{S: "gap", TS: at("2026-11-15 10:09:59.998"), CW: 30_000})

	// Size. Exactly half the input side missed: a rebuild, 30k × 11.5 =
	// $0.345. One cache-read token more and it is under half. 19,999 missed
	// tokens are too few. Uncached input counts as missed: 20k × (10 − 1) = $0.18.
	f.session(S{ID: "share", Started: at("2026-11-15 08:00")})
	f.req(R{S: "share", TS: at("2026-11-15 08:00")})
	f.req(R{S: "share", TS: at("2026-11-15 10:00"), CR: 30_000, CW: 30_000})
	f.req(R{S: "share", TS: at("2026-11-15 12:00"), CR: 30_001, CW: 30_000})
	f.req(R{S: "share", TS: at("2026-11-15 14:00"), CW: 19_999})
	f.req(R{S: "share", TS: at("2026-11-15 16:00"), In: 20_000})

	// Codex counts; it misses through uncached input: 50k × (1 − 0.1) = $0.045.
	f.session(S{ID: "cx", Agent: "codex", Started: at("2026-11-15 08:00")})
	f.req(R{S: "cx", Model: "test-cheap", TS: at("2026-11-15 08:00"), In: 5_000})
	f.req(R{S: "cx", Model: "test-cheap", TS: at("2026-11-15 08:30"), In: 50_000, CR: 10_000})

	// A subagent's rebuild, shown on the parent, with 50k of its 150k written
	// to the 1-hour tier: 100k × 12.5 + 50k × 20 − 150k × 1 = $2.10.
	f.session(S{ID: "p2", Started: at("2026-11-15 07:00")})
	f.session(S{ID: "p2/sub", Parent: "p2", Started: at("2026-11-15 08:00")})
	f.req(R{S: "p2/sub", Origin: "subagent", TS: at("2026-11-15 08:00")})
	f.req(R{S: "p2/sub", Origin: "subagent", TS: at("2026-11-15 09:30"), CW: 150_000, CW1h: 50_000})

	// An unpriced model counts but costs nothing.
	f.session(S{ID: "s3", Started: at("2026-11-15 08:00")})
	f.req(R{S: "s3", Model: "no-such-model", TS: at("2026-11-15 08:00")})
	f.req(R{S: "s3", Model: "no-such-model", TS: at("2026-11-15 10:00"), CW: 300_000})

	// An error in between does not break the idle gap: 200k × 11.5 = $2.30.
	f.session(S{ID: "s5", Started: at("2026-11-15 08:00")})
	f.turn(T{ID: "s5-t1", S: "s5", TS: at("2026-11-15 08:00")})
	f.turn(T{ID: "s5-t2", S: "s5", TS: at("2026-11-15 09:05")})
	f.req(R{S: "s5", Turn: "s5-t1", TS: at("2026-11-15 08:00")})
	f.req(R{S: "s5", Turn: "s5-t1", TS: at("2026-11-15 08:30"), Err: "server_error"})
	f.req(R{S: "s5", Turn: "s5-t2", TS: at("2026-11-15 09:05"), CW: 200_000})

	// The previous request is in the previous window: 120k × (1.25 − 0.1) = $0.138.
	f.session(S{ID: "s6", Started: at("2026-11-11 23:00")})
	f.req(R{S: "s6", Model: "test-cheap", TS: at("2026-11-11 23:30")})
	f.req(R{S: "s6", Model: "test-cheap", TS: at("2026-11-12 00:40"), CW: 120_000})

	// The first request of a session starts it, however large.
	f.session(S{ID: "first", Started: at("2026-11-15 08:00")})
	f.req(R{S: "first", TS: at("2026-11-15 08:00"), CW: 500_000})

	// Older windows.
	f.session(S{ID: "old", Started: at("2026-10-25 08:00")})
	f.req(R{S: "old", TS: at("2026-10-25 08:00")})
	f.req(R{S: "old", TS: at("2026-10-25 09:00"), CW: 100_000})
	f.req(R{S: "old", TS: at("2026-11-08 08:00")})
	f.req(R{S: "old", TS: at("2026-11-08 10:00"), CW: 100_000})

	checkMetrics(t, f.metrics(CacheRebuild), 1, 0, 1, 10)
	r := f.current(CacheRebuild)
	if !r.hit {
		t.Error("not hit")
	}
	checkParams(t, r.params, map[string]float64{"count": 10, "tokens": 1_030_000, "long": 7, "short": 3})
	if want := 1.15 + 0.46 + 0.23 + 0.345 + 0.18 + 0.045 + 2.10 + 2.30 + 0.138; r.impact.Kind != ImpactConfirmed || !near(r.impact.USD, want) {
		t.Errorf("impact = %+v, want confirmed $%v", r.impact, want)
	}
	checkEvidence(t, r.evidence,
		ev{"s3", 0, 300_000}, ev{"s5", 2, 200_000}, ev{"p2", 0, 150_000}, ev{"s6", 0, 120_000}, ev{"gap", 0, 100_000})
	if r.evidence[1].TS != at("2026-11-15 09:05") {
		t.Errorf("evidence ts = %d, want the rebuilding request", r.evidence[1].TS)
	}
}

// A row in a subagent session points at the top-level session with turn 0;
// a row in the top-level session keeps its index.
func TestEvidenceTurnInSubagent(t *testing.T) {
	f := newFixture(t)
	f.session(S{ID: "p", Started: at("2026-11-15 07:00")})
	f.turn(T{ID: "p-t1", S: "p", TS: at("2026-11-15 07:00")})
	f.turn(T{ID: "p-t2", S: "p", TS: at("2026-11-15 09:00")})
	f.req(R{S: "p", Turn: "p-t1", TS: at("2026-11-15 07:00")})
	f.req(R{S: "p", Turn: "p-t2", TS: at("2026-11-15 09:00"), CW: 200_000})
	f.session(S{ID: "p/sub", Parent: "p", Started: at("2026-11-15 08:00")})
	f.turn(T{ID: "sub-t1", S: "p/sub", Origin: "subagent", TS: at("2026-11-15 08:00")})
	f.turn(T{ID: "sub-t2", S: "p/sub", Origin: "subagent", TS: at("2026-11-15 09:30")})
	f.req(R{S: "p/sub", Turn: "sub-t1", Origin: "subagent", TS: at("2026-11-15 08:00")})
	f.req(R{S: "p/sub", Turn: "sub-t2", Origin: "subagent", TS: at("2026-11-15 09:30"), CW: 300_000})
	checkEvidence(t, f.current(CacheRebuild).evidence, ev{"p", 0, 300_000}, ev{"p", 2, 200_000})
}

// ---- premium_readonly ----

func (f *fixture) mkTurn(sid, id string, ts int64, model, origin string, out int, cost float64, kinds ...string) {
	f.t.Helper()
	f.turn(T{ID: id, S: sid, Model: model, Origin: origin, TS: ts})
	f.req(R{S: sid, Turn: id, TS: ts, Model: model, Origin: origin, Out: out, Cost: usd(cost)})
	for i, k := range kinds {
		f.tool(C{S: sid, Turn: id, Kind: k, TS: ts + int64(i+1)*1000})
	}
}

func premiumFixture(t *testing.T, readonly, other int) *fixture {
	f := newFixture(t)
	start := at("2026-11-13 08:00")
	f.session(S{ID: "p", Started: start})
	f.req(R{S: "p", TS: start, Cost: usd(100)})
	ts := start + minute
	for i := range readonly {
		f.mkTurn("p", fmt.Sprintf("ro%d", i), ts, "test-premium", "human", 100, 0.1, "read", "search")
		ts += minute
	}
	for i := range other {
		f.mkTurn("p", fmt.Sprintf("x%d", i), ts, "test-premium", "human", 100, 0.1, "read", "edit")
		ts += minute
	}
	return f
}

func TestPremiumReadonlyThreshold(t *testing.T) {
	if r := premiumFixture(t, 12, 29).current(PremiumReadonly); r.hit {
		t.Errorf("12 of 41 (%.2f%%) hit", *r.metric)
	}
	r := premiumFixture(t, 12, 28).current(PremiumReadonly)
	if !r.hit || !near(*r.metric, 30) {
		t.Errorf("12 of 40: hit=%v metric=%v, want hit at 30%%", r.hit, fmtPtr(r.metric))
	}
	checkParams(t, r.params, map[string]float64{"count": 12, "share": 30, "cost": 1.2})
	if r.impact.Kind != ImpactEstimated || !near(r.impact.Low, 0.12) || !near(r.impact.High, 0.30) {
		t.Errorf("impact = %+v, want 0.12 to 0.30", r.impact)
	}
	if r.labels["model"] != "test-premium" {
		t.Errorf("model = %q", r.labels["model"])
	}
	if r := premiumFixture(t, 9, 0).current(PremiumReadonly); r.hit {
		t.Error("9 read-only turns hit")
	}
	if r := premiumFixture(t, 10, 0).current(PremiumReadonly); !r.hit {
		t.Error("10 read-only turns of 10 not hit")
	}
}

func TestPremiumReadonlyRules(t *testing.T) {
	f := newFixture(t)
	start := at("2026-11-14 08:00")
	f.session(S{ID: "m", Started: start})
	// Cost shares: test-ultra has the highest output price but stays under 5%.
	f.req(R{S: "m", TS: start, Model: "test-premium", Cost: usd(50)})
	f.req(R{S: "m", TS: start, Model: "test-ultra", Cost: usd(4.9)})
	f.req(R{S: "m", TS: start, Model: "test-cheap", Cost: usd(45)})

	f.turn(T{ID: "none", S: "m", TS: at("2026-11-14 08:50")})                                         // no tool call: not in the denominator
	f.mkTurn("m", "ro2", at("2026-11-14 09:00"), "test-premium", "human", 100, 0.3, "read", "search") // read-only
	f.mkTurn("m", "ro1", at("2026-11-14 09:10"), "test-premium", "human", 1999, 0.5, "read")          // read-only, just under 2,000 output
	f.mkTurn("m", "big", at("2026-11-14 09:20"), "test-premium", "human", 2000, 0.7, "read")          // 2,000 output: not read-only
	f.mkTurn("m", "edit", at("2026-11-14 09:30"), "test-premium", "human", 10, 0.9, "read", "edit")   // an edit: not read-only
	f.mkTurn("m", "cheap", at("2026-11-14 09:40"), "test-cheap", "human", 10, 0.1, "read")            // another model
	f.session(S{ID: "m/sub", Parent: "m", Started: at("2026-11-14 09:00")})
	f.mkTurn("m/sub", "sub", at("2026-11-14 09:01"), "test-premium", "subagent", 10, 0.2, "read") // subagent turn: excluded

	// The oldest window: one read-only turn of one.
	f.session(S{ID: "o", Started: at("2026-10-23 08:00")})
	f.req(R{S: "o", TS: at("2026-10-23 08:00"), Cost: usd(10)})
	f.mkTurn("o", "o1", at("2026-10-23 09:00"), "test-premium", "human", 10, 0.1, "read")

	checkMetrics(t, f.metrics(PremiumReadonly), 100, nil, nil, 50)
	r := f.current(PremiumReadonly)
	if r.hit {
		t.Error("2 read-only turns hit")
	}
	if r.labels["model"] != "test-premium" {
		t.Errorf("model = %q, want test-premium", r.labels["model"])
	}
	checkParams(t, r.params, map[string]float64{"count": 2, "share": 50, "cost": 0.8})
	if !near(r.impact.Low, 0.08) || !near(r.impact.High, 0.2) {
		t.Errorf("impact = %+v, want 0.08 to 0.20", r.impact)
	}
	checkEvidence(t, r.evidence, ev{"m", 3, 0.5}, ev{"m", 2, 0.3})
}

func TestPremiumModelShareRule(t *testing.T) {
	cases := []struct {
		ultra, premium float64
		want           string
		metric         *float64
	}{
		{5, 95, "test-ultra", nil},              // exactly 5%: eligible, and the highest output price; it has no turns
		{4.99, 95.01, "test-premium", usd(100)}, // just under: the next highest
	}
	for _, c := range cases {
		f := newFixture(t)
		start := at("2026-11-14 08:00")
		f.session(S{ID: "m", Started: start})
		f.req(R{S: "m", TS: start, Model: "test-ultra", Cost: usd(c.ultra)})
		f.req(R{S: "m", TS: start, Model: "test-premium", Cost: usd(c.premium)})
		f.mkTurn("m", "t", start+minute, "test-premium", "human", 10, 0, "read")
		r := f.current(PremiumReadonly)
		if r.labels["model"] != c.want {
			t.Errorf("ultra $%v: model = %q, want %q", c.ultra, r.labels["model"], c.want)
		}
		if fmtPtr(r.metric) != fmtPtr(c.metric) {
			t.Errorf("ultra $%v: metric = %v, want %v", c.ultra, fmtPtr(r.metric), fmtPtr(c.metric))
		}
	}

	// An unpriced model cannot be the premium one, whatever its share.
	f := newFixture(t)
	start := at("2026-11-14 08:00")
	f.session(S{ID: "m", Started: start})
	f.req(R{S: "m", TS: start, Model: "no-such-model", Cost: usd(80)})
	f.req(R{S: "m", TS: start, Model: "test-cheap", Cost: usd(20)})
	if r := f.current(PremiumReadonly); r.labels["model"] != "test-cheap" {
		t.Errorf("model = %q, want test-cheap", r.labels["model"])
	}
	// No cost at all: no model, nothing to measure.
	if r := newFixture(t).current(PremiumReadonly); r.metric != nil || r.labels["model"] != "" {
		t.Errorf("empty: metric %v model %q", fmtPtr(r.metric), r.labels["model"])
	}
}

// ---- context_pressure ----

func TestContextPressure(t *testing.T) {
	f := newFixture(t)
	f.session(S{ID: "c1", Started: at("2026-11-14 08:00")})
	f.session(S{ID: "c1/sub", Parent: "c1", Started: at("2026-11-14 08:00")})
	f.compaction("c1", at("2026-11-14 10:00"))
	f.compaction("c1/sub", at("2026-11-14 11:00")) // counts for the parent
	f.session(S{ID: "c2", Started: at("2026-11-14 08:00")})
	f.compaction("c2", at("2026-11-14 10:00"))
	f.session(S{ID: "c4", Started: at("2026-11-01 08:00")})
	f.compaction("c4", at("2026-11-01 10:00"))
	f.compaction("c4", at("2026-11-01 11:00"))

	r := f.current(ContextPressure)
	if r.hit || *r.metric != 1 {
		t.Fatalf("one session: hit=%v metric=%v", r.hit, *r.metric)
	}

	f.session(S{ID: "c3", Started: at("2026-11-11 08:00")})
	f.compaction("c3", at("2026-11-12 00:00")) // the window start is inside
	f.compaction("c3", at("2026-11-15 10:00"))
	f.compaction("c3", at("2026-11-16 10:00"))
	f.compaction("c3", at("2026-11-19 00:00")) // the window end is outside
	checkMetrics(t, f.metrics(ContextPressure), 0, 1, 0, 2)
	r = f.current(ContextPressure)
	if !r.hit {
		t.Error("two sessions not hit")
	}
	checkParams(t, r.params, map[string]float64{"count": 2})
	checkEvidence(t, r.evidence, ev{"c3", 0, 3}, ev{"c1", 0, 2})
	if r.evidence[0].TS != at("2026-11-16 10:00") {
		t.Errorf("ts = %d, want the latest compaction", r.evidence[0].TS)
	}
}

// ---- large_command_output ----

func TestLargeCommandOutput(t *testing.T) {
	f := newFixture(t)
	f.session(S{ID: "l1", Started: at("2026-11-14 08:00")})
	f.turn(T{ID: "l1-t1", S: "l1", TS: at("2026-11-14 09:00")})
	f.turn(T{ID: "l1-t2", S: "l1", TS: at("2026-11-14 09:30")})
	f.tool(C{S: "l1", Kind: "exec", Chars: 19_999, TS: at("2026-11-14 09:31")})
	f.tool(C{S: "l1", Kind: "read", Chars: 50_000, TS: at("2026-11-14 09:32")})
	f.tool(C{S: "l1", Turn: "l1-t2", Kind: "exec", Chars: 20_000, TS: at("2026-11-14 09:33")})
	f.session(S{ID: "l1/sub", Parent: "l1", Started: at("2026-11-14 10:00")})
	for i := range 8 {
		f.tool(C{S: "l1/sub", Kind: "exec", Chars: 21_000, TS: at("2026-11-14 10:00") + int64(i)*minute})
	}
	f.tool(C{S: "l1", Kind: "exec", Chars: 30_000, TS: at("2026-10-23 10:00")})
	// Codex exec calls never count, whatever their size.
	f.session(S{ID: "cx", Agent: "codex", Started: at("2026-11-14 08:00")})
	f.session(S{ID: "cx/sub", Agent: "codex", Parent: "cx", Started: at("2026-11-14 08:00")})
	for i := range 3 {
		f.tool(C{S: "cx", Name: "exec", Kind: "exec", Chars: 500_000, TS: at("2026-11-14 11:00") + int64(i)*minute})
		f.tool(C{S: "cx/sub", Name: "exec", Kind: "exec", Chars: 20_000, TS: at("2026-11-14 12:00") + int64(i)*minute})
	}

	if r := f.current(LargeCommandOutput); r.hit || *r.metric != 9 {
		t.Fatalf("nine: hit=%v metric=%v", r.hit, *r.metric)
	}
	f.tool(C{S: "l1", Turn: "l1-t1", Name: "exec_command", Kind: "exec", Chars: 30_000, TS: at("2026-11-14 09:05")})
	checkMetrics(t, f.metrics(LargeCommandOutput), 1, 0, 0, 10)
	r := f.current(LargeCommandOutput)
	if !r.hit {
		t.Error("ten not hit")
	}
	checkParams(t, r.params, map[string]float64{"count": 10, "chars": 20_000 + 8*21_000 + 30_000})
	checkEvidence(t, r.evidence, ev{"l1", 1, 30_000}, ev{"l1", 0, 21_000}, ev{"l1", 0, 21_000}, ev{"l1", 0, 21_000}, ev{"l1", 0, 21_000})
	if r.evidence[0].Label != "exec_command" || r.evidence[1].Label != "Bash" {
		t.Errorf("labels = %q, %q", r.evidence[0].Label, r.evidence[1].Label)
	}
}

// ---- tool_failure_loop ----

func TestToolFailureLoop(t *testing.T) {
	f := newFixture(t)
	f.session(S{ID: "f1", Started: at("2026-11-14 08:00")})
	f.session(S{ID: "f1/sub", Parent: "f1", Started: at("2026-11-14 08:00")})
	f.turn(T{ID: "f1/sub-t1", S: "f1/sub", Origin: "subagent", TS: at("2026-11-14 10:04")})
	f.tool(C{S: "f1", Kind: "exec", Hash: "h1", Fail: true, TS: at("2026-11-14 10:00")})
	f.tool(C{S: "f1", Kind: "exec", Hash: "h1", Fail: true, TS: at("2026-11-14 10:01")})
	f.tool(C{S: "f1", Kind: "exec", Hash: "h2", Fail: true, TS: at("2026-11-14 10:02")})
	f.tool(C{S: "f1", Kind: "exec", Hash: "h1", TS: at("2026-11-14 10:03")})
	f.tool(C{S: "f1", Kind: "exec", Hash: "h1", Unknown: true, TS: at("2026-11-14 10:03")})
	for i := range 3 {
		f.tool(C{S: "f1", Kind: "exec", Fail: true, TS: at("2026-11-14 11:00") + int64(i)*minute}) // no input hash
	}
	f.tool(C{S: "f1", Kind: "exec", Hash: "h1", Fail: true, TS: at("2026-11-11 10:00")}) // previous window
	if r := f.current(ToolFailureLoop); r.hit || *r.metric != 0 {
		t.Fatalf("no loop yet: hit=%v metric=%v", r.hit, *r.metric)
	}

	// The third failure comes from the subagent and completes the loop.
	f.tool(C{S: "f1/sub", Turn: "f1/sub-t1", Kind: "exec", Hash: "h1", Fail: true, TS: at("2026-11-14 10:05")})
	f.session(S{ID: "f2", Started: at("2026-11-15 08:00")})
	for i := range 4 {
		f.tool(C{S: "f2", Kind: "read", Hash: "h9", Fail: true, TS: at("2026-11-15 09:00") + int64(i)*minute})
	}
	f.session(S{ID: "f3", Started: at("2026-11-01 08:00")})
	for i := range 3 {
		f.tool(C{S: "f3", Kind: "read", Hash: "h9", Fail: true, TS: at("2026-11-01 09:00") + int64(i)*minute})
	}
	checkMetrics(t, f.metrics(ToolFailureLoop), 0, 1, 0, 2)
	r := f.current(ToolFailureLoop)
	if !r.hit {
		t.Error("not hit")
	}
	checkParams(t, r.params, map[string]float64{"count": 2, "failures": 7})
	checkEvidence(t, r.evidence, ev{"f2", 0, 4}, ev{"f1", 0, 3}) // the latest failure is in the subagent: turn unknown
	if r.evidence[0].Label != "Read" || r.evidence[1].Label != "Bash" || r.evidence[1].TS != at("2026-11-14 10:05") {
		t.Errorf("evidence = %+v", r.evidence)
	}
}

func TestGoodNoFailureLoops(t *testing.T) {
	build := func(calls int, loop bool) *fixture {
		f := newFixture(t)
		f.session(S{ID: "g", Started: at("2026-11-14 08:00")})
		for i := range calls {
			c := C{S: "g", TS: at("2026-11-14 09:00") + int64(i)*1000}
			if loop && i < 3 {
				c.Fail, c.Hash = true, "h"
			}
			f.tool(c)
		}
		return f
	}
	if g, ok := build(200, false).good(GoodNoFailureLoop); !ok || g.Params["calls"] != 200 {
		t.Errorf("200 calls: %v %v", ok, g)
	}
	if _, ok := build(199, false).good(GoodNoFailureLoop); ok {
		t.Error("199 calls listed")
	}
	if _, ok := build(200, true).good(GoodNoFailureLoop); ok {
		t.Error("listed with a loop")
	}
}

// ---- rate_limited ----

func TestRateLimited(t *testing.T) {
	f := newFixture(t)
	f.session(S{ID: "q1", Started: at("2026-11-14 08:00")})
	f.session(S{ID: "q1/sub", Parent: "q1", Started: at("2026-11-14 08:00")})
	f.session(S{ID: "q2", Started: at("2026-11-14 08:00")})
	f.turn(T{ID: "q1-t1", S: "q1", TS: at("2026-11-14 08:00")})
	f.turn(T{ID: "q1-t2", S: "q1", TS: at("2026-11-14 09:00")})
	f.req(R{S: "q1", TS: at("2026-11-14 08:10"), Err: "rate_limit"})
	f.req(R{S: "q1/sub", TS: at("2026-11-14 08:20"), Err: "rate_limit"})
	f.req(R{S: "q1", Turn: "q1-t2", TS: at("2026-11-14 09:10"), Err: "rate_limit"})
	f.req(R{S: "q1", TS: at("2026-11-14 09:20"), Err: "server_error"})
	f.req(R{S: "q2", TS: at("2026-11-14 10:00"), Err: "rate_limit"})
	f.req(R{S: "q2", TS: at("2026-10-30 10:00"), Err: "rate_limit"})
	if r := f.current(RateLimited); r.hit || *r.metric != 4 {
		t.Fatalf("four: hit=%v metric=%v", r.hit, *r.metric)
	}
	f.req(R{S: "q2", TS: at("2026-11-14 10:30"), Err: "rate_limit"})
	checkMetrics(t, f.metrics(RateLimited), 0, 1, 0, 5)
	r := f.current(RateLimited)
	if !r.hit {
		t.Error("five not hit")
	}
	checkParams(t, r.params, map[string]float64{"count": 5})
	checkEvidence(t, r.evidence, ev{"q1", 2, 3}, ev{"q2", 0, 2})
}

// ---- long_sessions ----

func TestLongSessionsFixedThreshold(t *testing.T) {
	f := newFixture(t)
	f.session(S{ID: "old", Started: at("2026-11-10 08:00")})
	f.reqs("old", at("2026-11-10 08:00"), 10)
	f.session(S{ID: "big", Started: at("2026-11-14 08:00")})
	f.reqs("big", at("2026-11-14 08:00"), 299)
	for range 5 {
		f.req(R{S: "big", TS: at("2026-11-14 09:00"), Err: "rate_limit"})
	}
	f.req(R{S: "big", TS: at("2026-11-14 09:00"), Kind: "advisor"})
	r := f.current(LongSessions)
	if r.hit || r.params["threshold"] != 300 {
		t.Fatalf("299 requests: hit=%v params=%v", r.hit, r.params)
	}

	f.session(S{ID: "big/sub", Parent: "big", Started: at("2026-11-14 10:00")})
	f.turn(T{ID: "sub-t1", S: "big/sub", Origin: "subagent", TS: at("2026-11-14 10:00")})
	f.req(R{S: "big/sub", Turn: "sub-t1", Origin: "subagent", TS: at("2026-11-14 10:00")})
	checkMetrics(t, f.metrics(LongSessions), 0, 0, 0, 1)
	r = f.current(LongSessions)
	if !r.hit {
		t.Error("300 requests not hit")
	}
	checkParams(t, r.params, map[string]float64{"count": 1, "threshold": 300})
	checkEvidence(t, r.evidence, ev{"big", 0, 300}) // the 300th request is in the subagent: turn unknown
	if r.evidence[0].TS != at("2026-11-14 10:00") {
		t.Errorf("ts = %d, want the 300th request", r.evidence[0].TS)
	}
}

func TestLongSessionsPercentileThreshold(t *testing.T) {
	f := newFixture(t)
	f.session(S{ID: "a", Started: at("2026-09-20 08:00")})
	f.reqs("a", at("2026-09-20 08:00"), 500)
	f.session(S{ID: "z", Started: at("2026-08-20 08:00")}) // 91 days before the window end: outside the lookback
	f.reqs("z", at("2026-08-20 08:00"), 2000)
	f.session(S{ID: "b", Started: at("2026-11-14 08:00")})
	f.reqs("b", at("2026-11-14 08:00"), 450)
	f.session(S{ID: "c", Started: at("2026-11-15 08:00")})
	f.reqs("c", at("2026-11-15 08:00"), 310)

	// P95 of {310, 450, 500} by nearest rank is 500.
	r := f.current(LongSessions)
	if r.hit || r.params["threshold"] != 500 {
		t.Fatalf("threshold: hit=%v params=%v, want 500", r.hit, r.params)
	}
	f.reqs("b", at("2026-11-14 12:00"), 50)
	r = f.current(LongSessions)
	if !r.hit {
		t.Error("500 requests not hit")
	}
	checkParams(t, r.params, map[string]float64{"count": 1, "threshold": 500})
	checkEvidence(t, r.evidence, ev{"b", 0, 500})
}

func TestPercentile(t *testing.T) {
	cases := []struct {
		v    []int
		want int
	}{
		{nil, 0}, {[]int{7}, 7}, {[]int{1, 2}, 2}, {make([]int, 19), 0},
		{append(make([]int, 19), 9), 0}, {append(make([]int, 18), 9, 9), 9},
	}
	for _, c := range cases {
		if got := percentile95(c.v); got != c.want {
			t.Errorf("percentile(%v) = %d, want %d", c.v, got, c.want)
		}
	}
}

// ---- advisor_cost ----

func advisorFixture(t *testing.T, message, v2Cost float64) *fixture {
	f := newFixture(t)
	f.session(S{ID: "v1", Started: at("2026-11-14 08:00")})
	f.session(S{ID: "v2", Started: at("2026-11-14 08:00")})
	f.req(R{S: "v1", TS: at("2026-11-14 08:00"), Cost: usd(message)})
	f.turn(T{ID: "v1-t1", S: "v1", TS: at("2026-11-14 08:00")})
	for i, in := range []int{1000, 2000, 3000} {
		f.req(R{S: "v1", Turn: "v1-t1", Kind: "advisor", Model: "test-mid", In: in, Cost: usd(1), TS: at("2026-11-14 09:00") + int64(i)*minute})
	}
	for i := range 2 {
		f.req(R{S: "v2", Kind: "advisor", Model: "test-premium", In: 500, Cost: usd(v2Cost), TS: at("2026-11-14 10:00") + int64(i)*minute})
	}
	f.req(R{S: "v2", Kind: "advisor", Model: "test-premium", In: 0, Err: "server_error", TS: at("2026-11-14 11:00")})
	return f
}

func TestAdvisorCost(t *testing.T) {
	f := advisorFixture(t, 95, 1)
	checkMetrics(t, f.metrics(AdvisorCost), nil, nil, nil, 5)
	r := f.current(AdvisorCost)
	if !r.hit {
		t.Error("5% and $5 not hit")
	}
	checkParams(t, r.params, map[string]float64{"share": 5, "cost": 5, "calls": 5, "avg_input": 1400})
	if r.labels["model"] != "test-mid" {
		t.Errorf("model = %q", r.labels["model"])
	}
	if r.impact.Kind != ImpactNone {
		t.Errorf("impact = %+v", r.impact)
	}
	checkEvidence(t, r.evidence, ev{"v1", 1, 3}, ev{"v2", 0, 2})

	if r := advisorFixture(t, 95, 0.995).current(AdvisorCost); r.hit {
		t.Errorf("$4.99 hit (share %v)", *r.metric)
	}
	// $9 of $200 is 4.5%: over the money bar, under the share bar.
	if r := advisorFixture(t, 191, 3).current(AdvisorCost); r.hit || !near(*r.metric, 4.5) {
		t.Errorf("4.5%%: hit=%v metric=%v", r.hit, *r.metric)
	}
}

// ---- unverified_edits ----

// editSession adds a human session started at ts with the given edits.
func (f *fixture) editSession(id string, ts int64, edits int, verified bool) {
	f.t.Helper()
	f.session(S{ID: id, Started: ts})
	f.req(R{S: id, TS: ts})
	for i := range edits {
		f.tool(C{S: id, Kind: "edit", TS: ts + int64(i+1)*minute})
	}
	if verified {
		f.tool(C{S: id, Kind: "exec", Verify: true, TS: ts + 30*minute})
	}
}

func editFixture(t *testing.T, unverified, verified int) *fixture {
	f := newFixture(t)
	for i := range unverified {
		f.editSession(fmt.Sprintf("u%d", i), at("2026-11-14 08:00")+int64(i)*60*minute, 1, false)
	}
	for i := range verified {
		f.editSession(fmt.Sprintf("v%d", i), at("2026-11-15 08:00")+int64(i)*60*minute, 1, true)
	}
	return f
}

func TestUnverifiedEditsThreshold(t *testing.T) {
	r := editFixture(t, 3, 3).current(UnverifiedEdits)
	if !r.hit || !near(*r.metric, 50) {
		t.Errorf("3 of 6: hit=%v metric=%v", r.hit, fmtPtr(r.metric))
	}
	if r := editFixture(t, 3, 4).current(UnverifiedEdits); r.hit {
		t.Errorf("3 of 7 hit")
	}
	if r := editFixture(t, 4, 0).current(UnverifiedEdits); r.hit {
		t.Errorf("4 sessions hit")
	}
}

func TestUnverifiedEditsRules(t *testing.T) {
	f := newFixture(t)
	day := at("2026-11-14 08:00")
	// A verify call in a subagent counts for its parent.
	f.editSession("sv", day, 1, false)
	f.session(S{ID: "sv/sub", Parent: "sv", Started: day})
	f.tool(C{S: "sv/sub", Kind: "exec", Verify: true, TS: day + 40*minute})
	// Mostly automation, a tie (broken by name, so automation), and no
	// requests at all are not human sessions.
	f.editSession("auto", day, 1, false)
	f.req(R{S: "auto", Origin: "automation", TS: day})
	f.req(R{S: "auto", Origin: "automation", TS: day})
	f.editSession("tie", day, 1, false)
	f.req(R{S: "tie", Origin: "automation", TS: day})
	f.session(S{ID: "nr", Started: day})
	f.tool(C{S: "nr", Kind: "edit", TS: day + minute})
	// Started before the window.
	f.editSession("early", at("2026-11-11 23:00"), 3, false)
	// Unverified: three edits, the last in its second turn; and one edit.
	f.editSession("u", day, 2, false)
	f.turn(T{ID: "u-t1", S: "u", TS: day})
	f.turn(T{ID: "u-t2", S: "u", TS: day + 60*minute})
	f.tool(C{S: "u", Turn: "u-t2", Kind: "edit", TS: day + 61*minute})
	f.editSession("u2", day+2*60*minute, 1, false)
	f.editSession("ok", day, 2, true)
	f.editSession("noedit", day, 0, true)
	// The oldest window: one unverified of one.
	f.editSession("o", at("2026-10-25 08:00"), 1, false)

	checkMetrics(t, f.metrics(UnverifiedEdits), 100, nil, 100, 50)
	r := f.current(UnverifiedEdits)
	if r.hit {
		t.Error("4 sessions hit")
	}
	checkParams(t, r.params, map[string]float64{"count": 2, "total": 4, "share": 50})
	checkEvidence(t, r.evidence, ev{"u", 2, 3}, ev{"u2", 0, 1})
}

func TestGoodVerifiedEdits(t *testing.T) {
	if g, ok := editFixture(t, 1, 4).good(GoodVerifiedEdits); !ok || g.Params["total"] != 5 || g.Params["share"] != 20 {
		t.Errorf("1 of 5: %v %v", ok, g)
	}
	if _, ok := editFixture(t, 2, 4).good(GoodVerifiedEdits); ok {
		t.Error("2 of 6 listed")
	}
	if _, ok := editFixture(t, 0, 4).good(GoodVerifiedEdits); ok {
		t.Error("4 sessions listed")
	}
}

// ---- opener_without_anchor ----

func TestOpenerRules(t *testing.T) {
	f := newFixture(t)
	f.session(S{ID: "o", Started: at("2026-11-14 09:00")})
	f.turn(T{ID: "h1", S: "o", TS: at("2026-11-14 10:00"), Chars: 50})                       // first human turn: opener, no anchor
	f.turn(T{ID: "h2", S: "o", TS: at("2026-11-14 10:20"), Chars: 50})                       // 20 minutes later
	f.turn(T{ID: "a1", S: "o", TS: at("2026-11-14 10:40"), Chars: 50, Origin: "automation"}) // not human
	f.turn(T{ID: "h3", S: "o", TS: at("2026-11-14 11:10"), Chars: 50})                       // exactly 30 minutes after a1: not an opener
	f.turn(T{ID: "h4", S: "o", TS: at("2026-11-14 11:40:00.001"), Chars: 50, Flags: 1})      // just over 30 minutes: opener with a path
	f.turn(T{ID: "h5", S: "o", TS: at("2026-11-14 13:00"), Chars: 19})                       // too short
	f.turn(T{ID: "h6", S: "o", TS: at("2026-11-14 14:00"), Chars: 50, Flags: 16})            // a command
	f.turn(T{ID: "h7", S: "o", TS: at("2026-11-14 15:00"), Chars: 20})                       // 20 characters: counts, no anchor
	f.turn(T{ID: "h8", S: "o", TS: at("2026-11-14 16:00"), Chars: 30, Flags: 8})             // error text
	f.session(S{ID: "pre", Started: at("2026-11-11 23:00")})
	f.turn(T{ID: "p1", S: "pre", TS: at("2026-11-11 23:50"), Chars: 50}) // previous window
	f.turn(T{ID: "p2", S: "pre", TS: at("2026-11-12 00:10"), Chars: 50}) // first in the window, but not an opener
	f.turn(T{ID: "p3", S: "pre", TS: at("2026-11-12 01:00"), Chars: 50}) // opener, no anchor
	for i, flags := range []int{2, 4} {
		id := fmt.Sprintf("x%d", i)
		f.session(S{ID: id, Started: at("2026-11-13 08:00")})
		f.turn(T{ID: id + "-t", S: id, TS: at("2026-11-13 08:00"), Chars: 50, Flags: flags}) // URL, image
	}

	checkMetrics(t, f.metrics(OpenerWithoutAnchor), nil, nil, 100, 3.0*100/7)
	r := f.current(OpenerWithoutAnchor)
	if r.hit {
		t.Error("7 openers hit")
	}
	checkParams(t, r.params, map[string]float64{"count": 3, "total": 7, "share": 3.0 * 100 / 7})
	checkEvidence(t, r.evidence, ev{"o", 8, 20}, ev{"o", 1, 50}, ev{"pre", 3, 50})
}

func openerFixture(t *testing.T, missing, anchored int) *fixture {
	f := newFixture(t)
	for i := range missing + anchored {
		id := fmt.Sprintf("s%d", i)
		ts := at("2026-11-14 08:00") + int64(i)*minute
		f.session(S{ID: id, Started: ts})
		flags := 0
		if i >= missing {
			flags = 1
		}
		f.turn(T{ID: id + "-t", S: id, TS: ts, Chars: 40, Flags: flags})
	}
	return f
}

func TestOpenerThreshold(t *testing.T) {
	r := openerFixture(t, 4, 6).current(OpenerWithoutAnchor)
	if !r.hit || !near(*r.metric, 40) {
		t.Errorf("4 of 10: hit=%v metric=%v", r.hit, fmtPtr(r.metric))
	}
	if r := openerFixture(t, 3, 7).current(OpenerWithoutAnchor); r.hit {
		t.Error("3 of 10 hit")
	}
	if r := openerFixture(t, 9, 0).current(OpenerWithoutAnchor); r.hit {
		t.Error("9 openers hit")
	}
}

func TestGoodAnchoredOpeners(t *testing.T) {
	if g, ok := openerFixture(t, 2, 8).good(GoodAnchoredOpens); !ok || g.Params["total"] != 10 || g.Params["share"] != 20 {
		t.Errorf("2 of 10: %v %v", ok, g)
	}
	if _, ok := openerFixture(t, 3, 7).good(GoodAnchoredOpens); ok {
		t.Error("3 of 10 listed")
	}
	if _, ok := openerFixture(t, 0, 9).good(GoodAnchoredOpens); ok {
		t.Error("9 openers listed")
	}
}

// ---- no_cache_rebuilds ----

func TestGoodNoCacheRebuilds(t *testing.T) {
	// rebuild adds one to s0 a day later ("idle") or right after its last
	// request ("other").
	build := func(sessions, perSession int, agent, rebuild string) *fixture {
		f := newFixture(t)
		for i := range sessions {
			id := fmt.Sprintf("s%d", i)
			ts := at("2026-11-14 08:00") + int64(i)*60*minute
			f.session(S{ID: id, Agent: agent, Started: ts})
			f.reqs(id, ts, perSession-1)
			// The last one is an advisor call: it counts as a request.
			f.req(R{S: id, Kind: "advisor", TS: ts + 10*minute})
		}
		switch rebuild {
		case "idle":
			f.req(R{S: "s0", TS: at("2026-11-15 08:00"), CW: 100_000})
		case "other":
			f.req(R{S: "s0", TS: at("2026-11-14 08:02"), CW: 100_000})
		}
		return f
	}
	if g, ok := build(5, 100, "claude-code", "").good(GoodNoRebuilds); !ok || g.Params["sessions"] != 5 {
		t.Errorf("5 sessions: %v %v", ok, g)
	}
	if _, ok := build(5, 99, "claude-code", "").good(GoodNoRebuilds); ok {
		t.Error("99 requests listed")
	}
	if _, ok := build(4, 100, "claude-code", "").good(GoodNoRebuilds); ok {
		t.Error("4 sessions listed")
	}
	if g, ok := build(5, 100, "codex", "").good(GoodNoRebuilds); !ok || g.Params["sessions"] != 5 {
		t.Errorf("Codex sessions: %v %v", ok, g)
	}
	if _, ok := build(5, 100, "claude-code", "idle").good(GoodNoRebuilds); ok {
		t.Error("listed with a rebuild")
	}
	if _, ok := build(5, 100, "claude-code", "other").good(GoodNoRebuilds); !ok {
		t.Error("a rebuild without an idle gap kept it from the list")
	}
}
