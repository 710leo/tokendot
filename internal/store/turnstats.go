package store

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

const dayMS = 24 * hourMS

// dayCompareSpan returns the two windows for per-model day-over-day comparison:
// when [from, to) covers at least a day, the last day vs the day before it
// (calendar-aligned when to falls on local midnight, 24h windows otherwise);
// when shorter than a day, [from, to) vs the same window 24 hours earlier.
func dayCompareSpan(from, to int64, loc *time.Location) TurnDayCompare {
	t := time.UnixMilli(to).In(loc)
	if t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 && t.Nanosecond() == 0 {
		y, m, d := t.Date()
		curFrom := time.Date(y, m, d-1, 0, 0, 0, 0, loc).UnixMilli()
		if curFrom >= from {
			prevFrom := time.Date(y, m, d-2, 0, 0, 0, 0, loc).UnixMilli()
			return TurnDayCompare{CurrentFrom: curFrom, CurrentTo: to, PreviousFrom: prevFrom, PreviousTo: curFrom}
		}
	}
	if to-from >= dayMS {
		curFrom := to - dayMS
		return TurnDayCompare{CurrentFrom: curFrom, CurrentTo: to, PreviousFrom: curFrom - dayMS, PreviousTo: curFrom}
	}
	if to <= dayMS {
		return TurnDayCompare{CurrentFrom: from, CurrentTo: to}
	}
	return TurnDayCompare{CurrentFrom: from, CurrentTo: to, PreviousFrom: max(from-dayMS, 0), PreviousTo: to - dayMS}
}

