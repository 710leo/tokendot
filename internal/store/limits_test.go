package store

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

func reading(agent string, window, ts int64, pct float64, resetsAt int64) model.RateLimit {
	return model.RateLimit{Agent: agent, Name: "primary", TS: ts, UsedPercent: pct, WindowMinutes: window, ResetsAt: resetsAt}
}

type sampleRow struct {
	ts       int64
	used     float64
	resetsAt int64
}

func samples(t *testing.T, s *Store, agent string, window int64) []sampleRow {
	t.Helper()
	var out []sampleRow
	err := s.each(context.Background(), "SELECT ts, used_percent, resets_at FROM rate_limit_samples WHERE agent = ? AND window_minutes = ? ORDER BY ts",
		[]any{agent, window}, func(scan func(...any) error) error {
			var r sampleRow
			if err := scan(&r.ts, &r.used, &r.resetsAt); err != nil {
				return err
			}
			out = append(out, r)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLimitSamples(t *testing.T) {
	s := openTest(t)
	reset := base + day
	b := Batch{RateLimits: []model.RateLimit{
		reading("codex", 10080, base, 10, reset),
		reading("codex", 10080, base+minute, 10, reset+1000), // the reset moved by a second: nothing new
		reading("codex", 10080, base+2*minute, 12, reset),
		reading("codex", 10080, base+3*minute, 12, reset),
		reading("codex", 10080, base-minute, 5, reset), // older, from another file
		reading("codex", 0, base, 30, reset),           // window of unknown length
		reading("codex", 300, base, 99, base-hourMS),   // past its reset when taken: copied history
	}}
	applyOK(t, s, b)
	want := []sampleRow{{base - minute, 5, reset}, {base, 10, reset}, {base + 2*minute, 12, reset}}
	if got := samples(t, s, "codex", 10080); !reflect.DeepEqual(got, want) {
		t.Errorf("samples\n got %+v\nwant %+v", got, want)
	}
	if n := countRows(t, s, "SELECT COUNT(*) FROM rate_limit_samples"); n != 3 {
		t.Errorf("%d samples, want 3", n)
	}
	// The snapshot still takes the newest reading, whatever the history keeps.
	if n := countRows(t, s, "SELECT ts FROM rate_limits WHERE agent = 'codex' AND name = 'primary'"); n != base+3*minute {
		t.Errorf("snapshot ts = %d", n)
	}

	before := dump(t, s)
	applyOK(t, s, b)
	sameDump(t, "applied twice", before, dump(t, s))

	// Pruning drops the old readings, and ones older than the cutoff are not
	// taken again. The first one left now opens the history.
	if err := s.Prune(context.Background(), base+minute); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, b)
	want = []sampleRow{{base + minute, 10, reset + 1000}, {base + 2*minute, 12, reset}}
	if got := samples(t, s, "codex", 10080); !reflect.DeepEqual(got, want) {
		t.Errorf("after prune: %+v", got)
	}
}

func TestLimitStats(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	applyOK(t, s, Batch{RateLimits: []model.RateLimit{
		// First reading at +30m for a 5h cycle that started at -2h (before bucket 0):
		// seeds baseline at 20% (0% delta); +90m advances to 40% (+20%); +100m stale drop
		// to 35% (+0%); +110m advances to 45% (+5%). Total bucket 1 = +25%.
		reading("claude-code", 300, base+30*minute, 20, base+3*hourMS),
		reading("claude-code", 300, base+90*minute, 40, base+3*hourMS),
		reading("claude-code", 300, base+100*minute, 35, base+3*hourMS),
		reading("claude-code", 300, base+110*minute, 45, base+3*hourMS),
		// Cycle started before the period and stays open with no new usage: 0% per bucket.
		reading("claude-code", 10080, base-2*day, 50, base+5*day),
		// First ever reading for a 5h window whose cycle started inside bucket 4: counts full 15%.
		reading("agy", 300, base+270*minute, 15, base+270*minute+300*minute),
		// Reset time unknown, first reading: seeds baseline (0%), no later increase.
		reading("codex", 10080, base+270*minute, 7, 0),
		// Reset before the period began: not returned.
		reading("codex", 300, base-day, 60, base-20*hourMS),
	}})
	q := StatsQuery{Filter: Filter{From: base, To: base + 6*hourMS}, Bucket: BucketHour}
	got, err := s.LimitStats(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	p := f64
	want := LimitStats{Buckets: []int64{base, base + hourMS, base + 2*hourMS, base + 3*hourMS, base + 4*hourMS, base + 5*hourMS}, Series: []LimitSeries{
		{Agent: "agy", WindowMinutes: 300, Used: []*float64{nil, nil, nil, nil, p(15), p(0)}, Total: 15, Max: 15, First: base + 270*minute},
		// Cycle stays active through hour 2 (0% consumed), resets at 3h, nil after.
		{Agent: "claude-code", WindowMinutes: 300, Used: []*float64{p(0), p(25), p(0), nil, nil, nil}, Total: 25, Max: 25, First: base + 30*minute},
		{Agent: "claude-code", WindowMinutes: 10080, Used: []*float64{p(0), p(0), p(0), p(0), p(0), p(0)}, Total: 0, Max: 0, First: base - 2*day},
		{Agent: "codex", WindowMinutes: 10080, Used: []*float64{nil, nil, nil, nil, p(0), p(0)}, Total: 0, Max: 0, First: base + 270*minute},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("limit stats\n got %s\nwant %s", fmtLimits(got), fmtLimits(want))
	}

	q.Agent = "codex"
	if got, err = s.LimitStats(ctx, q); err != nil || len(got.Series) != 1 || got.Series[0].Agent != "codex" {
		t.Errorf("codex only: %s %v", fmtLimits(got), err)
	}
	q.Agent, q.From = "", base+4*hourMS
	if got, err = s.LimitStats(ctx, q); err != nil || len(got.Series) != 3 {
		t.Errorf("after the 5-hour window reset: %s %v", fmtLimits(got), err)
	}
	if _, err := s.LimitStats(ctx, StatsQuery{Filter: Filter{From: base}, Bucket: BucketHour}); err == nil {
		t.Error("unbounded period accepted")
	}
}

func TestLimitStatsMultiResetAndPrePeriodBaseline(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	// Pre-period cycle reaches 70%, followed by a stale concurrent reading at 65%
	// before `base`. Day 0 advances to 100% (+30%), then resets early (new resets_at)
	// and consumes another 25% -> day 0 total = 55% (not 35%+25%=60%).
	// Day 1 resets again and consumes 40% -> total across 2 days = 95%.
	r1 := base + 5*day
	r2 := base + 7*day
	r3 := base + 8*day
	applyOK(t, s, Batch{RateLimits: []model.RateLimit{
		reading("codex", 10080, base-2*hourMS, 70, r1),
		reading("codex", 10080, base-hourMS, 65, r1), // stale drop before period start
		reading("codex", 10080, base+hourMS, 100, r1),
		reading("codex", 10080, base+2*hourMS, 25, r2), // mid-day global reset
		reading("codex", 10080, base+3*hourMS, 20, r2), // stale concurrent drop
		reading("codex", 10080, base+day+hourMS, 40, r3),
	}})
	got, err := s.LimitStats(ctx, StatsQuery{Filter: Filter{From: base, To: base + 2*day}, Bucket: BucketDay})
	if err != nil {
		t.Fatal(err)
	}
	p := f64
	want := LimitStats{
		Buckets: []int64{base, base + day},
		Series: []LimitSeries{
			{Agent: "codex", WindowMinutes: 10080, Used: []*float64{p(55), p(40)}, Total: 95, Max: 55, First: base - 2*hourMS},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("multi-reset\n got %s\nwant %s", fmtLimits(got), fmtLimits(want))
	}
}

func fmtLimits(ls LimitStats) string {
	out := ""
	for _, x := range ls.Series {
		out += fmt.Sprintf("\n  %s %d:", x.Agent, x.WindowMinutes)
		for _, v := range x.Used {
			if v == nil {
				out += " nil"
			} else {
				out += fmt.Sprintf(" %g", *v)
			}
		}
		out += fmt.Sprintf(" total %g max %g first %d", x.Total, x.Max, x.First)
	}
	return out
}

func TestLimitStatsResetDrift(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	// Codex's reset time drifts by minutes within one cycle; the drifted
	// readings are the same cycle, not new ones whose share counts again.
	reset := base + 7*day
	applyOK(t, s, Batch{RateLimits: []model.RateLimit{
		reading("codex", 10080, base, 0, reset),
		reading("codex", 10080, base+hourMS, 5, reset+4*minute),
		reading("codex", 10080, base+2*hourMS, 5, reset),
		reading("codex", 10080, base+3*hourMS, 8, reset+7*minute),
	}})
	got, err := s.LimitStats(ctx, StatsQuery{Filter: Filter{From: base, To: base + day}, Bucket: BucketDay})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Series) != 1 || got.Series[0].Total != 8 {
		t.Errorf("drifting resets: %s, want a total of 8", fmtLimits(got))
	}
}

func TestLimitYield(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	r1 := base + 7*day
	r2 := base + 6*hourMS + 30*minute + 7*day // an early reset
	cc := base + 7*day
	cc5 := base + 5*hourMS
	b := Batch{
		Sessions: []model.Session{
			sess("codex:a", "", "/w", "/a.jsonl", base-hourMS, base+day),
			sess("claude-code:s", "", "/w", "/s.jsonl", base-hourMS, base+day),
		},
		Requests: []model.Request{
			rq("x0", "codex:a", base, "gpt-a", 1e6, 0, 0, 0), // at the first reading: before the segment
			rq("x1", "codex:a", base+30*minute, "gpt-a", 100, 10, 1000, 0),
			rq("x2", "codex:a", base+2*hourMS, "gpt-a", 200, 20, 2000, 0),
			rq("x3", "codex:a", base+3*hourMS, "gpt-a", 800, 0, 0, 0),
			rq("x4", "codex:a", base+4*hourMS, "gpt-b", 200, 0, 0, 0),
			rq("x5", "codex:a", base+7*hourMS+30*minute, "gpt-a", 1000, 100, 9000, 0),
			rq("c1", "claude-code:s", base+30*minute, "unpriced", 500, 0, 0, 0),
		},
		RateLimits: []model.RateLimit{
			// Cycle 1: 10% → 16% is a segment of gpt-a; 16% → 21% is mixed
			// (gpt-a has 80% of the tokens); 23% is left over.
			reading("codex", 10080, base, 10, r1),
			reading("codex", 10080, base+hourMS, 12, r1),
			reading("codex", 10080, base+2*hourMS, 16, r1),
			reading("codex", 10080, base+3*hourMS, 14, r1), // a late, lower report
			reading("codex", 10080, base+4*hourMS, 18, r1),
			reading("codex", 10080, base+5*hourMS, 21, r1),
			reading("codex", 10080, base+6*hourMS, 23, r1),
			// Cycle 2 after an early reset. A late reading of cycle 1 is
			// ignored; the reset drifts by five minutes.
			reading("codex", 10080, base+7*hourMS, 0, r2),
			reading("codex", 10080, base+7*hourMS+5*minute, 30, r1),
			reading("codex", 10080, base+8*hourMS, 10, r2+5*minute),
			// Outside the period.
			reading("codex", 10080, base+2*day, 40, r2),
			reading("codex", 10080, base+2*day+hourMS, 60, r2),
			// Claude Code: a weekly segment of an unpriced model, and a 5-hour
			// one with nothing recorded locally.
			reading("claude-code", 10080, base, 0, cc),
			reading("claude-code", 10080, base+hourMS, 5, cc),
			reading("claude-code", 300, base+2*hourMS, 0, cc5),
			reading("claude-code", 300, base+3*hourMS, 20, cc5),
			// Too little rise for a segment.
			reading("agy", 10080, base, 1, cc),
			reading("agy", 10080, base+hourMS, 4, cc),
		},
	}
	s.SetPricer(testPricer)
	applyOK(t, s, b)
	got, err := s.LimitYield(ctx, Filter{From: base, To: base + day})
	if err != nil {
		t.Fatal(err)
	}
	gptA := func(xs ...float64) LimitYieldRow { // tokens, uncached, output, cost
		return LimitYieldRow{Model: "gpt-a", Segments: 1, Tokens: xs[0], TokensP25: xs[0], TokensP75: xs[0], Uncached: xs[1], Output: xs[2], CostUSD: f64(xs[3])}
	}
	want := LimitYield{Windows: []LimitYieldWindow{
		{Agent: "claude-code", WindowMinutes: 300, Segments: 1, NoLocal: 1, Models: []LimitYieldRow{}, Cycles: []LimitYieldCycle{}},
		{Agent: "claude-code", WindowMinutes: 10080, Segments: 1,
			Models: []LimitYieldRow{{Model: "unpriced", Segments: 1, Tokens: 100, TokensP25: 100, TokensP75: 100, Uncached: 100}},
			Cycles: []LimitYieldCycle{{ResetsAt: cc, Start: cc - 7*day, Models: []LimitYieldRow{{Model: "unpriced", Segments: 1, Tokens: 100, TokensP25: 100, TokensP75: 100, Uncached: 100}}}}},
		{Agent: "codex", WindowMinutes: 10080, Segments: 3, Mixed: 1,
			// Segment 1: 3,330 tokens over 6%; segment 3: 10,100 over 10%.
			Models: []LimitYieldRow{{Model: "gpt-a", Segments: 2, Tokens: 782.5, TokensP25: 668.75, TokensP75: 896.25, Uncached: 82.5, Output: 7.5, CostUSD: f64(160e-6)}},
			Cycles: []LimitYieldCycle{
				{ResetsAt: r1, Start: r1 - 7*day, Models: []LimitYieldRow{gptA(555, 55, 5, 110e-6)}},
				{ResetsAt: r2 + 5*minute, Start: r2 + 5*minute - 7*day, Models: []LimitYieldRow{gptA(1010, 110, 10, 210e-6)}},
			}},
	}}
	if !yieldNear(got, want) {
		t.Errorf("limit yield\n got %s\nwant %s", fmtYield(got), fmtYield(want))
	}

	got, err = s.LimitYield(ctx, Filter{From: base, To: base + day, Agent: "codex"})
	if err != nil || len(got.Windows) != 1 || got.Windows[0].Agent != "codex" {
		t.Errorf("codex only: %s %v", fmtYield(got), err)
	}
	if _, err := s.LimitYield(ctx, Filter{From: base}); err == nil {
		t.Error("unbounded period accepted")
	}
}

// yieldNear compares two LimitYields, the floats within rounding.
func yieldNear(a, b LimitYield) bool {
	row := func(x, y LimitYieldRow) bool {
		cost := (x.CostUSD == nil) == (y.CostUSD == nil) && (x.CostUSD == nil || near(*x.CostUSD, *y.CostUSD))
		return x.Model == y.Model && x.Segments == y.Segments && near(x.Tokens, y.Tokens) && near(x.TokensP25, y.TokensP25) &&
			near(x.TokensP75, y.TokensP75) && near(x.Uncached, y.Uncached) && near(x.Output, y.Output) && cost
	}
	rows := func(x, y []LimitYieldRow) bool {
		if len(x) != len(y) {
			return false
		}
		for i := range x {
			if !row(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	if len(a.Windows) != len(b.Windows) {
		return false
	}
	for i, x := range a.Windows {
		y := b.Windows[i]
		if x.Agent != y.Agent || x.WindowMinutes != y.WindowMinutes || x.Segments != y.Segments || x.NoLocal != y.NoLocal ||
			x.Mixed != y.Mixed || !rows(x.Models, y.Models) || len(x.Cycles) != len(y.Cycles) {
			return false
		}
		for j, c := range x.Cycles {
			d := y.Cycles[j]
			if c.ResetsAt != d.ResetsAt || c.Start != d.Start || !rows(c.Models, d.Models) {
				return false
			}
		}
	}
	return true
}

func fmtYield(y LimitYield) string {
	row := func(r LimitYieldRow) string {
		cost := "nil"
		if r.CostUSD != nil {
			cost = fmt.Sprintf("%g", *r.CostUSD)
		}
		return fmt.Sprintf("%s n%d tok %g [%g %g] unc %g out %g $%s", r.Model, r.Segments, r.Tokens, r.TokensP25, r.TokensP75, r.Uncached, r.Output, cost)
	}
	out := ""
	for _, w := range y.Windows {
		out += fmt.Sprintf("\n  %s %d: segments %d no-local %d mixed %d", w.Agent, w.WindowMinutes, w.Segments, w.NoLocal, w.Mixed)
		for _, r := range w.Models {
			out += "\n    " + row(r)
		}
		for _, c := range w.Cycles {
			out += fmt.Sprintf("\n    cycle %d start %d", c.ResetsAt, c.Start)
			for _, r := range c.Models {
				out += "\n      " + row(r)
			}
		}
	}
	return out
}
