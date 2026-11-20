package insight

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/710leo/tokendot/internal/detect"
	"github.com/710leo/tokendot/internal/model"
)

// Rule metric IDs computed here. Metrics shared with the findings page use
// the detector's ID (detect.*) so the two pages can be cross-referenced.
const (
	MetricTopModelShare     = "top_model_cost_share"       // cost share of the model that cost the most
	MetricCacheReadShare    = "cache_read_share"           // cache reads as a share of all tokens
	MetricSubagentSessions  = "subagent_session_share"     // human sessions that ran at least one subagent
	MetricInterruptedTurns  = "interrupted_human_turns"    // human turns that ended interrupted, of those that ended
	MetricConcurrentMedian  = "concurrent_sessions_median" // other sessions running when a human turn starts, median
	MetricInterruptRate     = "interrupt_rate"             // interrupt events per human turn
	MetricTurnP50           = "turn_p50_ms"                // human turn duration, median
	MetricTurnP99           = "turn_p99_ms"                // human turn duration, 99th percentile
	MetricHumanTurnsPerSess = "human_turns_per_session"    // human turns per human session, mean
)

const (
	unitCount   = "count"
	unitPercent = "percent"
	unitMS      = "ms"
)

// dimensionMetrics lists each dimension's rule metrics, §14.6.
var dimensionMetrics = map[string][]string{
	DimPrompting: {detect.OpenerWithoutAnchor},
	DimContext:   {detect.CacheRebuild, detect.ContextPressure},
	DimTooling:   {MetricTopModelShare, MetricCacheReadShare, MetricSubagentSessions, detect.AdvisorCost},
	DimIteration: {detect.ToolFailureLoop, MetricInterruptedTurns},
	DimWorkflow:  {MetricConcurrentMedian},
	DimQuality:   {detect.UnverifiedEdits},
	DimKnowledge: {},
	DimAutonomy:  {MetricInterruptRate, MetricTurnP50, MetricTurnP99, MetricHumanTurnsPerSess},
}

// dimensionBehaviors lists each dimension's behaviors, §14.6.
var dimensionBehaviors = map[string][]string{
	DimPrompting: {BehaviorStatesGoal, BehaviorGivesScope, BehaviorGivesDoneCrit, BehaviorGivesExample},
	DimContext:   {BehaviorAlignsFirst, BehaviorPointsContext},
	DimTooling:   {},
	DimIteration: {BehaviorIterates},
	DimWorkflow:  {BehaviorClosesLoop},
	DimQuality:   {BehaviorQuestions, BehaviorVerifiesClaims},
	DimKnowledge: {BehaviorWritesDownRules},
	DimAutonomy:  {},
}

var detectorUnits = map[string]string{
	detect.OpenerWithoutAnchor: unitPercent,
	detect.CacheRebuild:        unitCount,
	detect.ContextPressure:     unitCount,
	detect.AdvisorCost:         unitPercent,
	detect.ToolFailureLoop:     unitCount,
	detect.UnverifiedEdits:     unitPercent,
}

// ruleMetrics computes every rule metric for the current and previous window.
// Detector metrics come from the findings result when the detector is there,
// and otherwise from a private detection engine over the same data, so the
// numbers always match the findings page.
func (e *Engine) ruleMetrics(ctx context.Context, sp *sampling, now time.Time, loc *time.Location) (map[string]RuleMetric, error) {
	out := map[string]RuleMetric{}
	fromFindings := map[string]detect.Finding{}
	for _, f := range sp.findings.Findings {
		fromFindings[f.ID] = f
	}
	var fallback *detect.Result
	for id, unit := range detectorUnits {
		f, ok := fromFindings[id]
		if !ok {
			if fallback == nil {
				r, err := e.metrics.Findings(ctx, detect.Query{Now: now.UnixMilli(), TZ: loc.String()})
				if err != nil {
					return nil, fmt.Errorf("insight: detector metrics: %w", err)
				}
				fallback = &r
			}
			for _, ff := range fallback.Findings {
				if ff.ID == id {
					f, ok = ff, true
				}
			}
		}
		m := RuleMetric{ID: id, Unit: unit}
		if v := f.Metric.Values; ok && len(v) >= 2 {
			m.Current, m.Previous = clonePtr(v[len(v)-1]), clonePtr(v[len(v)-2])
		}
		out[id] = m
	}

	q := querier{e.store.Reader()}
	for _, w := range []struct {
		win     window
		current bool
	}{{sp.cur, true}, {sp.prev, false}} {
		vals, err := windowMetrics(ctx, q, sp.sessions, w.win)
		if err != nil {
			return nil, err
		}
		for id, v := range vals {
			m := out[id]
			m.ID = id
			m.Unit = sqlUnits[id]
			if w.current {
				m.Current = v
			} else {
				m.Previous = v
			}
			out[id] = m
		}
	}
	return out, nil
}

