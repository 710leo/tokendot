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
