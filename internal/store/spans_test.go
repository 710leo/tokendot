package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

// oracleSpan is one span as the oracle sees it.
type oracleSpan struct {
	ts         int64
	key, typ   string
	kind, name string
	dur        *int64
	failed     bool
	ttft       *int64   // a successful request's time to first token
	gen        *float64 // the speed of its timed generation stretch, when it has one
}

func (d *dataset) spans(f Filter, by string) []oracleSpan {
	var out []oracleSpan
	for _, r := range d.reqs {
		if r.Kind != model.KindMessage || !d.keep(f, r.SessionID, r.TS, r.Model, r.Origin) {
			continue
		}
		sp := oracleSpan{ts: r.TS, typ: SpanLLM, key: SpanLLM, dur: r.DurationMS, failed: r.ErrorType != ""}
		if !sp.failed {
			sp.ttft = r.TTFTMS
			if r.GenTokens != nil && r.GenMS != nil && *r.GenMS > 0 {
				v := float64(*r.GenTokens) * 1000 / float64(*r.GenMS)
				sp.gen = &v
			}
		}
		if by == SpanByName {
			sp.key, sp.name = SpanLLM+":"+r.Model, r.Model
		}
		out = append(out, sp)
	}
	for _, c := range d.tools {
		if !d.keep(f, c.SessionID, c.TS, c.Model, c.Origin) {
			continue
		}
		sp := oracleSpan{ts: c.TS, typ: SpanTool, key: SpanTool + ":" + c.Kind, kind: c.Kind, dur: c.DurationMS,
			failed: c.OK != nil && !*c.OK}
		if by == SpanByName {
			sp.key, sp.name = SpanTool+":"+c.Name, c.Name
		}
		out = append(out, sp)
	}
	return out
}

// oracleRank is the nearest-rank percentile, written the textbook way.
func oracleRank(xs []int64, p int) int64 {
	ys := slices.Clone(xs)
	slices.Sort(ys)
	for i, y := range ys {
		if (i+1)*100 >= p*len(ys) {
			return y
		}
	}
	return ys[len(ys)-1]
}

func oracleRow(key, typ, kind, name string, count, failures int64, durs []int64) SpanRow {
	row := SpanRow{Key: key, Type: typ, Kind: kind, Name: name, Count: count, Failures: failures, Timed: int64(len(durs))}
	if len(durs) == 0 {
		return row
	}
	row.P50MS = oracleMedian(durs)
	p90, p99, top := oracleRank(durs, 90), oracleRank(durs, 99), slices.Max(durs)
	row.P90MS, row.P99MS, row.MaxMS = &p90, &p99, &top
	for _, x := range durs {
		row.TotalMS += x
	}
	return row
}

func sameSpanRow(a, b SpanRow) bool {
	return a.Key == b.Key && a.Type == b.Type && a.Kind == b.Kind && a.Name == b.Name && a.Count == b.Count &&
		a.Timed == b.Timed && a.Failures == b.Failures && a.TotalMS == b.TotalMS && eqPtr(a.P50MS, b.P50MS) &&
		eqPtr(a.P90MS, b.P90MS) && eqPtr(a.P99MS, b.P99MS) && eqPtr(a.MaxMS, b.MaxMS) &&
		a.TTFTTimed == b.TTFTTimed && eqPtr(a.TTFTP50MS, b.TTFTP50MS) && a.GenTimed == b.GenTimed && nearPtr(a.GenTPS, b.GenTPS)
}

func oracleMedianFloat(xs []float64) *float64 {
	if len(xs) == 0 {
		return nil
	}
	ys := slices.Clone(xs)
	slices.Sort(ys)
	m := ys[len(ys)/2]
	if len(ys)%2 == 0 {
		m = (ys[len(ys)/2-1] + ys[len(ys)/2]) / 2
	}
	return &m
}

