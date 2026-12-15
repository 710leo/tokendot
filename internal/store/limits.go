package store

import (
	"cmp"
	"context"
	"database/sql"
	"math"
	"slices"
)

// limitReading is one stored reading of a plan-limit window.
type limitReading struct {
	ts, resetsAt int64
	used         float64
}

// until is when the reading stops being in force: the window's reset, or
// one window length after the reading when the reset time is unknown.
func (r limitReading) until(window int64) int64 {
	if r.resetsAt > 0 {
		return r.resetsAt
	}
	return r.ts + window*60_000
}

// LimitStats returns how much of each plan-limit window was consumed in each
// bucket of [from, to). Limits belong to the account, so of the
// filter only the period and the agent apply.
func (s *Store) LimitStats(ctx context.Context, q StatsQuery) (LimitStats, error) {
	bs, err := statsBuckets(q)
	if err != nil {
		return LimitStats{}, err
	}
	out := LimitStats{Buckets: bs, Series: []LimitSeries{}}
	byAgent := ""
	args := []any{q.To, q.From, q.From, q.From}
	if q.Agent != "" {
		byAgent = " AND agent = ?"
		args = append(args, q.Agent)
	}

	type window struct {
		agent   string
		minutes int64
	}
	var keys []window
	readings := map[window][]limitReading{}
	// Load every reading inside [from, to) plus every earlier reading whose
	// cycle is still active at `from`, so each cycle's high-water mark before
	// `from` is exact even when concurrent sessions log out-of-order drops.
	err = s.each(ctx, `SELECT agent, window_minutes, ts, used_percent, resets_at FROM rate_limit_samples
		WHERE ts < ?
		  AND (ts >= ? OR resets_at > ? OR (resets_at = 0 AND ts >= ? - window_minutes * 60000))`+byAgent+`
		ORDER BY 1, 2, 3`, args, func(scan func(...any) error) error {
		var w window
		var r limitReading
		if err := scan(&w.agent, &w.minutes, &r.ts, &r.used, &r.resetsAt); err != nil {
			return err
		}
		if _, ok := readings[w]; !ok {
			keys = append(keys, w)
		}
		readings[w] = append(readings[w], r)
		return nil
	})
	if err != nil {
		return LimitStats{}, err
	}

	for _, w := range keys {
		var first int64
		if err := s.r.QueryRowContext(ctx, "SELECT MIN(ts) FROM rate_limit_samples WHERE agent = ? AND window_minutes = ?",
			w.agent, w.minutes).Scan(&first); err != nil {
			return LimitStats{}, err
		}
		used := limitDeltas(bs, q.From, q.To, w.minutes, first, readings[w])
		ls := LimitSeries{Agent: w.agent, WindowMinutes: w.minutes, Used: used, First: first}
		known := false
		for _, p := range used {
			if p != nil {
				ls.Total += *p
				ls.Max = max(ls.Max, *p)
				known = true
			}
		}
		if !known {
			continue
		}
		out.Series = append(out.Series, ls)
	}
	return out, nil
}

// cycleSlack is how far apart the reset times of two readings of one quota
// cycle can be. Codex's drift by up to seven minutes within a cycle, and a
// reading that missed the cycle started a new one whose whole share counted
// as consumed. A new cycle resets a window length after the last one, or
// hours to days off when the provider resets early.
const cycleSlack = 15 * 60_000

// limitCycle tracks the monotonic high-water mark of one active quota cycle.
// Concurrent sessions can report slightly older lower percentages for the same
// resets_at, so tracking the high-water mark per cycle prevents double counting.
type limitCycle struct {
	resetsAt int64
	until    int64
	hwm      float64
}

