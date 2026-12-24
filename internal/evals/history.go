package evals

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
)

const (
	// tierDays is the period the tiers are drawn over. A shorter request
	// still ranks its sessions against this many days, so that a session
	// keeps its tier when only the period shown changes.
	tierDays = 30
	maxDays  = 365
	dayMS    = 24 * 60 * 60 * 1000
	// fewSessions is the group size below which a history row is marked: one
	// unusual session moves the numbers of a smaller group too much.
	fewSessions = 5
)

// Query selects sessions. The zero value means the tasks of the last 30 days.
type Query struct {
	// From and To bound when a session started, in unix ms. Without To the
	// period ends now, and without From it is Days long.
	From, To int64
	Days     int
	// Project, Agent and Model apply to every session, so also to what
	// Coverage counts as left out.
	Project int64 // ID, 0 for all
	Agent   string
	Model   string // a part of the name is enough
	// Language and Size choose among the tasks.
	Language string
	Size     string
}

// Sorts of a session list. All but the first put the largest first.
var sorts = map[string]func(*Session) float64{
	"started":     func(s *Session) float64 { return float64(s.StartedAt) },
	"worked":      func(s *Session) float64 { return float64(s.WorkedMS) },
	"active":      func(s *Session) float64 { return float64(s.ActiveMS) },
	"waiting":     func(s *Session) float64 { return float64(s.Time.WaitingMS) },
	"stalled":     func(s *Session) float64 { return float64(s.Time.StalledMS) },
	"cost":        (*Session).cost,
	"tokens":      func(s *Session) float64 { return float64(s.Tokens) },
	"lines":       func(s *Session) float64 { return float64(s.LinesChanged) },
	"corrections": func(s *Session) float64 { return float64(s.Corrections) },
}

// groupings are what a history can be grouped by.
var groupings = []string{"size", "tier", "language", "agent", "model", "effort", "project"}

func checkDays(days int) (int, error) {
	if days == 0 {
		return tierDays, nil
	}
	if days < 1 || days > maxDays {
		return 0, fmt.Errorf("%w: days must be from 1 to %d", ErrBadRequest, maxDays)
	}
	return days, nil
}

// period fills in the bounds of a query.
func (e *Engine) period(q *Query) error {
	days, err := checkDays(q.Days)
	if err != nil {
		return err
	}
	if q.To == 0 {
		q.To = e.now().UnixMilli() + 1
	}
	if q.From == 0 {
		q.From = q.To - 1 - int64(days)*dayMS
	}
	if q.From < 0 || q.From >= q.To {
		return fmt.Errorf("%w: the period ends before it begins", ErrBadRequest)
	}
	if q.To-q.From > (maxDays+1)*dayMS {
		return fmt.Errorf("%w: the period can have at most %d days", ErrBadRequest, maxDays)
	}
	q.Days = int((q.To - q.From + dayMS - 1) / dayMS)
	if q.Size != "" && !slices.Contains(Sizes, q.Size) {
		return fmt.Errorf("%w: size must be one of %s", ErrBadRequest, strings.Join(Sizes, ", "))
	}
	if q.Language != "" {
		q.Language = languageOf(q.Language)
	}
	return nil
}

// find returns the tasks that a query selects, newest first, and what it left out.
func (e *Engine) find(ctx context.Context, q *Query) ([]Session, Coverage, error) {
	c := Coverage{Excluded: []Excluded{}}
	if err := e.period(q); err != nil {
		return nil, c, err
	}
	// The tiers need the sessions of 30 days, also for a shorter period.
	list, err := loadSessions(ctx, e.store.Reader(), min(q.From, q.To-tierDays*dayMS), q.To)
	if err != nil {
		return nil, c, err
	}
	left := map[string]*Excluded{}
	out := []Session{}
	for _, s := range list {
		if s.StartedAt < q.From || q.Project != 0 && s.ProjectID != q.Project || q.Agent != "" && s.Agent != q.Agent ||
			!strings.Contains(strings.ToLower(s.Model), strings.ToLower(q.Model)) {
			continue
		}
		c.AllSessions++
		c.AllCostUSD += s.cost()
		c.UnpricedRequests += s.UnpricedRequests
		why := s.out
		if why == "" && (q.Size != "" && s.Size != q.Size || q.Language != "" && !slices.Contains(s.Languages, q.Language)) {
			why = outFiltered
		}
		if why == "" {
			c.Sessions++
			c.CostUSD += s.cost()
			out = append(out, s)
			continue
		}
		if left[why] == nil {
			left[why] = &Excluded{Reason: why}
		}
		left[why].Sessions++
		left[why].CostUSD += s.cost()
	}
	for _, why := range []string{outNoChange, outAutomated, outFiltered, outEmpty} {
		if x := left[why]; x != nil {
			c.Excluded = append(c.Excluded, *x)
		}
	}
	return out, c, nil
}