// TurnStats returns the turns somebody waited for that started in [from, to),
// and those of the period before it for the totals; §16.10.
func (s *Store) TurnStats(ctx context.Context, q StatsQuery) (TurnStats, error) {
	if err := statsRange(q.Filter); err != nil {
		return TurnStats{}, err
	}
	loc, err := loadLocation(q.TZ)
	if err != nil {
		return TurnStats{}, err
	}
	bs, err := buckets(q.From, q.To, q.Bucket, loc)
	if err != nil {
		return TurnStats{}, err
	}
	dc := dayCompareSpan(q.From, q.To, loc)
	n := len(bs)
	out := TurnStats{Buckets: bs, Turns: make([]int64, n), Timed: make([]int64, n), P50: make([]*int64, n),
		P90: make([]*int64, n), Interrupted: make([]int64, n), InterruptRate: make([]*float64, n),
		Time: make([]TimeSeries, len(TimeParts)), ByModel: []TurnModelSeries{}, DayCompare: dc}
	for i, p := range TimeParts {
		out.Time[i] = TimeSeries{Part: p, Values: make([]int64, n)}
	}

	span := q.Filter
	prevFrom := previous(q.Filter).From
	span.From = prevFrom
	turns, err := s.waitedTurns(ctx, span)
	if err != nil {
		return TurnStats{}, err
	}
	// When the selected range is shorter than a day, the 24h-earlier comparison
	// window starts before prevFrom; read only the non-overlapping prefix.
	var extraDayPrev []waitedTurn
	if extraTo := min(dc.PreviousTo, prevFrom); dc.PreviousFrom < extraTo {
		ef := q.Filter
		ef.From, ef.To = dc.PreviousFrom, extraTo
		if extraDayPrev, err = s.waitedTurns(ctx, ef); err != nil {
			return TurnStats{}, err
		}
	}
	timed := map[string]*turnTime{}
	for _, t := range turns {
		if t.dur.Valid {
			timed[t.id] = &turnTime{start: t.started, end: t.started + max(t.dur.Int64, 0)}
		}
	}
	if err := s.spansOfTurns(ctx, timed); err != nil {
		return TurnStats{}, err
	}

	type modelAcc struct {
		model       string
		curTurns    int64
		prevTurns   int64
		curDurs     []int64
		prevDurs    []int64
		dayCurDurs  []int64
		dayPrevDurs []int64
		per         [][]int64
	}
	byModel := map[string]*modelAcc{}
	modelOf := func(name string) *modelAcc {
		m := byModel[name]
		if m == nil {
			m = &modelAcc{model: name}
			byModel[name] = m
		}
		return m
	}

	per := make([][]int64, n)
	var curDurs, prevDurs []int64
	for _, t := range turns {
		cur := t.started >= q.From
		tot := &out.Previous
		if cur {
			tot = &out.Current
		}
		m := modelOf(t.model)
		i := bucketIndex(bs, t.started)
		tot.Turns++
		if cur {
			out.Turns[i]++
			m.curTurns++
		} else {
			m.prevTurns++
		}
		if t.interrupted {
			tot.Interrupted++
			if cur {
				out.Interrupted[i]++
			}
		}
		tt := timed[t.id]
		if tt == nil {
			continue
		}
		if t.started >= dc.CurrentFrom && t.started < dc.CurrentTo {
			m.dayCurDurs = append(m.dayCurDurs, t.dur.Int64)
		}
		if t.started >= dc.PreviousFrom && t.started < dc.PreviousTo {
			m.dayPrevDurs = append(m.dayPrevDurs, t.dur.Int64)
		}
		parts := tt.split()
		tot.WaitMS += parts[0]
		tot.ModelMS += parts[1]
		tot.ToolMS += parts[2]
		tot.AskMS += parts[3]
		tot.OtherMS += parts[4]
		if !cur {
			prevDurs = append(prevDurs, t.dur.Int64)
			m.prevDurs = append(m.prevDurs, t.dur.Int64)
			continue
		}
		curDurs = append(curDurs, t.dur.Int64)
		per[i] = append(per[i], t.dur.Int64)
		m.curDurs = append(m.curDurs, t.dur.Int64)
		if m.per == nil {
			m.per = make([][]int64, n)
		}
		m.per[i] = append(m.per[i], t.dur.Int64)
		for k, v := range parts {
			out.Time[k].Values[i] += v
			out.Time[k].TotalMS += v
		}
	}
	for _, t := range extraDayPrev {
		if !t.dur.Valid {
			continue
		}
		if t.started >= dc.PreviousFrom && t.started < dc.PreviousTo {
			if m := byModel[t.model]; m != nil {
				m.dayPrevDurs = append(m.dayPrevDurs, t.dur.Int64)
			}
		}
	}
	for i, xs := range per {
		out.Timed[i] = int64(len(xs))
		out.P50[i], out.P90[i] = p50p90(xs)
		out.InterruptRate[i] = rate(out.Interrupted[i], out.Turns[i])
	}
	for _, p := range []struct {
		t    *TurnTotals
		durs []int64
	}{{&out.Current, curDurs}, {&out.Previous, prevDurs}} {
		p.t.Timed = int64(len(p.durs))
		p.t.P50MS, p.t.P90MS = p50p90(p.durs)
		p.t.InterruptRate = rate(p.t.Interrupted, p.t.Turns)
	}
	models := make([]*modelAcc, 0, len(byModel))
	for _, m := range byModel {
		if m.curTurns > 0 {
			models = append(models, m)
		}
	}
	slices.SortFunc(models, func(a, b *modelAcc) int {
		if c := cmp.Compare(len(b.curDurs), len(a.curDurs)); c != 0 {
			return c
		}
		if c := cmp.Compare(b.curTurns, a.curTurns); c != 0 {
			return c
		}
		return cmp.Compare(a.model, b.model)
	})
	for _, m := range models {
		ms := TurnModelSeries{
			Model: m.model,
			Timed: make([]int64, n),
			P50:   make([]*int64, n),
			P90:   make([]*int64, n),
			Current: TurnModelTotals{
				Turns: m.curTurns,
				Timed: int64(len(m.curDurs)),
			},
			Previous: TurnModelTotals{
				Turns: m.prevTurns,
				Timed: int64(len(m.prevDurs)),
			},
			DayCurrentP50MS:  median(m.dayCurDurs),
			DayPreviousP50MS: median(m.dayPrevDurs),
		}
		ms.Current.P50MS, ms.Current.P90MS = p50p90(m.curDurs)
		ms.Previous.P50MS, ms.Previous.P90MS = p50p90(m.prevDurs)
		for i, xs := range m.per {
			ms.Timed[i] = int64(len(xs))
			ms.P50[i], ms.P90[i] = p50p90(xs)
		}
		out.ByModel = append(out.ByModel, ms)
	}
	return out, nil
}

// waitedTurn is one finished turn somebody waited for.
type waitedTurn struct {
	id          string
	started     int64
	dur         sql.NullInt64
	interrupted bool
	model       string
}

// waitedTurns returns the finished turns of origin human, or of the filtered
// origin, that started in f, as Heads counts its waited turns.
func (s *Store) waitedTurns(ctx context.Context, f Filter) ([]waitedTurn, error) {
	sc := scope{Filter: f}
	w, args := where(sc, turnFilter, "t.ended != 'open'", "t.origin = ?")
	var out []waitedTurn
	err := s.each(ctx, `SELECT t.id, t.started_at, t.duration_ms, t.ended = ?, COALESCE(t.model, '') FROM turns t`+sessionJoin(sc, "", "t")+w,
		append([]any{model.TurnInterrupted, cmp.Or(f.Origin, string(model.OriginHuman))}, args...),
		func(scan func(...any) error) error {
			var t waitedTurn
			if err := scan(&t.id, &t.started, &t.dur, &t.interrupted, &t.model); err != nil {
				return err
			}
			out = append(out, t)
			return nil
		})
	return out, err
}