// limitDeltas computes quota percentage points consumed inside each bucket of
// [from, to) from time-ordered readings rs. Buckets before any active cycle or
// after all active cycles have expired without a new reading stay nil; idle
// buckets while a cycle is in force report 0.
func limitDeltas(bs []int64, from, to, window, first int64, rs []limitReading) []*float64 {
	out := make([]*float64, len(bs))
	var cycles []limitCycle

	pruneCycles := func(at int64) {
		n := 0
		for _, c := range cycles {
			if c.until > at {
				cycles[n] = c
				n++
			}
		}
		cycles = cycles[:n]
	}

	applyReading := func(r limitReading, bucketStart int64) float64 {
		pruneCycles(r.ts)
		idx := -1
		for i := range cycles {
			c := &cycles[i]
			if r.resetsAt > 0 && c.resetsAt > 0 {
				if abs64(c.resetsAt-r.resetsAt) <= cycleSlack {
					idx = i
					break
				}
			} else if r.resetsAt == 0 && c.resetsAt == 0 {
				idx = i
				break
			}
		}
		if idx >= 0 {
			c := &cycles[idx]
			if r.resetsAt > c.resetsAt {
				c.resetsAt = r.resetsAt
				c.until = r.resetsAt
			}
			if r.used > c.hwm {
				delta := r.used - c.hwm
				c.hwm = r.used
				return delta
			}
			return 0
		}

		// New cycle. Seed from 0% unless this is the window's earliest ever
		// reading and its cycle began before the current bucket (meaning prior
		// usage happened before TokenDot started recording).
		c := limitCycle{resetsAt: r.resetsAt, until: r.until(window), hwm: r.used}
		cycles = append(cycles, c)
		if r.used <= 0 {
			return 0
		}
		if r.ts <= first {
			if r.resetsAt <= 0 || r.resetsAt-window*60_000 < bucketStart {
				return 0
			}
		}
		return r.used
	}

	j := 0
	for j < len(rs) && rs[j].ts < from {
		applyReading(rs[j], from)
		j++
	}

	for i, b := range bs {
		start, end := max(b, from), to
		if i+1 < len(bs) {
			end = min(bs[i+1], to)
		}
		pruneCycles(start)
		activeAtStart := len(cycles) > 0
		var sum float64
		hasReading := false
		for j < len(rs) && rs[j].ts < end {
			sum += applyReading(rs[j], start)
			hasReading = true
			j++
		}
		if hasReading || activeAtStart {
			v := sum
			out[i] = &v
		}
	}
	return out
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// yieldSegment is one stretch of a quota cycle: from a reading to the first
// later one at least YieldSegmentPercent higher. Usage in (from, to] counts.
type yieldSegment struct {
	cycle    int // index into the cycles yieldSegments returns
	from, to int64
	used     float64
}

// yieldSegments cuts time-ordered readings rs into segments, and returns the
// reset time of each cycle they fall in. Only the cycle with the latest reset
// time cuts segments: a lower reading of the cycle it replaced is a late
// report from a concurrent session, and one of a cycle with an unknown reset
// cannot be placed.
func yieldSegments(rs []limitReading) ([]yieldSegment, []int64) {
	var segs []yieldSegment
	var resets []int64
	var from, peakAt int64
	var base, peak float64
	for _, r := range rs {
		if r.resetsAt <= 0 {
			continue
		}
		n := len(resets)
		if n > 0 && abs64(r.resetsAt-resets[n-1]) <= cycleSlack {
			resets[n-1] = max(resets[n-1], r.resetsAt)
			if r.used > peak {
				peak, peakAt = r.used, r.ts
			}
			if peak-base >= YieldSegmentPercent {
				segs = append(segs, yieldSegment{cycle: n - 1, from: from, to: peakAt, used: peak - base})
				from, base = peakAt, peak
			}
			continue
		}
		if n > 0 && r.resetsAt < resets[n-1] {
			continue
		}
		resets = append(resets, r.resetsAt)
		from, peakAt, base, peak = r.ts, r.ts, r.used, r.used
	}
	return segs, resets
}

// yieldRequest is one successful request as LimitYield sums it.
type yieldRequest struct {
	ts       int64
	model    string
	tokens   Tokens
	cost     float64
	unpriced bool
}

func tokenSum(t Tokens) int64 { return t.Input + t.Output + t.CacheRead + t.CacheWrite }

// yieldSample is one segment's usage per 1% of the window.
type yieldSample struct {
	tokens, uncached, output, cost float64
	unpriced                       bool
}

// LimitYield implements Store.
func (s *Store) LimitYield(ctx context.Context, f Filter) (LimitYield, error) {
	out := LimitYield{Windows: []LimitYieldWindow{}}
	if err := statsRange(f); err != nil {
		return out, err
	}
	byAgent := ""
	args := []any{f.From, f.To}
	if f.Agent != "" {
		byAgent = " AND agent = ?"
		args = append(args, f.Agent)
	}
	type window struct {
		agent   string
		minutes int64
	}
	var keys []window
	readings := map[window][]limitReading{}
	err := s.each(ctx, `SELECT agent, window_minutes, ts, used_percent, resets_at FROM rate_limit_samples
		WHERE ts >= ? AND ts < ?`+byAgent+` ORDER BY 1, 2, 3`, args, func(scan func(...any) error) error {
		var w window
		var r limitReading
		if err := scan(&w.agent, &w.minutes, &r.ts, &r.used, &r.resetsAt); err != nil {
			return err
		}
		if _, ok := readings[w]; !ok {
			keys = append(keys, w)
		}
		readings[w] = append(readings[w], r)
		return nil
	})
	if err != nil {
		return out, err
	}

	// One pass over the requests of the span of every segment, kept for the
	// agents whose segments they fall in.
	type cut struct {
		segs   []yieldSegment
		resets []int64
	}
	cuts := map[window]cut{}
	spans := map[string][2]int64{}
	for _, w := range keys {
		segs, resets := yieldSegments(readings[w])
		if len(segs) == 0 {
			continue
		}
		cuts[w] = cut{segs, resets}
		sp, ok := spans[w.agent]
		if !ok {
			sp = [2]int64{segs[0].from, segs[len(segs)-1].to}
		}
		spans[w.agent] = [2]int64{min(sp[0], segs[0].from), max(sp[1], segs[len(segs)-1].to)}
	}
	reqs, err := s.yieldRequests(ctx, spans)
	if err != nil {
		return out, err
	}
	for _, w := range keys {
		c, ok := cuts[w]
		if !ok {
			continue
		}
		out.Windows = append(out.Windows, yieldWindow(w.agent, w.minutes, c.segs, c.resets, reqs[w.agent]))
	}
	return out, nil
}

// yieldRequests reads the successful requests of each agent in spans that
// fall in its span (from, to], by agent and then time.
func (s *Store) yieldRequests(ctx context.Context, spans map[string][2]int64) (map[string][]yieldRequest, error) {
	out := map[string][]yieldRequest{}
	if len(spans) == 0 {
		return out, nil
	}
	lo, hi := int64(math.MaxInt64), int64(math.MinInt64)
	for _, sp := range spans {
		lo, hi = min(lo, sp[0]), max(hi, sp[1])
	}
	names := map[string]string{}
	err := s.each(ctx, `SELECT agent, ts, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_usd
		FROM requests WHERE ts > ? AND ts <= ? AND error_type IS NULL ORDER BY ts`,
		[]any{lo, hi}, func(scan func(...any) error) error {
			var agent string
			var r yieldRequest
			var cost sql.NullFloat64
			if err := scan(&agent, &r.ts, &r.model, &r.tokens.Input, &r.tokens.Output, &r.tokens.CacheRead, &r.tokens.CacheWrite, &cost); err != nil {
				return err
			}
			if sp, ok := spans[agent]; !ok || r.ts <= sp[0] || r.ts > sp[1] {
				return nil
			}
			if name, ok := names[r.model]; ok {
				r.model = name
			} else {
				names[r.model] = r.model
			}
			r.cost, r.unpriced = cost.Float64, !cost.Valid
			out[agent] = append(out[agent], r)
			return nil
		})
	return out, err
}

// yieldWindow sums reqs, sorted by time, into the segments of one window.
func yieldWindow(agent string, minutes int64, segs []yieldSegment, resets []int64, reqs []yieldRequest) LimitYieldWindow {
	w := LimitYieldWindow{Agent: agent, WindowMinutes: minutes, Segments: len(segs), Models: []LimitYieldRow{}, Cycles: []LimitYieldCycle{}}
	byModel := map[string][]yieldSample{}
	byCycle := make([]map[string][]yieldSample, len(resets))
	type use struct {
		tokens   Tokens
		cost     float64
		unpriced bool
	}
	j := 0
	for _, sg := range segs {
		for j < len(reqs) && reqs[j].ts <= sg.from {
			j++
		}
		per := map[string]*use{}
		var total int64
		for ; j < len(reqs) && reqs[j].ts <= sg.to; j++ {
			r := reqs[j]
			u := per[r.model]
			if u == nil {
				u = &use{}
				per[r.model] = u
			}
			u.tokens.Input += r.tokens.Input
			u.tokens.Output += r.tokens.Output
			u.tokens.CacheRead += r.tokens.CacheRead
			u.tokens.CacheWrite += r.tokens.CacheWrite
			u.cost += r.cost
			u.unpriced = u.unpriced || r.unpriced && tokenSum(r.tokens) > 0
			total += tokenSum(r.tokens)
		}
		if total == 0 {
			w.NoLocal++
			continue
		}
		top, topTokens := "", int64(-1)
		for m, u := range per {
			if n := tokenSum(u.tokens); n > topTokens || n == topTokens && m < top {
				top, topTokens = m, n
			}
		}
		if float64(topTokens) < YieldModelShare*float64(total) {
			w.Mixed++
			continue
		}
		u := per[top]
		x := yieldSample{
			tokens:   float64(tokenSum(u.tokens)) / sg.used,
			uncached: float64(u.tokens.Input+u.tokens.Output+u.tokens.CacheWrite) / sg.used,
			output:   float64(u.tokens.Output) / sg.used,
			cost:     u.cost / sg.used,
			unpriced: u.unpriced,
		}
		byModel[top] = append(byModel[top], x)
		if byCycle[sg.cycle] == nil {
			byCycle[sg.cycle] = map[string][]yieldSample{}
		}
		byCycle[sg.cycle][top] = append(byCycle[sg.cycle][top], x)
	}
	w.Models = yieldRows(byModel)
	for i, m := range byCycle {
		if m != nil {
			w.Cycles = append(w.Cycles, LimitYieldCycle{ResetsAt: resets[i], Start: resets[i] - minutes*60_000, Models: yieldRows(m)})
		}
	}
	return w
}

// yieldRows makes one row per model, most segments first.
func yieldRows(byModel map[string][]yieldSample) []LimitYieldRow {
	rows := make([]LimitYieldRow, 0, len(byModel))
	for m, xs := range byModel {
		rows = append(rows, yieldRow(m, xs))
	}
	slices.SortFunc(rows, func(a, b LimitYieldRow) int {
		return cmp.Or(cmp.Compare(b.Segments, a.Segments), cmp.Compare(a.Model, b.Model))
	})
	return rows
}

// yieldRow is the quantiles of one model's samples.
func yieldRow(m string, xs []yieldSample) LimitYieldRow {
	measure := func(get func(yieldSample) float64) []float64 {
		v := make([]float64, len(xs))
		for i, x := range xs {
			v[i] = get(x)
		}
		slices.Sort(v)
		return v
	}
	tokens := measure(func(x yieldSample) float64 { return x.tokens })
	row := LimitYieldRow{
		Model:     m,
		Segments:  len(xs),
		Tokens:    quantile(tokens, 0.5),
		TokensP25: quantile(tokens, 0.25),
		TokensP75: quantile(tokens, 0.75),
		Uncached:  quantile(measure(func(x yieldSample) float64 { return x.uncached }), 0.5),
		Output:    quantile(measure(func(x yieldSample) float64 { return x.output }), 0.5),
	}
	if !slices.ContainsFunc(xs, func(x yieldSample) bool { return x.unpriced }) {
		c := quantile(measure(func(x yieldSample) float64 { return x.cost }), 0.5)
		row.CostUSD = &c
	}
	return row
}