// sessions returns the tasks of the last days with their tiers.
func (e *Engine) sessions(ctx context.Context, days int) ([]Session, error) {
	list, _, err := e.find(ctx, &Query{Days: days})
	return list, err
}

// Sessions lists the tasks a query selects, sorted by one of sorts. limit cuts
// the list, 0 does not.
func (e *Engine) Sessions(ctx context.Context, q Query, sort string, limit int) (SessionList, error) {
	by, ok := sorts[cmp.Or(sort, "started")]
	if !ok {
		names := make([]string, 0, len(sorts))
		for n := range sorts {
			names = append(names, n)
		}
		slices.Sort(names)
		return SessionList{}, fmt.Errorf("%w: cannot sort by %q; use %s", ErrBadRequest, sort, strings.Join(names, ", "))
	}
	if limit < 0 {
		return SessionList{}, fmt.Errorf("%w: limit must not be negative", ErrBadRequest)
	}
	list, c, err := e.find(ctx, &q)
	if err != nil {
		return SessionList{}, err
	}
	slices.SortStableFunc(list, func(a, b Session) int { return cmp.Compare(by(&b), by(&a)) })
	out := SessionList{SchemaVersion: SchemaVersion, From: q.From, To: q.To, Days: q.Days, Coverage: c, Total: len(list), Items: list}
	if limit > 0 && limit < len(list) {
		out.Items = list[:limit]
	}
	return out, nil
}

// History groups the tasks a query selects. by names the grouping, for example
// "size,model"; grouping by model also separates the agents, because the same
// model behaves differently in another command line.
func (e *Engine) History(ctx context.Context, q Query, by string) (History, error) {
	on := map[string]bool{}
	h := History{SchemaVersion: SchemaVersion}
	for _, g := range strings.Split(cmp.Or(by, "size,model"), ",") {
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
	list, c, err := e.find(ctx, &q)
	if err != nil {
		return History{}, err
	}
	h.From, h.To, h.Days, h.Coverage, h.Sessions = q.From, q.To, q.Days, c, len(list)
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
	type key struct{ size, tier, language, agent, model, effort, project string }
	groups := map[key][]Session{}
	for _, s := range list {
		k := key{pick("size", s.Size), pick("tier", s.Tier), pick("language", s.language()), pick("agent", s.Agent), pick("model", s.Model),
			pick("effort", s.Effort), pick("project", s.Project)}
		groups[k] = append(groups[k], s)
	}
	rows := []HistoryRow{}
	for k, g := range groups {
		r := HistoryRow{Size: k.size, Tier: k.tier, Language: k.language, Agent: k.agent, Model: k.model, Effort: k.effort, Project: k.project,
			Sessions: len(g), Few: len(g) < fewSessions}
		corrections := 0
		var costs []float64
		for _, s := range g {
			corrections += s.Corrections
			r.CostUSDTotal += s.cost()
			r.UnpricedRequests += s.UnpricedRequests
			if s.priced() {
				costs = append(costs, *s.CostUSD)
			}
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
		r.WorkedMSMedian = median(g, func(s Session) int64 { return s.WorkedMS })
		r.TokensMedian = median(g, func(s Session) int64 { return s.Tokens })
		r.ToolCallsMedian = median(g, func(s Session) int { return s.ToolCalls })
		if r.Priced = len(costs); r.Priced > 0 {
			m := median(costs, func(v float64) float64 { return v })
			r.CostUSDMedian = &m
		}
		rows = append(rows, r)
	}
	slices.SortFunc(rows, func(a, b HistoryRow) int {
		return cmp.Or(cmp.Compare(sizeOrder(a.Size), sizeOrder(b.Size)), cmp.Compare(tierOrder(a.Tier), tierOrder(b.Tier)), cmp.Compare(b.Sessions, a.Sessions),
			cmp.Compare(a.Language, b.Language), cmp.Compare(a.Agent, b.Agent), cmp.Compare(a.Model, b.Model), cmp.Compare(a.Effort, b.Effort), cmp.Compare(a.Project, b.Project))
	})
	return rows
}

func tierOrder(t string) int { return slices.Index(Tiers, t) }

// sizeOrder puts the sessions of unknown size last.
func sizeOrder(s string) int {
	if i := slices.Index(Sizes, s); i >= 0 {
		return i
	}
	return len(Sizes)
}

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