// interval is a half-open range [from, to) of unix milliseconds.
type interval struct{ from, to int64 }

// turnTime is the range of one timed turn and the parts of it its spans
// cover, already clipped to the range.
type turnTime struct {
	start, end             int64
	ask, tool, model, wait []interval
}

// add clips [from, from+dur) to the turn and keeps what is left in *ivs.
func (t *turnTime) add(ivs *[]interval, from, dur int64) {
	iv := interval{max(from, t.start), min(from+dur, t.end)}
	if iv.from < iv.to {
		*ivs = append(*ivs, iv)
	}
}

// request adds a model request that started at from and ran for dur. With a
// time to first token, clipped into [0, dur], the time before the first token
// is wait and the rest is model; without one, all of it is model (§16.16).
func (t *turnTime) request(from, dur int64, ttft sql.NullInt64) {
	if !ttft.Valid {
		t.add(&t.model, from, dur)
		return
	}
	first := min(max(ttft.Int64, 0), dur)
	t.add(&t.wait, from, first)
	t.add(&t.model, from+first, dur-first)
}

// split divides the turn by what covers each moment: a call to one of
// AskTools first, then any other tool call, then a model request generating,
// then one waiting for its first token; what none of them covers is other.
// The parts are in TimeParts order and add up to the turn's duration.
func (t *turnTime) split() [5]int64 {
	ask := covered(t.ask)
	tool := covered(slices.Concat(t.ask, t.tool))
	gen := covered(slices.Concat(t.ask, t.tool, t.model))
	all := covered(slices.Concat(t.ask, t.tool, t.model, t.wait))
	return [5]int64{all - gen, gen - tool, tool - ask, ask, t.end - t.start - all}
}

// covered returns the length of the union of ivs, which it sorts.
func covered(ivs []interval) int64 {
	if len(ivs) == 0 {
		return 0
	}
	slices.SortFunc(ivs, func(a, b interval) int { return cmp.Compare(a.from, b.from) })
	var sum int64
	cur := ivs[0]
	for _, iv := range ivs[1:] {
		if iv.from > cur.to {
			sum += cur.to - cur.from
			cur = iv
			continue
		}
		cur.to = max(cur.to, iv.to)
	}
	return sum + cur.to - cur.from
}

// spanSlackMS widens the time range the spans of a set of turns are looked
// for in. A Codex turn's start is stored in whole seconds, so its computed
// end can come a little before the record of its last request.
const spanSlackMS = hourMS

// spansOfTurns adds to each turn the spans that belong to it: model requests
// with a known start and duration, split at their first token when it is
// known, and tool calls with a known duration, which start at their ts.
// Requests and tool calls have no index on turn_id, so they are read by time
// and matched to the turns here: a span starts after its turn does, and a
// request's record is written between its start and its end. Codex requests
// from files without token_usage_record have no start and are left out, so
// their time falls into other.
func (s *Store) spansOfTurns(ctx context.Context, turns map[string]*turnTime) error {
	if len(turns) == 0 {
		return nil
	}
	lo, hi := int64(1<<62), int64(0)
	for _, t := range turns {
		lo, hi = min(lo, t.start), max(hi, t.end)
	}
	lo, hi = lo-spanSlackMS, hi+spanSlackMS
	err := s.each(ctx, `SELECT r.turn_id, r.started_at, r.duration_ms, r.ttft_ms FROM requests r
		WHERE r.ts >= ? AND r.ts < ? AND r.kind = 'message' AND r.turn_id IS NOT NULL
		  AND r.started_at > 0 AND r.duration_ms > 0`, []any{lo, hi}, func(scan func(...any) error) error {
		var id string
		var from, dur int64
		var ttft sql.NullInt64
		if err := scan(&id, &from, &dur, &ttft); err != nil {
			return err
		}
		if t := turns[id]; t != nil {
			t.request(from, dur, ttft)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return s.each(ctx, `SELECT t.turn_id, t.name, t.ts, t.duration_ms FROM tool_calls t
		WHERE t.ts >= ? AND t.ts < ? AND t.turn_id IS NOT NULL AND t.duration_ms > 0`, []any{lo, hi},
		func(scan func(...any) error) error {
			var id, name string
			var from, dur int64
			if err := scan(&id, &name, &from, &dur); err != nil {
				return err
			}
			t := turns[id]
			switch {
			case t == nil:
			case slices.Contains(AskTools, name):
				t.add(&t.ask, from, dur)
			default:
				t.add(&t.tool, from, dur)
			}
			return nil
		})
}
