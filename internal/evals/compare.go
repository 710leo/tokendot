package evals

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
)

// Verdicts of a comparison of two periods. Unclear is a full answer: the
// difference is one that chance alone often makes, or there is too little to
// tell.
const (
	ChangeLower   = "lower"
	ChangeHigher  = "higher"
	ChangeUnclear = "unclear"
)

const (
	// compareSessions is how many matched sessions each side needs before a
	// difference is called one.
	compareSessions = 8
	comparePerms    = 2000
	compareLevel    = 0.05
)

// BeforeAfter is the body of GET /evals/compare, together with what else
// changed in the period: the tasks before and after a
// moment, for example a change of AGENTS.md. Only tasks done with the same
// command line and model, and of a similar size, are held against each other,
// so that a new model or bigger tasks do not pass for an effect of the change.
// It still is a correlation.
type BeforeAfter struct {
	SchemaVersion int `json:"schema_version"`
	// Before is [From, At), After is [At, To).
	From   int64    `json:"from"`
	At     int64    `json:"at"`
	To     int64    `json:"to"`
	Before Coverage `json:"before"`
	After  Coverage `json:"after"`
	// Matched is how many of the tasks are in a group that both sides have.
	MatchedBefore int `json:"matched_before"`
	MatchedAfter  int `json:"matched_after"`
	// Enough is false when a side has too few matched tasks; every verdict is
	// then unclear.
	Enough  bool           `json:"enough"`
	Metrics []MetricChange `json:"metrics"`
	Groups  []CompareGroup `json:"groups"`
}

// MetricChange is how one number per task moved.
type MetricChange struct {
	Metric string `json:"metric"` // cost_usd | worked_ms | corrections
	// Before and After are the matched tasks that have the number.
	Before int `json:"before"`
	After  int `json:"after"`
	// Change is relative for cost and time, -0.2 being a fifth less, and
	// absolute for corrections. It is null without matched tasks.
	Change *float64 `json:"change"`
	// P is how often chance alone makes a difference this large.
	P       *float64 `json:"p"`
	Verdict string   `json:"verdict"`
}

// CompareGroup is one group of like tasks.
type CompareGroup struct {
	Agent  string    `json:"agent"`
	Model  string    `json:"model"`
	Size   string    `json:"size"`
	Before GroupSide `json:"before"`
	After  GroupSide `json:"after"`
}

// GroupSide is one side of a group. The numbers are medians, corrections the
// mean, and are null without a task that has them.
type GroupSide struct {
	Sessions        int      `json:"sessions"`
	CostUSDMedian   *float64 `json:"cost_usd_median"`
	WorkedMSMedian  *int64   `json:"worked_ms_median"`
	CorrectionsMean *float64 `json:"corrections_mean"`
}

type compareKey struct{ agent, model, size string }

// stratum holds a metric's values of one group on both sides.
type stratum struct{ before, after []float64 }

// Compare holds the tasks of the days before at against those after it.
func (e *Engine) Compare(ctx context.Context, q Query, at int64) (BeforeAfter, error) {
	now := e.now().UnixMilli() + 1
	if at <= 0 || at >= now {
		return BeforeAfter{}, fmt.Errorf("%w: the time to compare at must be in the past", ErrBadRequest)
	}
	days, err := checkDays(q.Days)
	if err != nil {
		return BeforeAfter{}, err
	}
	q.Days = days
	out := BeforeAfter{SchemaVersion: SchemaVersion, From: at - int64(days)*dayMS, At: at, To: min(at+int64(days)*dayMS, now)}
	side := func(from, to int64) ([]Session, Coverage, error) {
		q := q
		q.From, q.To = from, to
		return e.find(ctx, &q)
	}
	before, bc, err := side(out.From, at)
	if err != nil {
		return out, err
	}
	after, ac, err := side(at, out.To)
	if err != nil {
		return out, err
	}
	out.Before, out.After = bc, ac

	groups := map[compareKey]*[2][]Session{}
	for i, list := range [][]Session{before, after} {
		for _, s := range list {
			if s.Model == "" || s.Size == "" {
				continue
			}
			k := compareKey{s.Agent, s.Model, s.Size}
			if groups[k] == nil {
				groups[k] = &[2][]Session{}
			}
			groups[k][i] = append(groups[k][i], s)
		}
	}
	keys := make([]compareKey, 0, len(groups))
	for k, g := range groups {
		if len(g[0]) > 0 && len(g[1]) > 0 {
			keys = append(keys, k)
			out.MatchedBefore += len(g[0])
			out.MatchedAfter += len(g[1])
		}
	}
	slices.SortFunc(keys, func(a, b compareKey) int {
		n := func(k compareKey) int { return min(len(groups[k][0]), len(groups[k][1])) }
		return cmp.Or(cmp.Compare(n(b), n(a)), cmp.Compare(a.agent, b.agent), cmp.Compare(a.model, b.model), cmp.Compare(sizeOrder(a.size), sizeOrder(b.size)))
	})
	out.Enough = min(out.MatchedBefore, out.MatchedAfter) >= compareSessions
	out.Groups = []CompareGroup{}
	for _, k := range keys {
		out.Groups = append(out.Groups, CompareGroup{Agent: k.agent, Model: k.model, Size: k.size, Before: groupSide(groups[k][0]), After: groupSide(groups[k][1])})
	}
	for _, m := range []struct {
		name     string
		relative bool
		value    func(*Session) (float64, bool)
	}{
		{"cost_usd", true, func(s *Session) (float64, bool) { return s.cost(), s.priced() && *s.CostUSD > 0 }},
		{"worked_ms", true, func(s *Session) (float64, bool) { return float64(s.WorkedMS), s.WorkedMS > 0 }},
		{"corrections", false, func(s *Session) (float64, bool) { return float64(s.Corrections), true }},
	} {
		var strata []stratum
		for _, k := range keys {
			var st stratum
			for i, vals := range []*[]float64{&st.before, &st.after} {
				for j := range groups[k][i] {
					if v, ok := m.value(&groups[k][i][j]); ok {
						if m.relative {
							v = math.Log(v)
						}
						*vals = append(*vals, v)
					}
				}
			}
			if len(st.before) > 0 && len(st.after) > 0 {
				strata = append(strata, st)
			}
		}
		out.Metrics = append(out.Metrics, compareMetric(m.name, m.relative, strata))
	}
	return out, nil
}

