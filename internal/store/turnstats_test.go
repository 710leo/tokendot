package store

import (
	"context"
	"database/sql"
	"slices"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

const sec = int64(1000)

func TestTurnTimeSplit(t *testing.T) {
	// A 100-second turn. Two tool calls overlap, an ask call sits inside them,
	// a request overlaps the second call, and a request and a call stick out
	// past the end.
	tt := &turnTime{start: 1000 * sec, end: 1100 * sec}
	at := func(s int64) int64 { return 1000*sec + s*sec }
	tt.add(&tt.model, at(0), 10*sec)
	tt.add(&tt.tool, at(10), 30*sec)
	tt.add(&tt.tool, at(20), 30*sec)
	tt.add(&tt.ask, at(30), 5*sec)
	tt.add(&tt.model, at(45), 15*sec)
	tt.add(&tt.model, at(90), 30*sec)
	tt.add(&tt.tool, at(95), 20*sec)
	tt.add(&tt.tool, at(-20), 10*sec) // wholly before the turn: dropped
	tt.add(&tt.model, at(100), 5*sec) // starts at the end: dropped
	got := tt.split()
	// model [0,10) [50,60) [90,95); tool [10,30) [35,50) [95,100); ask [30,35); other [60,90).
	if want := [5]int64{0, 25 * sec, 40 * sec, 5 * sec, 30 * sec}; got != want {
		t.Errorf("split = %v, want %v", got, want)
	}
	if len(tt.tool) != 3 || len(tt.model) != 3 {
		t.Errorf("clipping kept %d tool and %d model intervals, want 3 and 3", len(tt.tool), len(tt.model))
	}

	// The same turn when the requests know their first token, as in a1 of
	// turnFixture.
	tt = &turnTime{start: 1000 * sec, end: 1100 * sec}
	tt.request(at(0), 10*sec, ttftOf(4*sec)) // waits [0,4), generates [4,10)
	tt.add(&tt.tool, at(10), 30*sec)
	tt.add(&tt.tool, at(20), 30*sec)
	tt.add(&tt.ask, at(30), 5*sec)
	tt.request(at(45), 15*sec, ttftOf(8*sec))  // waits [45,53) under the call until 50, generates [53,60)
	tt.request(at(90), 30*sec, ttftOf(40*sec)) // the first token comes after the end: all wait
	tt.add(&tt.tool, at(95), 20*sec)
	got = tt.split()
	// wait [0,4) [50,53) [90,95); model [4,10) [53,60); tool, ask and other as above.
	if want := [5]int64{12 * sec, 13 * sec, 40 * sec, 5 * sec, 30 * sec}; got != want {
		t.Errorf("split with first tokens = %v, want %v", got, want)
	}

	// A first token at 0 or before the start is all model; one at the end is
	// all wait; an unknown one is all model.
	for _, c := range []struct {
		ttft sql.NullInt64
		want [5]int64
	}{
		{ttftOf(0), [5]int64{0, 10 * sec, 0, 0, 0}},
		{ttftOf(-sec), [5]int64{0, 10 * sec, 0, 0, 0}},
		{ttftOf(10 * sec), [5]int64{10 * sec, 0, 0, 0, 0}},
		{sql.NullInt64{}, [5]int64{0, 10 * sec, 0, 0, 0}},
	} {
		one := &turnTime{start: 0, end: 10 * sec}
		one.request(0, 10*sec, c.ttft)
		if got := one.split(); got != c.want {
			t.Errorf("ttft %v: split = %v, want %v", c.ttft, got, c.want)
		}
	}

	empty := &turnTime{start: 5, end: 5}
	empty.add(&empty.model, 0, 10)
	empty.request(0, 10, ttftOf(3))
	if got := empty.split(); got != [5]int64{} {
		t.Errorf("zero-length turn split = %v", got)
	}
	idle := &turnTime{start: 0, end: 7 * sec}
	if got := idle.split(); got != [5]int64{0, 0, 0, 0, 7 * sec} {
		t.Errorf("turn without spans split = %v", got)
	}
}

func ttftOf(ms int64) sql.NullInt64 { return sql.NullInt64{Int64: ms, Valid: true} }

// turnFixture holds, in the day buckets of [from, from+2 days), turns whose
// time composition is worked out by hand in TestTurnStats.
func turnFixture(t *testing.T) (*Store, int64) {
	s := statsStore(t)
	from := base + day
	b := Batch{Projects: statsProjects, Sessions: []model.Session{
		sess("claude-code:a", "", "/w/a", "/a.jsonl", from-day, from),
		sess("claude-code:a/sub", "claude-code:a", "/w/a", "/a/sub.jsonl", from, from),
		sess("codex:x", "", "/w/b", "/x.jsonl", from, from),
	}}
	turn := func(id, sid string, start int64, dur *int64, origin model.Origin, ended string) {
		b.Turns = append(b.Turns, model.Turn{ID: id, SessionID: sid, Agent: agentOf(sid), StartedAt: start, DurationMS: dur,
			Model: "m1", Origin: origin, Ended: ended, SrcOff: 1})
	}
	// span adds a request that started at start and ran for dur; ts is its
	// record, written in between. ttft is its time to first token, if any.
	span := func(id, sid, turnID string, start, dur int64, ttft ...int64) {
		r := rq(id, sid, start+dur/2, "m1", 10, 10, 0, 0)
		r.TurnID, r.StartedAt, r.DurationMS = turnID, start, &dur
		if len(ttft) > 0 {
			r.TTFTMS = &ttft[0]
		}
		b.Requests = append(b.Requests, r)
	}
	call := func(id, sid, turnID, name string, ts, dur int64) {
		b.ToolCalls = append(b.ToolCalls, model.ToolCall{ID: id, SessionID: sid, TurnID: turnID, TS: ts, Name: name,
			Kind: model.ToolOther, Origin: model.OriginHuman, OK: bptr(true), DurationMS: &dur, SrcOff: 2})
	}

	// a1, 100 s: the layout of TestTurnTimeSplit with first tokens. r1 waits
	// 4 s, r2 waits 8 s partly under a tool call, r3 waits past its end.
	a1 := from + hourMS
	turn("a1", "claude-code:a", a1, i64(100*sec), model.OriginHuman, model.TurnCompleted)
	span("a1-r1", "claude-code:a", "a1", a1, 10*sec, 4*sec)
	call("a1-c1", "claude-code:a", "a1", "Bash", a1+10*sec, 30*sec)
	call("a1-c2", "claude-code:a", "a1", "Read", a1+20*sec, 30*sec)
	call("a1-ask", "claude-code:a", "a1", "AskUserQuestion", a1+30*sec, 5*sec)
	span("a1-r2", "claude-code:a", "a1", a1+45*sec, 15*sec, 8*sec)
	span("a1-r3", "claude-code:a", "a1", a1+90*sec, 30*sec, 40*sec) // runs past the end
	call("a1-c3", "claude-code:a", "a1", "Agent", a1+95*sec, 20*sec)
	failed := rq("a1-err", "claude-code:a", a1+70*sec, "m1", 0, 0, 0, 0)
	failed.TurnID, failed.ErrorType = "a1", model.ErrServerError
	failed.TTFTMS = i64(20 * sec) // without a start or a duration it is no span
	b.Requests = append(b.Requests, failed)
	adv := rq("a1-adv", "claude-code:a", a1+70*sec, "m1", 10, 10, 0, 0) // advisor calls are not spans
	adv.TurnID, adv.Kind, adv.StartedAt, adv.DurationMS = "a1", model.KindAdvisor, a1+60*sec, i64(30*sec)
	b.Requests = append(b.Requests, adv)
	call("a1-other", "claude-code:a", "a4", "Bash", a1+60*sec, 30*sec) // another turn's call

	// x1, 60 s, Codex: one request has no start and is not drawn.
	x1 := from + 5*hourMS
	turn("x1", "codex:x", x1, i64(60*sec), model.OriginHuman, model.TurnCompleted)
	span("x1-r1", "codex:x", "x1", x1, 20*sec)
	noStart := rq("x1-r2", "codex:x", x1+50*sec, "gpt", 10, 10, 0, 0)
	noStart.TurnID, noStart.DurationMS = "x1", i64(10*sec)
	b.Requests = append(b.Requests, noStart)
	call("x1-exec", "codex:x", "x1", "exec", x1+20*sec, 10*sec)
	call("x1-ask", "codex:x", "x1", "request_user_input", x1+30*sec, 5*sec)

	// a2 is interrupted, in the second bucket, with nothing in it.
	turn("a2", "claude-code:a", from+day+hourMS, i64(50*sec), model.OriginHuman, model.TurnInterrupted)
	// a3 has no duration: a waited turn, but not a timed one.
	turn("a3", "claude-code:a", from+2*hourMS, nil, model.OriginHuman, model.TurnCompleted)
	// Not waited for: automation, a subagent, an open turn.
	turn("a4", "claude-code:a", from+3*hourMS, i64(10*sec), model.OriginAutomation, model.TurnCompleted)
	turn("s1", "claude-code:a/sub", from+hourMS+40*sec, i64(30*sec), model.OriginSubagent, model.TurnCompleted)
	span("s1-r1", "claude-code:a/sub", "s1", from+hourMS+40*sec, 30*sec)
	turn("a5", "claude-code:a", from+4*hourMS, nil, model.OriginHuman, model.TurnOpen)
	// p1 is in the previous period, covered by one request.
	p1 := from - 2*hourMS
	turn("p1", "claude-code:a", p1, i64(20*sec), model.OriginHuman, model.TurnCompleted)
	span("p1-r1", "claude-code:a", "p1", p1, 20*sec)
	applyOK(t, s, b)
	return s, from
}

func TestTurnStats(t *testing.T) {
	ctx := context.Background()
	s, from := turnFixture(t)
	q := StatsQuery{Filter: Filter{From: from, To: from + 2*day}, Bucket: BucketDay}
	got, err := s.TurnStats(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Buckets, []int64{from, from + day}) {
		t.Fatalf("buckets = %v", got.Buckets)
	}
	if !slices.Equal(got.Turns, []int64{3, 1}) || !slices.Equal(got.Timed, []int64{2, 1}) || !slices.Equal(got.Interrupted, []int64{0, 1}) {
		t.Errorf("turns %v timed %v interrupted %v, want [3 1] [2 1] [0 1]", got.Turns, got.Timed, got.Interrupted)
	}
	if fmtI(got.P50[0]) != "80000" || fmtI(got.P50[1]) != "50000" || got.P90[0] != nil || got.InterruptRate[1] != nil {
		t.Errorf("p50 %s %s p90 %s rate %s", fmtI(got.P50[0]), fmtI(got.P50[1]), fmtI(got.P90[0]), fmtF(got.InterruptRate[1]))
	}
	// a1: wait 12, model 13, tool 40, ask 5, other 30. x1: model 20, tool
	// 10, ask 5, other 25 (the request without a start). a2: other 50.
	want := map[string][]int64{
		TimeWait: {12 * sec, 0}, TimeModel: {33 * sec, 0}, TimeTool: {50 * sec, 0}, TimeAsk: {10 * sec, 0},
		TimeOther: {55 * sec, 50 * sec},
	}
	if len(got.Time) != len(TimeParts) {
		t.Fatalf("time has %d parts", len(got.Time))
	}
	for i, ts := range got.Time {
		if ts.Part != TimeParts[i] {
			t.Errorf("time[%d] is %s, want %s", i, ts.Part, TimeParts[i])
		}
		w := want[ts.Part]
		if !slices.Equal(ts.Values, w) || ts.TotalMS != w[0]+w[1] {
			t.Errorf("%s = %v total %d, want %v", ts.Part, ts.Values, ts.TotalMS, w)
		}
	}
	for i := range got.Buckets {
		var parts, durs int64
		for _, ts := range got.Time {
			parts += ts.Values[i]
		}
		durs = []int64{160 * sec, 50 * sec}[i]
		if parts != durs {
			t.Errorf("bucket %d: parts add up to %d, durations to %d", i, parts, durs)
		}
	}
	cur := got.Current
	if cur.Turns != 4 || cur.Timed != 3 || fmtI(cur.P50MS) != "60000" || cur.P90MS != nil || cur.Interrupted != 1 ||
		cur.InterruptRate != nil || cur.WaitMS != 12*sec || cur.ModelMS != 33*sec || cur.ToolMS != 50*sec ||
		cur.AskMS != 10*sec || cur.OtherMS != 105*sec {
		t.Errorf("current = %+v p50 %s", cur, fmtI(cur.P50MS))
	}
	prev := got.Previous
	if prev.Turns != 1 || prev.Timed != 1 || fmtI(prev.P50MS) != "20000" || prev.WaitMS != 0 || prev.ModelMS != 20*sec || prev.OtherMS != 0 {
		t.Errorf("previous = %+v p50 %s", prev, fmtI(prev.P50MS))
	}

	// With an origin filter, the waited turns are that origin's.
	q.Origin = string(model.OriginAutomation)
	if got, err = s.TurnStats(ctx, q); err != nil {
		t.Fatal(err)
	}
	if got.Current.Turns != 1 || got.Current.OtherMS != 10*sec || got.Previous.Turns != 0 {
		t.Errorf("automation: current %+v previous %+v", got.Current, got.Previous)
	}
	q.Origin, q.Agent = "", model.AgentCodex
	if got, err = s.TurnStats(ctx, q); err != nil {
		t.Fatal(err)
	}
	if got.Current.Turns != 1 || got.Current.WaitMS != 0 || got.Current.ModelMS != 20*sec || got.Current.OtherMS != 25*sec ||
		got.Current.AskMS != 5*sec {
		t.Errorf("codex: current %+v", got.Current)
	}
}

func TestTurnStatsByModel(t *testing.T) {
	ctx := context.Background()
	s := statsStore(t)
	from := base + day
	b := Batch{Projects: statsProjects, Sessions: []model.Session{
		sess("claude-code:a", "", "/w/a", "/a.jsonl", from-day, from),
		sess("codex:x", "", "/w/b", "/x.jsonl", from-day, from),
	}}
	add := func(id, sid, mdl string, start int64, dur *int64) {
		b.Turns = append(b.Turns, model.Turn{
			ID: id, SessionID: sid, Agent: agentOf(sid), StartedAt: start, DurationMS: dur,
			Model: mdl, Origin: model.OriginHuman, Ended: model.TurnCompleted, SrcOff: 1,
		})
	}
	// m-fast: 20 timed turns in bucket 0 (so P90 is computed), 2 in previous period.
	for i := range 20 {
		add(t.Name()+"-f-"+string(rune('a'+i)), "claude-code:a", "m-fast", from+int64(i)*minute, i64(int64(i+1)*sec))
	}
	add("f-prev-1", "claude-code:a", "m-fast", from-2*hourMS, i64(5*sec))
	add("f-prev-2", "claude-code:a", "m-fast", from-hourMS, i64(15*sec))
	// m-slow: 2 timed turns across both buckets, 1 untimed in current, none in previous.
	add("s-1", "codex:x", "m-slow", from+hourMS, i64(120*sec))
	add("s-2", "codex:x", "m-slow", from+day+hourMS, i64(180*sec))
	add("s-3", "codex:x", "m-slow", from+day+2*hourMS, nil)
	// Unknown model: 1 timed turn in bucket 1.
	add("u-1", "claude-code:a", "", from+day+3*hourMS, i64(40*sec))
	// Previous-only model: must not appear in ByModel.
	add("old-1", "claude-code:a", "m-old", from-3*hourMS, i64(90*sec))
	// Untimed-only model in current period: appears last with Timed 0.
	add("nt-1", "claude-code:a", "m-untimed", from+2*hourMS, nil)
	applyOK(t, s, b)

	got, err := s.TurnStats(ctx, StatsQuery{Filter: Filter{From: from, To: from + 2*day}, Bucket: BucketDay})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.ByModel) != 4 {
		t.Fatalf("by_model = %d, want 4: %+v", len(got.ByModel), got.ByModel)
	}
	wantOrder := []string{"m-fast", "m-slow", "", "m-untimed"}
	for i, w := range wantOrder {
		if got.ByModel[i].Model != w {
			t.Errorf("by_model[%d].Model = %q, want %q", i, got.ByModel[i].Model, w)
		}
	}
	fast := got.ByModel[0]
	if fast.Current.Turns != 20 || fast.Current.Timed != 20 || fmtI(fast.Current.P50MS) != "10500" || fast.Current.P90MS == nil ||
		fast.Previous.Turns != 2 || fast.Previous.Timed != 2 || fmtI(fast.Previous.P50MS) != "10000" || fast.Previous.P90MS != nil {
		t.Errorf("m-fast totals = cur %+v prev %+v", fast.Current, fast.Previous)
	}
	if !slices.Equal(fast.Timed, []int64{20, 0}) || fmtI(fast.P50[0]) != "10500" || fast.P90[0] == nil || fast.P50[1] != nil {
		t.Errorf("m-fast buckets = timed %v p50 %s/%s p90 %s/%s", fast.Timed, fmtI(fast.P50[0]), fmtI(fast.P50[1]), fmtI(fast.P90[0]), fmtI(fast.P90[1]))
	}
	slow := got.ByModel[1]
	if slow.Current.Turns != 3 || slow.Current.Timed != 2 || fmtI(slow.Current.P50MS) != "150000" || slow.Current.P90MS != nil ||
		slow.Previous.Turns != 0 || slow.Previous.P50MS != nil ||
		!slices.Equal(slow.Timed, []int64{1, 1}) || fmtI(slow.P50[0]) != "120000" || fmtI(slow.P50[1]) != "180000" {
		t.Errorf("m-slow = %+v", slow)
	}
	unk := got.ByModel[2]
	if unk.Current.Turns != 1 || unk.Current.Timed != 1 || fmtI(unk.Current.P50MS) != "40000" || !slices.Equal(unk.Timed, []int64{0, 1}) {
		t.Errorf("unknown = %+v", unk)
	}
	nt := got.ByModel[3]
	if nt.Current.Turns != 1 || nt.Current.Timed != 0 || nt.Current.P50MS != nil || !slices.Equal(nt.Timed, []int64{0, 0}) {
		t.Errorf("m-untimed = %+v", nt)
	}
	// Day-over-day comparison on a 2-day midnight-aligned range: day 2 [from+day, from+2*day) vs day 1 [from, from+day).
	wantDC := TurnDayCompare{CurrentFrom: from + day, CurrentTo: from + 2*day, PreviousFrom: from, PreviousTo: from + day}
	if got.DayCompare != wantDC {
		t.Errorf("day_compare = %+v, want %+v", got.DayCompare, wantDC)
	}
	// m-fast only ran on day 1 (prev), m-slow ran on both day 1 (120s) and day 2 (180s), unknown ran only on day 2 (40s).
	if fast.DayCurrentP50MS != nil || fmtI(fast.DayPreviousP50MS) != "10500" {
		t.Errorf("m-fast day compare = cur %s prev %s", fmtI(fast.DayCurrentP50MS), fmtI(fast.DayPreviousP50MS))
	}
	if fmtI(slow.DayCurrentP50MS) != "180000" || fmtI(slow.DayPreviousP50MS) != "120000" {
		t.Errorf("m-slow day compare = cur %s prev %s", fmtI(slow.DayCurrentP50MS), fmtI(slow.DayPreviousP50MS))
	}
	if fmtI(unk.DayCurrentP50MS) != "40000" || unk.DayPreviousP50MS != nil {
		t.Errorf("unknown day compare = cur %s prev %s", fmtI(unk.DayCurrentP50MS), fmtI(unk.DayPreviousP50MS))
	}

	// Sub-day range (< 24h) compares [from, to) against the same window 24 hours earlier.
	subFrom, subTo := from+day, from+day+6*hourMS
	sub, err := s.TurnStats(ctx, StatsQuery{Filter: Filter{From: subFrom, To: subTo}, Bucket: Bucket15Min})
	if err != nil {
		t.Fatal(err)
	}
	wantSubDC := TurnDayCompare{CurrentFrom: subFrom, CurrentTo: subTo, PreviousFrom: subFrom - day, PreviousTo: subTo - day}
	if sub.DayCompare != wantSubDC {
		t.Errorf("sub-day day_compare = %+v, want %+v", sub.DayCompare, wantSubDC)
	}
	// m-slow has s-2 (180s) in [subFrom, subTo) and s-1 (120s) in [subFrom-day, subTo-day).
	if len(sub.ByModel) != 2 || sub.ByModel[0].Model != "m-slow" ||
		fmtI(sub.ByModel[0].DayCurrentP50MS) != "180000" || fmtI(sub.ByModel[0].DayPreviousP50MS) != "120000" {
		t.Errorf("sub-day by_model = %+v", sub.ByModel)
	}
	// Partial overlap between [subFrom-day, subTo-day) and previous(q) on a 15-hour range must not double-count.
	partFrom, partTo := from+day, from+day+15*hourMS
	part, err := s.TurnStats(ctx, StatsQuery{Filter: Filter{From: partFrom, To: partTo}, Bucket: BucketHour})
	if err != nil {
		t.Fatal(err)
	}
	if len(part.ByModel) != 2 || fmtI(part.ByModel[0].DayCurrentP50MS) != "180000" || fmtI(part.ByModel[0].DayPreviousP50MS) != "120000" {
		t.Errorf("15h overlap by_model = %+v", part.ByModel)
	}
}

