package store

import (
	"context"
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

// LimitStats returns how much of each plan-limit window was in use in each
// bucket of [from, to). §16.18. Limits belong to the account, so of the
// filter only the period and the agent apply.
func (s *Store) LimitStats(ctx context.Context, q StatsQuery) (LimitStats, error) {
	bs, err := statsBuckets(q)
	if err != nil {
		return LimitStats{}, err
	}
	out := LimitStats{Buckets: bs, Series: []LimitSeries{}}
	byAgent, args := "", []any{q.From, q.To, q.From}
	if q.Agent != "" {
		byAgent, args = " AND agent = ?", []any{q.From, q.To, q.Agent, q.From, q.Agent}
	}

	type window struct {
		agent   string
		minutes int64
	}
	var keys []window
	readings := map[window][]limitReading{}
	// The readings in the period, then per window the newest one before it,
	// which may still be in force when the period begins. SQLite takes the
	// bare columns of a MAX() query from the row that holds the maximum.
	err = s.each(ctx, `SELECT agent, window_minutes, ts, used_percent, resets_at FROM rate_limit_samples
		WHERE ts >= ? AND ts < ?`+byAgent+`
		UNION ALL
		SELECT agent, window_minutes, MAX(ts), used_percent, resets_at FROM rate_limit_samples
		WHERE ts < ?`+byAgent+` GROUP BY agent, window_minutes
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
		peak := limitPeaks(bs, q.From, q.To, w.minutes, readings[w])
		ls := LimitSeries{Agent: w.agent, WindowMinutes: w.minutes, Peak: peak}
		known := false
		for _, p := range peak {
			if p != nil {
				ls.Max = max(ls.Max, *p)
				known = true
			}
		}
		if !known {
			continue
		}
		if err := s.r.QueryRowContext(ctx, "SELECT MIN(ts) FROM rate_limit_samples WHERE agent = ? AND window_minutes = ?",
			w.agent, w.minutes).Scan(&ls.First); err != nil {
			return LimitStats{}, err
		}
		out.Series = append(out.Series, ls)
	}
	return out, nil
}

// limitPeaks is the highest share in use in each bucket: the reading in
// force when the bucket begins, if the window has not reset since, and every
// reading taken in the bucket. rs is in time order.
func limitPeaks(bs []int64, from, to, window int64, rs []limitReading) []*float64 {
	peak := make([]*float64, len(bs))
	note := func(i int, v float64) {
		if peak[i] == nil || v > *peak[i] {
			peak[i] = &v
		}
	}
	j := 0 // the first reading at or after the bucket's start
	for i, b := range bs {
		start, end := max(b, from), to
		if i+1 < len(bs) {
			end = min(bs[i+1], to)
		}
		for j < len(rs) && rs[j].ts < start {
			j++
		}
		if j > 0 && start < rs[j-1].until(window) {
			note(i, rs[j-1].used)
		}
		for k := j; k < len(rs) && rs[k].ts < end; k++ {
			note(i, rs[k].used)
		}
	}
	return peak
}