func groupSide(list []Session) GroupSide {
	side := GroupSide{Sessions: len(list)}
	var costs []float64
	corrections := 0
	for _, s := range list {
		if s.priced() {
			costs = append(costs, *s.CostUSD)
		}
		corrections += s.Corrections
	}
	if len(costs) > 0 {
		v := median(costs, func(v float64) float64 { return v })
		side.CostUSDMedian = &v
	}
	if len(list) > 0 {
		w, c := median(list, func(s Session) int64 { return s.WorkedMS }), float64(corrections)/float64(len(list))
		side.WorkedMSMedian, side.CorrectionsMean = &w, &c
	}
	return side
}

// compareMetric averages the differences within the groups and tests them by
// shuffling: with the tasks of each group dealt out to the two sides at random,
// how often is the difference as large? Cost and time come in as logarithms,
// because one long session would otherwise decide the average.
func compareMetric(name string, relative bool, strata []stratum) MetricChange {
	m := MetricChange{Metric: name, Verdict: ChangeUnclear}
	for _, s := range strata {
		m.Before += len(s.before)
		m.After += len(s.after)
	}
	if len(strata) == 0 {
		return m
	}
	diff := weightedDiff(strata)
	change := diff
	if relative {
		change = math.Exp(diff) - 1
	}
	m.Change = &change

	// The seed is fixed, so that the same question gets the same answer.
	r := rand.New(rand.NewPCG(1, 2))
	pools := make([][]float64, len(strata))
	for i, s := range strata {
		pools[i] = slices.Concat(s.before, s.after)
	}
	shuffled := make([]stratum, len(strata))
	as := 1 // the real deal is one of the possible ones
	for range comparePerms {
		for i, p := range pools {
			r.Shuffle(len(p), func(a, b int) { p[a], p[b] = p[b], p[a] })
			n := len(strata[i].before)
			shuffled[i] = stratum{p[:n], p[n:]}
		}
		if math.Abs(weightedDiff(shuffled)) >= math.Abs(diff)-1e-12 {
			as++
		}
	}
	p := float64(as) / (comparePerms + 1)
	m.P = &p
	if min(m.Before, m.After) >= compareSessions && p < compareLevel {
		m.Verdict = ChangeLower
		if diff > 0 {
			m.Verdict = ChangeHigher
		}
	}
	return m
}

// weightedDiff is the mean difference, after minus before, over the groups. A
// group weighs as much as its smaller side allows it to say.
func weightedDiff(strata []stratum) float64 {
	var sum, weight float64
	for _, s := range strata {
		b, a := float64(len(s.before)), float64(len(s.after))
		w := a * b / (a + b)
		sum += w * (mean(s.after) - mean(s.before))
		weight += w
	}
	return sum / weight
}

func mean(vals []float64) float64 {
	var sum float64
	for _, v := range vals {
		sum += v
	}
	return sum / float64(len(vals))
}
