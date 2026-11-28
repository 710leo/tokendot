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
		reading("claude-code", 300, base+30*minute, 20, base+3*hourMS),
		reading("claude-code", 300, base+90*minute, 40, base+3*hourMS),
		reading("claude-code", 10080, base-2*day, 50, base+5*day), // before the period, still in force
		reading("codex", 10080, base+270*minute, 7, 0),            // reset time unknown: in force for a window's length
		reading("codex", 300, base-day, 60, base-20*hourMS),       // reset before the period began
	}})
	q := StatsQuery{Filter: Filter{From: base, To: base + 6*hourMS}, Bucket: BucketHour}
	got, err := s.LimitStats(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	p := f64
	want := LimitStats{Buckets: []int64{base, base + hourMS, base + 2*hourMS, base + 3*hourMS, base + 4*hourMS, base + 5*hourMS}, Series: []LimitSeries{
		// The 40% reading holds until the window resets at 3h; nothing is known after.
		{Agent: "claude-code", WindowMinutes: 300, Peak: []*float64{p(20), p(40), p(40), nil, nil, nil}, Max: 40, First: base + 30*minute},
		{Agent: "claude-code", WindowMinutes: 10080, Peak: []*float64{p(50), p(50), p(50), p(50), p(50), p(50)}, Max: 50, First: base - 2*day},
		{Agent: "codex", WindowMinutes: 10080, Peak: []*float64{nil, nil, nil, nil, p(7), p(7)}, Max: 7, First: base + 270*minute},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("limit stats\n got %s\nwant %s", fmtLimits(got), fmtLimits(want))
	}

	q.Agent = "codex"
	if got, err = s.LimitStats(ctx, q); err != nil || len(got.Series) != 1 || got.Series[0].Agent != "codex" {
		t.Errorf("codex only: %s %v", fmtLimits(got), err)
	}
	q.Agent, q.From = "", base+4*hourMS
	if got, err = s.LimitStats(ctx, q); err != nil || len(got.Series) != 2 || got.Series[0].WindowMinutes != 10080 {
		t.Errorf("after the 5-hour window reset: %s %v", fmtLimits(got), err)
	}
	if _, err := s.LimitStats(ctx, StatsQuery{Filter: Filter{From: base}, Bucket: BucketHour}); err == nil {
		t.Error("unbounded period accepted")
	}
}

func fmtLimits(ls LimitStats) string {
	out := ""
	for _, x := range ls.Series {
		out += fmt.Sprintf("\n  %s %d:", x.Agent, x.WindowMinutes)
		for _, v := range x.Peak {
			if v == nil {
				out += " nil"
			} else {
				out += fmt.Sprintf(" %g", *v)
			}
		}
		out += fmt.Sprintf(" max %g first %d", x.Max, x.First)
	}
	return out
}