// TestTurnStatsAgreesWithHeads checks TurnStats against the waited turns of
// Heads, and that the time parts always add up to the turns' durations.
func TestTurnStatsAgreesWithHeads(t *testing.T) {
	ctx := context.Background()
	s, d := loadedDataset(t)
	durs := map[string]int64{}
	for _, tn := range d.turns {
		if tn.DurationMS != nil {
			durs[tn.ID] = *tn.DurationMS
		}
	}
	for _, f := range testFilters(t, s) {
		f := withRange(f, genStart+2*day+17*minute, genEnd-3*minute)
		got, err := s.TurnStats(ctx, StatsQuery{Filter: f, Bucket: BucketDay, TZ: "America/New_York"})
		if err != nil {
			t.Fatal(err)
		}
		h, err := s.Heads(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range []struct {
			name string
			tt   TurnTotals
			h    Heads
		}{{"current", got.Current, h.Current}, {"previous", got.Previous, h.Previous}} {
			if p.tt.Turns != p.h.WaitedTurns || p.tt.Timed != p.h.TurnTimed || p.tt.Interrupted != p.h.InterruptedTurns ||
				!eqPtr(p.tt.P50MS, p.h.TurnP50MS) || !eqPtr(p.tt.P90MS, p.h.TurnP90MS) || !nearPtr(p.tt.InterruptRate, p.h.InterruptRate) {
				t.Errorf("%+v %s: turn stats %+v, heads %+v", f, p.name, p.tt, p.h)
			}
		}
		var turns, timed, parts, wait int64
		for i := range got.Buckets {
			turns += got.Turns[i]
			timed += got.Timed[i]
			for _, ts := range got.Time {
				parts += ts.Values[i]
				if ts.Values[i] < 0 {
					t.Errorf("%+v: negative %s in bucket %d", f, ts.Part, i)
				}
				if ts.Part == TimeWait {
					wait += ts.Values[i]
				}
			}
		}
		if turns != got.Current.Turns || timed != got.Current.Timed {
			t.Errorf("%+v: buckets add up to %d turns, %d timed; totals %+v", f, turns, timed, got.Current)
		}
		var mTurns, mTimed int64
		mBucketTimed := make([]int64, len(got.Buckets))
		for i, m := range got.ByModel {
			if m.Current.Turns <= 0 {
				t.Errorf("%+v: by_model[%d] %q has %d current turns", f, i, m.Model, m.Current.Turns)
			}
			if i > 0 {
				prev := got.ByModel[i-1]
				if prev.Current.Timed < m.Current.Timed ||
					(prev.Current.Timed == m.Current.Timed && prev.Current.Turns < m.Current.Turns) {
					t.Errorf("%+v: by_model out of order at %d: %+v before %+v", f, i, prev.Current, m.Current)
				}
			}
			mTurns += m.Current.Turns
			mTimed += m.Current.Timed
			var mt int64
			for b, v := range m.Timed {
				mt += v
				mBucketTimed[b] += v
			}
			if mt != m.Current.Timed {
				t.Errorf("%+v: model %q bucket timed %d != total %d", f, m.Model, mt, m.Current.Timed)
			}
		}
		if mTurns != got.Current.Turns || mTimed != got.Current.Timed || !slices.Equal(mBucketTimed, got.Timed) {
			t.Errorf("%+v: by_model sums turns=%d/%d timed=%d/%d buckets=%v/%v", f, mTurns, got.Current.Turns, mTimed, got.Current.Timed, mBucketTimed, got.Timed)
		}
		if f.Model != "" && len(got.ByModel) == 1 {
			m := got.ByModel[0]
			if m.Model != f.Model || !eqPtr(m.Current.P50MS, got.Current.P50MS) || !eqPtr(m.Current.P90MS, got.Current.P90MS) ||
				!eqPtr(m.Previous.P50MS, got.Previous.P50MS) || !eqPtr(m.Previous.P90MS, got.Previous.P90MS) {
				t.Errorf("%+v: single-model by_model %+v disagrees with totals %+v / %+v", f, m, got.Current, got.Previous)
			}
		}
		// The waited turns' durations, from the oracle.
		waited := f.Origin
		if waited == "" {
			waited = string(model.OriginHuman)
		}
		var want int64
		for _, tn := range d.turns {
			if tn.Ended != model.TurnOpen && string(tn.Origin) == waited && tn.DurationMS != nil &&
				d.keep(f, tn.SessionID, tn.StartedAt, tn.Model, tn.Origin) {
				want += durs[tn.ID]
			}
		}
		cur := got.Current
		sum := cur.WaitMS + cur.ModelMS + cur.ToolMS + cur.AskMS + cur.OtherMS
		if parts != want || sum != want || wait != cur.WaitMS {
			t.Errorf("%+v: parts add up to %d (totals %d), durations to %d; wait %d (total %d)", f, parts, sum, want, wait, cur.WaitMS)
		}
	}
}