var sqlUnits = map[string]string{
	MetricTopModelShare:     unitPercent,
	MetricCacheReadShare:    unitPercent,
	MetricSubagentSessions:  unitPercent,
	MetricInterruptedTurns:  unitPercent,
	MetricConcurrentMedian:  unitCount,
	MetricInterruptRate:     unitPercent,
	MetricTurnP50:           unitMS,
	MetricTurnP99:           unitMS,
	MetricHumanTurnsPerSess: unitCount,
}

func clonePtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func ratio(n, d float64) *float64 {
	if d == 0 {
		return nil
	}
	v := n * 100 / d
	return &v
}

// windowMetrics computes the metrics that have no detector over one window.
// TokenDot's own calls are left out. Session-based metrics look at "human
// sessions": top-level sessions started in the window whose own message
// requests are mostly human, the population the sample is drawn from.
func windowMetrics(ctx context.Context, q querier, sessions map[string]*sessionRow, w window) (map[string]*float64, error) {
	out := map[string]*float64{}

	// Tooling: cost and token mix.
	var total, top float64
	err := q.each(ctx, `SELECT COALESCE(SUM(cost_usd), 0) FROM requests WHERE ts >= ? AND ts < ? AND origin <> ? GROUP BY model`,
		[]any{w.from, w.to, model.OriginTokenDot}, func(scan func(...any) error) error {
			var c float64
			if err := scan(&c); err != nil {
				return err
			}
			total += c
			top = max(top, c)
			return nil
		})
	if err != nil {
		return nil, err
	}
	out[MetricTopModelShare] = ratio(top, total)
	var in, outT, cr, cw int64
	err = q.each(ctx, `SELECT COALESCE(SUM(input_tokens), 0), COALESCE(SUM(output_tokens), 0), COALESCE(SUM(cache_read_tokens), 0),
			COALESCE(SUM(cache_write_tokens), 0) FROM requests WHERE ts >= ? AND ts < ? AND origin <> ?`,
		[]any{w.from, w.to, model.OriginTokenDot}, func(scan func(...any) error) error { return scan(&in, &outT, &cr, &cw) })
	if err != nil {
		return nil, err
	}
	out[MetricCacheReadShare] = ratio(float64(cr), float64(in+outT+cr+cw))

	// Human sessions of the window.
	origins, err := majority(ctx, q, w.from)
	if err != nil {
		return nil, err
	}
	human := map[string]bool{}
	withChild := map[string]bool{}
	for _, s := range sessions {
		if s.top == s.id && s.started >= w.from && s.started < w.to && origins[s.id] == string(model.OriginHuman) {
			human[s.id] = true
		}
	}
	for _, s := range sessions {
		if s.top != s.id && human[s.top] {
			withChild[s.top] = true
		}
	}
	out[MetricSubagentSessions] = ratio(float64(len(withChild)), float64(len(human)))

	// Turns. Turns of other sessions are needed back to a day before the
	// window to know what was running when the first turns started.
	type turn struct {
		session      string
		start, end   int64
		human, ended bool
		interrupted  bool
		duration     *int64
	}
	var humanTurns []turn
	running := map[string][][2]int64{} // top-level session -> intervals with a known end
	err = q.each(ctx, `SELECT session_id, started_at, duration_ms, origin, ended FROM turns WHERE started_at >= ? AND started_at < ?`,
		[]any{w.from - 24*3600*1000, w.to}, func(scan func(...any) error) error {
			var t turn
			var dur sql.NullInt64
			var origin, ended string
			if err := scan(&t.session, &t.start, &dur, &origin, &ended); err != nil {
				return err
			}
			if dur.Valid {
				t.duration = &dur.Int64
				t.end = t.start + dur.Int64
				if s, ok := sessions[t.session]; ok {
					running[s.top] = append(running[s.top], [2]int64{t.start, t.end})
				}
			}
			if origin == string(model.OriginHuman) && human[t.session] && t.start >= w.from {
				t.ended = ended != model.TurnOpen
				t.interrupted = ended == model.TurnInterrupted
				humanTurns = append(humanTurns, t)
			}
			return nil
		})
	if err != nil {
		return nil, err
	}

	var ended, interrupted int
	var durations []int64
	for _, t := range humanTurns {
		if !t.ended {
			continue
		}
		ended++
		if t.interrupted {
			interrupted++
		}
		if t.duration != nil {
			durations = append(durations, *t.duration)
		}
	}
	out[MetricInterruptedTurns] = ratio(float64(interrupted), float64(ended))
	out[MetricTurnP50] = medianInt(durations)
	out[MetricTurnP99] = percentileInt(durations, 99)
	if len(human) > 0 {
		v := float64(len(humanTurns)) / float64(len(human))
		out[MetricHumanTurnsPerSess] = &v
	}

	// Interrupt events in human sessions, per human turn.
	events := 0
	err = q.each(ctx, `SELECT session_id, COUNT(*) FROM session_events WHERE kind = 'interrupt' AND ts >= ? GROUP BY 1`,
		[]any{w.from}, func(scan func(...any) error) error {
			var sid string
			var n int
			if err := scan(&sid, &n); err != nil {
				return err
			}
			if human[sid] {
				events += n
			}
			return nil
		})
	if err != nil {
		return nil, err
	}
	out[MetricInterruptRate] = ratio(float64(events), float64(len(humanTurns)))

	// Concurrency: for each human turn, the other top-level sessions that
	// had a turn running at the moment it started.
	for sid, iv := range running {
		slices.SortFunc(iv, func(a, b [2]int64) int { return cmp.Compare(a[0], b[0]) })
		running[sid] = iv
	}
	var concurrent []float64
	for _, t := range humanTurns {
		n := 0
		for sid, iv := range running {
			if sid != t.session && activeAt(iv, t.start) {
				n++
			}
		}
		concurrent = append(concurrent, float64(n))
	}
	out[MetricConcurrentMedian] = median(concurrent)
	return out, nil
}

// activeAt reports whether any interval, sorted by start, contains t.
func activeAt(iv [][2]int64, t int64) bool {
	for _, x := range iv {
		if x[0] > t {
			return false
		}
		if x[0] <= t && t < x[1] {
			return true
		}
	}
	return false
}

// median takes the mean of the middle two for an even count.
func median(v []float64) *float64 {
	if len(v) == 0 {
		return nil
	}
	slices.Sort(v)
	m := v[len(v)/2]
	if len(v)%2 == 0 {
		m = (v[len(v)/2-1] + m) / 2
	}
	return &m
}

// medianInt is median rounded to a whole number, as the store reports
// durations.
func medianInt(v []int64) *float64 {
	f := make([]float64, len(v))
	for i, x := range v {
		f[i] = float64(x)
	}
	m := median(f)
	if m != nil {
		*m = math.Round(*m)
	}
	return m
}

// percentileInt is the nearest-rank percentile: the smallest value with at
// least p% of the values at or below it.
func percentileInt(v []int64, p int) *float64 {
	if len(v) == 0 {
		return nil
	}
	s := slices.Clone(v)
	slices.Sort(s)
	x := float64(s[(p*len(s)+99)/100-1])
	return &x
}
