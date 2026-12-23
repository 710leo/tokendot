package evals

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	// tierDays is the period the tiers are drawn over. A shorter request
	// still ranks its sessions against this many days, so that a session
	// keeps its tier when only the period shown changes.
	tierDays = 30
	maxDays  = 365
	// fewSessions is the group size below which a history row is marked: one
	// unusual session moves the numbers of a smaller group too much.
	fewSessions = 5
)

// groupings are what a history can be grouped by.
var groupings = []string{"tier", "agent", "model", "effort", "project"}

func checkDays(days int) (int, error) {
	if days == 0 {
		return tierDays, nil
	}
	if days < 1 || days > maxDays {
		return 0, fmt.Errorf("%w: days must be from 1 to %d", ErrBadRequest, maxDays)
	}
	return days, nil
}

// sessions returns the sessions of the last days with their tiers.
func (e *Engine) sessions(ctx context.Context, days int) ([]Session, error) {
	now := e.now()
	since := func(d int) int64 { return now.Add(-time.Duration(d) * 24 * time.Hour).UnixMilli() }
	list, err := loadSessions(ctx, e.store.Reader(), since(max(days, tierDays)), now.UnixMilli()+1)
	if err != nil {
		return nil, err
	}
	from := since(days)
	return slices.DeleteFunc(list, func(s Session) bool { return s.StartedAt < from }), nil
}

// Sessions lists the sessions of the last days that changed files.
func (e *Engine) Sessions(ctx context.Context, days int) (SessionList, error) {
	days, err := checkDays(days)
	if err != nil {
		return SessionList{}, err
	}
	list, err := e.sessions(ctx, days)
	if err != nil {
		return SessionList{}, err
	}
	return SessionList{SchemaVersion: SchemaVersion, Days: days, Items: list}, nil
}

// History groups the sessions of the last days. by names the grouping, for
// example "tier,model"; grouping by model also separates the agents, because
// the same model behaves differently in another command line.
func (e *Engine) History(ctx context.Context, days int, by string) (History, error) {
	days, err := checkDays(days)
	if err != nil {
		return History{}, err
	}
	on := map[string]bool{}
	h := History{SchemaVersion: SchemaVersion, Days: days}
	for _, g := range strings.Split(cmp.Or(by, "tier,model"), ",") {
		g = strings.TrimSpace(g)
		if !slices.Contains(groupings, g) {
			return History{}, fmt.Errorf("%w: cannot group by %q; use %s", ErrBadRequest, g, strings.Join(groupings, ", "))
		}
		if !on[g] {
			h.By = append(h.By, g)
		}
		on[g] = true
	}
	if on["model"] {
		on["agent"] = true
	}
	list, err := e.sessions(ctx, days)
	if err != nil {
		return History{}, err
	}
	h.Sessions = len(list)
	h.Rows = groupSessions(list, on)
	return h, nil
}

func groupSessions(list []Session, on map[string]bool) []HistoryRow {
	pick := func(g, v string) string {
		if on[g] {
			return v
		}
		return ""
	}
	groups := map[HistoryRow][]Session{}
	for _, s := range list {
		k := HistoryRow{Tier: pick("tier", s.Tier), Agent: pick("agent", s.Agent), Model: pick("model", s.Model),
			Effort: pick("effort", s.Effort), Project: pick("project", s.Project)}
		groups[k] = append(groups[k], s)
	}
	rows := []HistoryRow{}
	for r, g := range groups {
		r.Sessions, r.Few = len(g), len(g) < fewSessions
		corrections := 0
		for _, s := range g {
			corrections += s.Corrections
			r.CostUSDTotal += s.CostUSD
			r.LinesChangedTotal += s.LinesChanged
			if s.Outcome != "" {
				r.Reviewed++
			}
			switch s.Outcome {
			case "first_try":
				r.FirstTry++
			case "rework", "abandoned":
				r.Rework++
			}
		}
		r.CorrectionsMean = float64(corrections) / float64(len(g))
		r.ActiveMSMedian = median(g, func(s Session) int64 { return s.ActiveMS })
		r.CostUSDMedian = median(g, func(s Session) float64 { return s.CostUSD })
		r.TokensMedian = median(g, func(s Session) int64 { return s.Tokens })
		r.ToolCallsMedian = median(g, func(s Session) int { return s.ToolCalls })
		rows = append(rows, r)
	}
	slices.SortFunc(rows, func(a, b HistoryRow) int {
		return cmp.Or(cmp.Compare(tierOrder(a.Tier), tierOrder(b.Tier)), cmp.Compare(b.Sessions, a.Sessions),
			cmp.Compare(a.Agent, b.Agent), cmp.Compare(a.Model, b.Model), cmp.Compare(a.Effort, b.Effort), cmp.Compare(a.Project, b.Project))
	})
	return rows
}

func tierOrder(t string) int { return slices.Index(Tiers, t) }

// median is the middle value, or the mean of the two middle ones.
func median[T any, N int | int64 | float64](list []T, f func(T) N) N {
	if len(list) == 0 {
		return 0
	}
	vals := make([]N, len(list))
	for i, v := range list {
		vals[i] = f(v)
	}
	slices.Sort(vals)
	m := len(vals) / 2
	if len(vals)%2 == 1 {
		return vals[m]
	}
	return (vals[m-1] + vals[m]) / 2
}
