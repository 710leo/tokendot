package store

import (
	"context"
	"fmt"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

// upFixture builds the requests of an upload test. Every request is of model
// m, effort high, with 100 input tokens unless said otherwise.
type upFixture struct {
	b Batch
	n int
}

func newUpFixture(from int64) *upFixture {
	return &upFixture{b: Batch{Projects: statsProjects, Sessions: []model.Session{
		sess("claude-code:u1", "", "/w/a", "/u1.jsonl", from, from),
		sess("claude-code:u1/sub", "claude-code:u1", "/w/a", "/u1/sub.jsonl", from, from),
		sess("claude-code:u2", "", "/w/b", "/u2.jsonl", from, from),
		sess("codex:x", "", "/w/b", "/x.jsonl", from, from),
	}}}
}

// add adds a request with a time to first token and a body (none when body
// is negative). gen is the generation speed in tokens per second, 0 for none.
func (f *upFixture) add(sid string, ts, ttft, body, image, read int64, gen float64) *model.Request {
	f.n++
	r := rq(fmt.Sprintf("q%d", f.n), sid, ts, "m", 100, 100, read, 0)
	r.Effort, r.TTFTMS = "high", i64(ttft)
	if body >= 0 {
		r.BodyBytes, r.ImageBytes = i64(body), i64(image)
	}
	if gen > 0 {
		r.GenTokens, r.GenMS = i64(int64(gen*10)), i64(10_000)
	}
	f.b.Requests = append(f.b.Requests, r)
	return &f.b.Requests[len(f.b.Requests)-1]
}

// small adds n small cached requests every 10 minutes from ts.
func (f *upFixture) small(sid string, ts int64, n int, ttft int64) {
	for i := range n {
		f.add(sid, ts+int64(i)*10*minute, ttft, 100_000, 0, 100_000, 120)
	}
}

func (f *upFixture) stats(t *testing.T, q StatsQuery) UploadStats {
	t.Helper()
	s := statsStore(t)
	applyOK(t, s, f.b)
	got, err := s.UploadStats(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestUploadStatsSlow(t *testing.T) {
	from := base + 20*day
	f := newUpFixture(from)
	f.small("claude-code:u2", from-5*day, 20, 2000) // the reference
	f.small("claude-code:u2", from, 20, 2000)
	// Six large requests over two hours wait one second per megabyte (one
	// a little longer), and two in the subagent as well.
	for i := range 6 {
		ttft := int64(7000)
		if i == 2 {
			ttft = 7500
		}
		r := f.add("claude-code:u1", from+4*hourMS+int64(i)*20*minute, ttft, 5_000_000, 4_000_000, 110_000, 114)
		r.TurnID = fmt.Sprintf("turn-%d", i)
	}
	f.add("claude-code:u1/sub", from+8*hourMS, 4500, 2_500_000, 0, 110_000, 114)
	f.add("claude-code:u1/sub", from+8*hourMS+minute, 4500, 2_500_000, 0, 110_000, 114).TurnID = "turn-sub"
	// One of 1.5 MB adds to the wait only; one that missed the cache, one
	// without a body and Codex's add nothing to the estimate.
	f.add("claude-code:u2", from+9*hourMS, 3500, 1_500_000, 0, 100_000, 0).TurnID = "turn-u2"
	miss := f.add("claude-code:u2", from+10*hourMS, 20_000, 5_000_000, 0, 100_000, 0)
	miss.InputTokens = 50_000
	f.add("claude-code:u2", from+11*hourMS, 2000, -1, 0, 100_000, 0)
	f.add("codex:x", from+12*hourMS, 90_000, 9_000_000, 0, 100_000, 0)

	got := f.stats(t, StatsQuery{Filter: Filter{From: from, To: from + day}, Bucket: BucketDay})
	if got.State != UploadSlow || got.Big != 8 || got.Wide || got.LongContext {
		t.Fatalf("state %s big %d wide %v long %v", got.State, got.Big, got.Wide, got.LongContext)
	}
	if q := got.SecPerMB; q == nil || !near(q.P25, 1) || !near(q.P50, 1) || !near(q.P75, 1) {
		t.Errorf("sec per MB = %+v", q)
	}
	if !nearPtr(got.Mbps, f64(8)) || got.SecPerMBConservative == nil || *got.SecPerMBConservative < 0.97 || *got.SecPerMBConservative >= 1 {
		t.Errorf("mbps %s conservative %s", fmtF(got.Mbps), fmtF(got.SecPerMBConservative))
	}
	if !nearPtr(got.TTFTRatio, f64(3.5)) || !nearPtr(got.GenRatio, f64(0.95)) {
		t.Errorf("ttft ratio %s gen ratio %s", fmtF(got.TTFTRatio), fmtF(got.GenRatio))
	}
	if got.ExtraWaitMS != 5*5000+5500+2*2500+1500 {
		t.Errorf("extra wait = %d", got.ExtraWaitMS)
	}
	if c := got.Coverage; c.Requests != 31 || c.WithTTFT != 31 || c.WithBody != 30 {
		t.Errorf("coverage = %+v", c)
	}
	if !eqPtr(got.SmallTTFTMS, i64(2000)) || !eqPtr(got.ReferenceTTFTMS, i64(2000)) {
		t.Errorf("small %s reference %s", fmtI(got.SmallTTFTMS), fmtI(got.ReferenceTTFTMS))
	}
	if got.Previous.Big != 0 || got.Previous.SecPerMB != nil {
		t.Errorf("previous = %+v", got.Previous)
	}
	if s := got.Series; len(s.SecPerMB) != 1 || !nearPtr(s.SecPerMB[0], f64(1)) || s.Big[0] != 8 || s.Slow[0] {
		t.Errorf("series = %+v", s)
	}
	wantBins := []struct{ requests, hit, miss int64 }{{20, 20, 0}, {0, 0, 0}, {1, 1, 0}, {2, 2, 0}, {7, 6, 1}, {0, 0, 0}}
	for i, w := range wantBins {
		if b := got.Bins[i]; b.Requests != w.requests || b.HitN != w.hit || b.MissN != w.miss {
			t.Errorf("bin %d = %+v", i, b)
		}
	}
	if b := got.Bins[4]; !eqPtr(b.HitTTFTMS, i64(7000)) || !eqPtr(b.MissTTFTMS, i64(20_000)) || !nearPtr(b.GenTPS, f64(114)) {
		t.Errorf("bin 4 = %+v", b)
	}
	if !eqPtr(got.Bins[0].HitTTFTMS, i64(2000)) || !nearPtr(got.Bins[0].GenTPS, f64(120)) {
		t.Errorf("bin 0 = %+v", got.Bins[0])
	}
	want := []UploadSession{
		{SessionID: "claude-code:u1", Title: "t claude-code:u1", Project: "alpha", MaxBody: 5_000_000, ImageShare: 0.8, Big: 8, ExtraWaitMS: 35_500, TurnID: "turn-2"},
		{SessionID: "claude-code:u2", Title: "t claude-code:u2", Project: "beta", MaxBody: 5_000_000, Big: 1, ExtraWaitMS: 1500, TurnID: "turn-u2"},
	}
	if fmt.Sprint(got.Sessions) != fmt.Sprint(want) {
		t.Errorf("sessions =\n%+v\nwant\n%+v", got.Sessions, want)
	}
}

func TestUploadStatsOverallSlow(t *testing.T) {
	from := base + 20*day
	f := newUpFixture(from)
	f.small("claude-code:u2", from-5*day, 20, 2000)
	f.small("claude-code:u2", from, 20, 2000)
	for i := range 6 {
		f.add("claude-code:u1", from+4*hourMS+int64(i)*20*minute, 7000, 5_000_000, 0, 100_000, 114)
	}
	// The second day the small requests take three times as long.
	f.small("claude-code:u2", from+day, 10, 6000)
	for i := range 6 {
		f.add("claude-code:u1", from+day+4*hourMS+int64(i)*20*minute, 11_000, 5_000_000, 0, 100_000, 114)
	}

	got := f.stats(t, StatsQuery{Filter: Filter{From: from, To: from + 2*day}, Bucket: BucketDay})
	if got.State != UploadSlow {
		t.Errorf("both days: state %s", got.State)
	}
	if s := got.Series; !nearPtr(s.SecPerMB[0], f64(1)) || s.Slow[0] || s.SecPerMB[1] != nil || !s.Slow[1] || s.Big[1] != 6 {
		t.Errorf("series = %+v", s)
	}
	got = f.stats(t, StatsQuery{Filter: Filter{From: from + day, To: from + 2*day}, Bucket: BucketDay})
	if got.State != UploadOverallSlow || !eqPtr(got.SmallTTFTMS, i64(6000)) || !eqPtr(got.ReferenceTTFTMS, i64(2000)) {
		t.Errorf("second day: state %s small %s reference %s", got.State, fmtI(got.SmallTTFTMS), fmtI(got.ReferenceTTFTMS))
	}
	if got.Previous.Big != 6 || !nearPtr(got.Previous.SecPerMB, f64(1)) {
		t.Errorf("previous = %+v", got.Previous)
	}
	// The day after is not compared with the slow day before it.
	f.small("claude-code:u2", from+2*day, 10, 2000)
	got = f.stats(t, StatsQuery{Filter: Filter{From: from + 2*day, To: from + 3*day}, Bucket: BucketDay})
	if got.Previous.Big != 6 || got.Previous.SecPerMB != nil {
		t.Errorf("after the slow day: previous = %+v", got.Previous)
	}
}

func TestUploadStatsStates(t *testing.T) {
	from := base + 20*day
	q := StatsQuery{Filter: Filter{From: from, To: from + day}, Bucket: BucketDay}
	build := func(big func(f *upFixture)) *upFixture {
		f := newUpFixture(from)
		f.small("claude-code:u2", from, 20, 2000)
		big(f)
		return f
	}
	spread := func(f *upFixture, n int, ttft, read int64) {
		for i := range n {
			f.add("claude-code:u1", from+4*hourMS+int64(i)*20*minute, ttft, 5_000_000, 0, read, 114)
		}
	}

	t.Run("few", func(t *testing.T) {
		if got := build(func(f *upFixture) { spread(f, 4, 7000, 100_000) }).stats(t, q); got.State != UploadFew || got.Big != 4 {
			t.Errorf("state %s big %d", got.State, got.Big)
		}
	})
	t.Run("one stretch", func(t *testing.T) {
		got := build(func(f *upFixture) {
			for i := range 6 {
				f.add("claude-code:u1", from+4*hourMS+int64(i)*minute, 7000, 5_000_000, 0, 100_000, 114)
			}
		}).stats(t, q)
		if got.State != UploadFew || got.Big != 6 {
			t.Errorf("state %s big %d", got.State, got.Big)
		}
	})
	t.Run("fast", func(t *testing.T) {
		got := build(func(f *upFixture) { spread(f, 6, 2500, 100_000) }).stats(t, q)
		if got.State != UploadNormal || got.Mbps != nil || got.SecPerMB == nil || !near(got.SecPerMB.P50, 0.1) {
			t.Errorf("state %s mbps %s sec %+v", got.State, fmtF(got.Mbps), got.SecPerMB)
		}
	})
	t.Run("long context", func(t *testing.T) {
		// One second per megabyte, but 800k more tokens of context could
		// account for nearly all of it.
		got := build(func(f *upFixture) { spread(f, 6, 7000, 900_000) }).stats(t, q)
		if got.State != UploadNormal || !got.LongContext || !near(got.SecPerMB.P50, 1) || *got.SecPerMBConservative > 0.1 {
			t.Errorf("state %s long %v sec %+v conservative %s", got.State, got.LongContext, got.SecPerMB, fmtF(got.SecPerMBConservative))
		}
	})
	t.Run("another agent", func(t *testing.T) {
		qq := q
		qq.Agent = "codex"
		got := build(func(f *upFixture) { spread(f, 6, 7000, 100_000) }).stats(t, qq)
		if got.State != UploadNA || got.NAReason != UploadNAAgent || got.Coverage.Requests != 0 {
			t.Errorf("state %s reason %s coverage %+v", got.State, got.NAReason, got.Coverage)
		}
	})
	t.Run("no body", func(t *testing.T) {
		f := newUpFixture(from)
		f.add("claude-code:u1", from+hourMS, 2000, -1, 0, 100_000, 0)
		got := f.stats(t, q)
		if got.State != UploadNA || got.NAReason != UploadNANoBody || got.Coverage.Requests != 1 || got.Coverage.WithBody != 0 {
			t.Errorf("state %s reason %s coverage %+v", got.State, got.NAReason, got.Coverage)
		}
	})
}