func TestSpansAgainstOracle(t *testing.T) {
	ctx := context.Background()
	s, d := loadedDataset(t)
	ranges := [][2]int64{
		{genStart, genEnd},
		{genStart + 72*hourMS + 17*minute, genStart + 120*hourMS - 3*minute},
		{genEnd + hourMS, genEnd + 2*hourMS}, // no data
	}
	sawTTFT, sawGen, sawCodexGen := false, false, false
	for _, f := range testFilters(t, s) {
		for _, r := range ranges {
			f := withRange(f, r[0], r[1])
			for _, by := range []string{SpanByType, SpanByName} {
				got, err := s.Spans(ctx, SpanQuery{Filter: f, By: by})
				if err != nil {
					t.Fatal(err)
				}
				type agg struct {
					sp              oracleSpan
					count, failures int64
					durs, ttfts     []int64
					gens            []float64
				}
				want := map[string]*agg{}
				for _, sp := range d.spans(f, by) {
					a := want[sp.key]
					if a == nil {
						a = &agg{sp: sp}
						want[sp.key] = a
					}
					a.count++
					if sp.failed {
						a.failures++
					}
					if sp.dur != nil {
						a.durs = append(a.durs, *sp.dur)
					}
					if sp.ttft != nil {
						a.ttfts = append(a.ttfts, *sp.ttft)
					}
					if sp.gen != nil {
						a.gens = append(a.gens, *sp.gen)
					}
				}
				if len(got.Spans) != len(want) {
					t.Fatalf("%+v %s: %d groups, want %d", f, by, len(got.Spans), len(want))
				}
				for i, row := range got.Spans {
					a := want[row.Key]
					if a == nil {
						t.Fatalf("%+v %s: unexpected group %q", f, by, row.Key)
					}
					w := oracleRow(a.sp.key, a.sp.typ, a.sp.kind, a.sp.name, a.count, a.failures, a.durs)
					w.TTFTTimed, w.TTFTP50MS = int64(len(a.ttfts)), oracleMedian(a.ttfts)
					w.GenTimed, w.GenTPS = int64(len(a.gens)), oracleMedianFloat(a.gens)
					if !sameSpanRow(row, w) {
						t.Fatalf("%+v %s: %s\n got %+v\nwant %+v", f, by, row.Key, row, w)
					}
					sawTTFT = sawTTFT || row.TTFTTimed > 0
					sawGen = sawGen || row.GenTPS != nil
					sawCodexGen = sawCodexGen || f.Agent == model.AgentCodex && row.GenTimed > 0
					if i > 0 {
						prev := got.Spans[i-1]
						if prev.TotalMS < row.TotalMS || (prev.TotalMS == row.TotalMS && prev.Key >= row.Key) {
							t.Fatalf("%+v %s: rows not ordered by total time at %d", f, by, i)
						}
					}
				}

				var turnDurs []int64
				for _, tn := range d.turns {
					if tn.Ended != model.TurnOpen && tn.DurationMS != nil && d.keep(f, tn.SessionID, tn.StartedAt, tn.Model, tn.Origin) {
						turnDurs = append(turnDurs, *tn.DurationMS)
					}
				}
				if w := oracleRow(SpanTurn, SpanTurn, "", "", int64(len(turnDurs)), 0, turnDurs); !sameSpanRow(got.Turn, w) {
					t.Fatalf("%+v %s: turn\n got %+v\nwant %+v", f, by, got.Turn, w)
				}
			}
		}
	}

	if !sawTTFT || !sawGen || !sawCodexGen {
		t.Fatalf("no row had a first token time (%v), a generation speed (%v) or one of Codex (%v)", sawTTFT, sawGen, sawCodexGen)
	}

	// The model request row agrees with the summary's median.
	f := Filter{From: genStart, To: genEnd}
	sum, err := s.Summary(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.Spans(ctx, SpanQuery{Filter: f, By: SpanByType})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(st.Spans, func(r SpanRow) bool { return r.Key == SpanLLM })
	if i < 0 || sum.Current.RequestP50MS == nil || !eqPtr(st.Spans[i].P50MS, sum.Current.RequestP50MS) {
		t.Fatalf("llm row %+v, summary request p50 %v", st.Spans, sum.Current.RequestP50MS)
	}
}

func TestSpanSeriesAgainstOracle(t *testing.T) {
	ctx := context.Background()
	s, d := loadedDataset(t)
	type bz struct {
		bucket, tz string
		from, to   int64
	}
	bzs := []bz{
		{BucketDay, "Asia/Shanghai", genStart, genEnd},
		{BucketHour, "", genStart + 5*hourMS + 7*minute, genStart + 53*hourMS - 11*minute},
		{BucketWeek, "America/New_York", genStart, genEnd + 3*24*hourMS},
		{Bucket15Min, "", genStart + 70*hourMS, genStart + 76*hourMS},
		{Bucket5Min, "Asia/Shanghai", genStart + 71*hourMS + 2*minute, genStart + 72*hourMS + 2*minute},
	}
	sawOther := false
	for _, f := range testFilters(t, s)[:4] {
		for _, b := range bzs {
			for _, by := range []string{SpanByType, SpanByName} {
				for _, name := range []string{StatP50, StatP90, StatP99} {
					q := SpanSeriesQuery{Filter: withRange(f, b.from, b.to), By: by, Stat: name, Bucket: b.bucket, TZ: b.tz}
					loc := time.UTC
					if b.tz != "" {
						loc = mustLoc(t, b.tz)
					}
					got, err := s.SpanSeries(ctx, q)
					if err != nil {
						t.Fatal(err)
					}
					if got.Unit != "ms" || len(got.Buckets) == 0 || got.Buckets[0] != oracleBucket(q.From, q.Bucket, loc) ||
						got.Buckets[len(got.Buckets)-1] != oracleBucket(q.To-1, q.Bucket, loc) {
						t.Fatalf("%+v: unit %q buckets %v", q, got.Unit, got.Buckets)
					}
					vals := map[string]map[int64][]int64{}
					totals := map[string]int64{}
					names := map[string]string{}
					for _, sp := range d.spans(q.Filter, by) {
						if sp.dur == nil {
							continue
						}
						if vals[sp.key] == nil {
							vals[sp.key] = map[int64][]int64{}
						}
						bk := oracleBucket(sp.ts, q.Bucket, loc)
						vals[sp.key][bk] = append(vals[sp.key][bk], *sp.dur)
						totals[sp.key] += *sp.dur
						names[sp.key] = sp.name
					}
					if len(got.Series)+len(got.Other) != len(vals) || len(got.Series) > MaxSeries ||
						(len(got.Other) > 0 && len(got.Series) != MaxSeries) {
						t.Fatalf("%+v: %d series and %d left out, want %d groups", q, len(got.Series), len(got.Other), len(vals))
					}
					sawOther = sawOther || len(got.Other) > 0
					least := int64(-1)
					for i, item := range got.Series {
						w, ok := vals[item.Key]
						if !ok || item.Name != names[item.Key] || len(item.Values) != len(got.Buckets) {
							t.Fatalf("%+v: series %q name %q", q, item.Key, item.Name)
						}
						if i > 0 && totals[got.Series[i-1].Key] < totals[item.Key] {
							t.Fatalf("%+v: series not ordered by total time at %d", q, i)
						}
						least = totals[item.Key]
						for j, bk := range got.Buckets {
							var want *int64
							if xs := w[bk]; len(xs) > 0 {
								switch name {
								case StatP50:
									want = oracleMedian(xs)
								case StatP90:
									want = i64(oracleRank(xs, 90))
								default:
									want = i64(oracleRank(xs, 99))
								}
							}
							g := item.Values[j]
							if (g == nil) != (want == nil) || (g != nil && int64(*g) != *want) {
								t.Fatalf("%+v: %s[%d] = %v, want %v", q, item.Key, j, deref(g), want)
							}
						}
					}
					for _, k := range got.Other {
						if _, ok := vals[k]; !ok || totals[k] > least {
							t.Fatalf("%+v: left out %q with total %d above a kept group (%d)", q, k, totals[k], least)
						}
					}
				}
			}
		}
	}
	if !sawOther {
		t.Fatal("no query had more groups than MaxSeries; the cut-off was not exercised")
	}

	q := SpanSeriesQuery{Filter: Filter{From: genStart, To: genEnd}, By: SpanByType, Stat: StatP50, Bucket: BucketDay}
	bad := []func(q *SpanSeriesQuery){
		func(q *SpanSeriesQuery) { q.By = "nope" },
		func(q *SpanSeriesQuery) { q.Stat = "avg" },
		func(q *SpanSeriesQuery) { q.Bucket = "month" },
		func(q *SpanSeriesQuery) { q.TZ = "Mars/Olympus" },
		func(q *SpanSeriesQuery) { q.From = 0 },
	}
	for i, mod := range bad {
		qq := q
		mod(&qq)
		if _, err := s.SpanSeries(ctx, qq); !errors.Is(err, ErrBadQuery) {
			t.Fatalf("case %d: %v", i, err)
		}
	}
	if _, err := s.Spans(ctx, SpanQuery{Filter: q.Filter, By: ""}); !errors.Is(err, ErrBadQuery) {
		t.Fatalf("spans without a level: %v", err)
	}
}

// Minute buckets read the detail rows even when the range is hour-aligned.
func TestSeriesMinuteBuckets(t *testing.T) {
	ctx := context.Background()
	s, d := loadedDataset(t)
	for _, b := range []string{Bucket5Min, Bucket15Min} {
		for _, m := range []string{MeasureCost, MeasureTokens, MeasureErrors, MeasureToolFailures, MeasureTurnP50} {
			q := SeriesQuery{Filter: Filter{From: genStart + 70*hourMS, To: genStart + 76*hourMS}, Measure: m, Group: GroupModel, Bucket: b}
			got, err := s.Series(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			step := 5 * minute
			if b == Bucket15Min {
				step = 15 * minute
			}
			if len(got.Buckets) != int(6*hourMS/step) || got.Buckets[1]-got.Buckets[0] != step {
				t.Fatalf("%s/%s: %d buckets", m, b, len(got.Buckets))
			}
			checkSeries(t, m+"/"+b, got, d.series(q, time.UTC), q, time.UTC)
		}
	}
}

func TestTurnSpans(t *testing.T) {
	ctx := context.Background()
	s, d := loadedDataset(t)
	checked, withTTFT := 0, 0
	for _, tn := range d.turns {
		got, err := s.TurnSpans(ctx, tn.ID)
		if err != nil {
			t.Fatal(err)
		}
		var want []Span
		for _, r := range d.reqs {
			if r.TurnID != tn.ID || r.Kind != model.KindMessage {
				continue
			}
			ok := r.ErrorType == ""
			sp := Span{ID: r.ID, Type: SpanLLM, Name: r.Model, StartedAt: r.TS, DurationMS: r.DurationMS, OK: &ok,
				ErrorType: r.ErrorType, CostUSD: r.CostUSD, TTFTMS: r.TTFTMS,
				Tokens: &Tokens{r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens}}
			if r.StartedAt != 0 {
				sp.StartedAt = r.StartedAt
			}
			want = append(want, sp)
		}
		for _, c := range d.tools {
			if c.TurnID == tn.ID {
				want = append(want, Span{ID: c.ID, Type: SpanTool, Kind: c.Kind, Name: c.Name, StartedAt: c.TS, DurationMS: c.DurationMS, OK: c.OK})
			}
		}
		slices.SortFunc(want, func(a, b Span) int {
			if a.StartedAt != b.StartedAt {
				if a.StartedAt < b.StartedAt {
					return -1
				}
				return 1
			}
			if a.ID < b.ID {
				return -1
			}
			return 1
		})
		if len(got) != len(want) {
			t.Fatalf("turn %s: %d spans, want %d", tn.ID, len(got), len(want))
		}
		for i := range got {
			g, w := got[i], want[i]
			same := g.ID == w.ID && g.Type == w.Type && g.Kind == w.Kind && g.Name == w.Name && g.StartedAt == w.StartedAt &&
				eqPtr(g.DurationMS, w.DurationMS) && eqPtr(g.TTFTMS, w.TTFTMS) && g.ErrorType == w.ErrorType &&
				(g.OK == nil) == (w.OK == nil) && (g.OK == nil || *g.OK == *w.OK) &&
				(g.Tokens == nil) == (w.Tokens == nil) && (g.Tokens == nil || *g.Tokens == *w.Tokens) &&
				(g.CostUSD == nil) == (w.CostUSD == nil) && (g.CostUSD == nil || near(*g.CostUSD, *w.CostUSD))
			if !same {
				t.Fatalf("turn %s span %d\n got %+v\nwant %+v", tn.ID, i, g, w)
			}
		}
		checked += len(got)
		for _, sp := range got {
			if sp.TTFTMS != nil {
				withTTFT++
			}
		}
	}
	if checked == 0 || withTTFT == 0 {
		t.Fatalf("%d spans checked, %d with a first token time", checked, withTTFT)
	}
	if got, err := s.TurnSpans(ctx, "no-such-turn"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("unknown turn: %v %v", got, err)
	}
}

func TestSessionFilesAndSpanSource(t *testing.T) {
	ctx := context.Background()
	s, d := loadedDataset(t)
	withChildren := 0
	for id, sess := range d.sessions {
		if sess.ParentID != "" {
			if _, err := s.SessionFiles(ctx, "no-such-session"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("unknown session: %v", err)
			}
			continue
		}
		files, err := s.SessionFiles(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string][]string{id: nil}
		for cid, c := range d.sessions {
			if c.ParentID == id {
				want[cid] = nil
			}
		}
		for _, tn := range d.turns {
			if _, ok := want[tn.SessionID]; ok {
				want[tn.SessionID] = append(want[tn.SessionID], tn.ID)
			}
		}
		if len(files) != len(want) || files[0].SessionID != id {
			t.Fatalf("%s: %d files, first %q, want %d", id, len(files), files[0].SessionID, len(want))
		}
		if len(files) > 1 {
			withChildren++
		}
		for _, f := range files {
			sess := d.sessions[f.SessionID]
			got, w := slices.Clone(f.TurnIDs), want[f.SessionID]
			slices.Sort(got)
			slices.Sort(w)
			if f.Agent != sess.Agent || f.Path != sess.FilePath || f.Missing || !slices.Equal(got, w) {
				t.Fatalf("%s: file %+v, want turns %v", id, f, w)
			}
		}
	}
	if withChildren == 0 {
		t.Fatal("no session with subagents was checked")
	}

	c, r := d.tools[0], d.reqs[0]
	if src, ok, err := s.SpanSource(ctx, c.ID); err != nil || !ok || src.Type != SpanTool || src.Path != d.sessions[c.SessionID].FilePath ||
		src.Agent != d.sessions[c.SessionID].Agent || src.Missing {
		t.Fatalf("tool source %+v %v %v", src, ok, err)
	}
	if src, ok, err := s.SpanSource(ctx, r.ID); err != nil || !ok || src.Type != SpanLLM || src.Path != d.sessions[r.SessionID].FilePath {
		t.Fatalf("request source %+v %v %v", src, ok, err)
	}
	if _, ok, err := s.SpanSource(ctx, "no-such-span"); ok || err != nil {
		t.Fatalf("unknown span: %v %v", ok, err)
	}
	// Once the agent has deleted the file, the span is known but has no text to read.
	path := d.sessions[c.SessionID].FilePath
	if err := s.MarkMissing(ctx, path, 5); err != nil {
		t.Fatal(err)
	}
	if src, ok, _ := s.SpanSource(ctx, c.ID); !ok || !src.Missing {
		t.Fatalf("after MarkMissing: %+v %v", src, ok)
	}
	top := c.SessionID
	if p := d.sessions[top].ParentID; p != "" {
		top = p
	}
	files, err := s.SessionFiles(ctx, top)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(files, func(f SessionFile) bool { return f.Path == path }); i < 0 || !files[i].Missing {
		t.Fatalf("SessionFiles does not report the missing file: %+v", files)
	}
}

func TestTurnRowsCountAPIErrors(t *testing.T) {
	ctx := context.Background()
	s, d := loadedDataset(t)
	want := map[string]int64{}
	total := int64(0)
	for _, r := range d.reqs {
		if r.ErrorType != "" && r.TurnID != "" {
			want[r.TurnID]++
			total++
		}
	}
	if total == 0 {
		t.Fatal("generated data has no API errors")
	}
	for id, sess := range d.sessions {
		if sess.ParentID != "" {
			continue
		}
		det, err := s.Session(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, tr := range det.Turns {
			if tr.APIErrors != want[tr.ID] {
				t.Fatalf("turn %s: %d API errors, want %d", tr.ID, tr.APIErrors, want[tr.ID])
			}
			total -= tr.APIErrors
		}
	}
	if total != 0 {
		t.Fatalf("%d API errors were not attributed to a turn row", total)
	}
}

// TestTTFTAndGenTPS checks the first token times and generation speeds of
// the model request rows. The speed reads the stretch the adapter timed,
// whatever the agent; the adapter alone decides what is long enough.
func TestTTFTAndGenTPS(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	s.SetPricer(testPricer)
	b := Batch{Sessions: []model.Session{
		sess("claude-code:a", "", "/w/a", "/a.jsonl", base, base),
		sess("codex:c", "", "/w/a", "/c.jsonl", base, base),
	}}
	n := 0
	req := func(sid, m string, ttft, genTokens, genMS *int64) *model.Request {
		n++
		r := rq(fmt.Sprintf("r%d", n), sid, base+int64(n)*minute, m, 10, 1000, 0, 0)
		r.StartedAt, r.DurationMS = r.TS-3000, i64(3000)
		r.TTFTMS, r.GenTokens, r.GenMS = ttft, genTokens, genMS
		b.Requests = append(b.Requests, r)
		return &b.Requests[len(b.Requests)-1]
	}
	req("claude-code:a", "m1", i64(500), i64(1000), i64(2000)) // 1000 tokens in 2 s: 500 tokens/s
	req("claude-code:a", "m1", i64(200), i64(600), i64(1000))  // 600
	req("claude-code:a", "m1", i64(0), i64(10), i64(50))       // 200; a zero first-token time counts, and so do few tokens
	req("claude-code:a", "m1", i64(701), nil, nil)             // no timed stretch
	req("claude-code:a", "m1", i64(800), i64(500), i64(0))     // a stretch that took no time
	req("claude-code:a", "m1", i64(900), i64(500), nil)        // tokens without a time
	req("claude-code:a", "m1", nil, nil, nil)                  // unknown first token
	req("claude-code:a", "m1", i64(100), i64(500), i64(1000)).ErrorType = model.ErrServerError
	req("claude-code:a", "m1", i64(50), i64(5000), i64(1000)).Kind = model.KindAdvisor // not a span
	req("claude-code:a", "m2", i64(300), i64(300), i64(1000))                          // 300
	req("codex:c", "m1", nil, i64(70), i64(1000))                                      // Codex has a speed but no first token
	req("codex:c", "gpt", nil, nil, nil)
	b.ToolCalls = []model.ToolCall{{ID: "t1", SessionID: "claude-code:a", TS: base + minute, Name: "Bash", Kind: model.ToolExec,
		Origin: model.OriginHuman, OK: bptr(true), DurationMS: i64(5), ResultChars: 1000, SrcOff: 1}}
	b.Turns = []model.Turn{{ID: "u1", SessionID: "claude-code:a", Agent: "claude-code", StartedAt: base, DurationMS: i64(1000),
		Origin: model.OriginHuman, Ended: model.TurnCompleted, SrcOff: 1}}
	applyOK(t, s, b)

	type want struct {
		timed    int64
		p50      string
		genTimed int64
		gen      string
		count    int64
		failed   int64
	}
	check := func(label string, rows []SpanRow, ws map[string]want) {
		t.Helper()
		if len(rows) != len(ws) {
			t.Fatalf("%s: rows = %+v", label, rows)
		}
		for _, row := range rows {
			w, ok := ws[row.Key]
			if !ok || row.TTFTTimed != w.timed || fmtI(row.TTFTP50MS) != w.p50 || row.GenTimed != w.genTimed ||
				fmtF(row.GenTPS) != w.gen || row.Count != w.count || row.Failures != w.failed {
				t.Errorf("%s: %s = timed %d p50 %s gen timed %d gen %s count %d failed %d, want %+v", label, row.Key,
					row.TTFTTimed, fmtI(row.TTFTP50MS), row.GenTimed, fmtF(row.GenTPS), row.Count, row.Failures, w)
			}
		}
	}
	f := Filter{From: base, To: base + day}
	byName, err := s.Spans(ctx, SpanQuery{Filter: f, By: SpanByName})
	if err != nil {
		t.Fatal(err)
	}
	// m1: first tokens 0, 200, 500, 701, 800, 900; (500 + 701) / 2 rounds
	// down. Speeds 70 (Codex), 200, 500 and 600, whose median averages the
	// middle two.
	check("by name", byName.Spans, map[string]want{
		"llm:m1":    {6, "600", 4, "350", 9, 1},
		"llm:m2":    {1, "300", 1, "300", 1, 0},
		"llm:gpt":   {0, "nil", 0, "nil", 1, 0},
		"tool:Bash": {0, "nil", 0, "nil", 1, 0},
	})
	if tr := byName.Turn; tr.TTFTTimed != 0 || tr.TTFTP50MS != nil || tr.GenTimed != 0 || tr.GenTPS != nil {
		t.Errorf("turn row has a first token time or a speed: %+v", tr)
	}
	byType, err := s.Spans(ctx, SpanQuery{Filter: f, By: SpanByType})
	if err != nil {
		t.Fatal(err)
	}
	// All requests: first tokens 0 to 900 with 300 added, speeds 70, 200,
	// 300, 500 and 600.
	check("by type", byType.Spans, map[string]want{
		SpanLLM:     {7, "500", 5, "300", 11, 1},
		"tool:exec": {0, "nil", 0, "nil", 1, 0},
	})
	byType, err = s.Spans(ctx, SpanQuery{Filter: withRange(Filter{Agent: model.AgentCodex}, base, base+day), By: SpanByType})
	if err != nil {
		t.Fatal(err)
	}
	check("codex", byType.Spans, map[string]want{SpanLLM: {0, "nil", 1, "70", 2, 0}})
}
