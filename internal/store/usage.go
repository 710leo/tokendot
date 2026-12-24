package store

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// UsageGroups are what UsageQuery.By can name, in the order the interface and
// the command line list them.
var UsageGroups = []string{GroupProject, GroupAgent, GroupModel, GroupEffort, GroupOrigin, GroupKind}

// UsageQuery asks for the use of a period split by several dimensions at once.
type UsageQuery struct {
	Filter // Model matches a part of the name
	By     []string
	Bucket string // day | week | hour, or "" for the whole period
	TZ     string
	Limit  int // groups to return, 0 for all
}

// Usage is the use of a period: successful model requests, wherever they came
// from. What the user's scripts and schedules spent is in it, and Origins says
// how much that is.
type Usage struct {
	From    int64      `json:"from"`
	To      int64      `json:"to"`
	By      []string   `json:"by"`
	Total   UsageSum   `json:"total"`
	Origins []UsageRow `json:"origins"` // Total by human, automation, subagent and tokendot
	Groups  int        `json:"groups"`  // Rows may hold only the first of them
	Rows    []UsageRow `json:"rows"`    // the most expensive first
	Rest    UsageSum   `json:"rest"`    // the groups that Rows leaves out
	Buckets []int64    `json:"buckets"` // starts of the buckets, unix ms
	// DetailFrom is where the kept detail begins. A period that starts
	// earlier is missing what came before. 0 when nothing was deleted yet.
	DetailFrom int64 `json:"detail_from"`
}

// UsageSum is how much was used.
type UsageSum struct {
	// Sessions counts top-level sessions, with their subagents folded in. One
	// session can be in several groups.
	Sessions int   `json:"sessions"`
	Requests int64 `json:"requests"`
	Tokens   int64 `json:"tokens"`
	// CostUSD is null when no request has a price. With UnpricedRequests
	// above 0 it is less than the real cost.
	CostUSD          *float64 `json:"cost_usd"`
	UnpricedRequests int64    `json:"unpriced_requests"`
}

// UsageRow is one group. Only the fields that were grouped by are set.
type UsageRow struct {
	ProjectID int64  `json:"project_id,omitempty"`
	Project   string `json:"project,omitempty"`
	Agent     string `json:"agent,omitempty"`
	Model     string `json:"model,omitempty"`
	Effort    string `json:"effort,omitempty"`
	Origin    string `json:"origin,omitempty"`
	Kind      string `json:"kind,omitempty"`
	UsageSum
	TokensByClass Tokens `json:"tokens_by_class"`
	// CostShare is the group's part of the known cost, from 0 to 1.
	CostShare float64 `json:"cost_share"`
	// The same by bucket, when buckets were asked for.
	CostUSDByBucket []float64 `json:"cost_usd_by_bucket,omitempty"`
	TokensByBucket  []int64   `json:"tokens_by_bucket,omitempty"`
}

type usageKey struct {
	project                            int64
	agent, model, effort, origin, kind string
}

// usageAcc adds requests up.
type usageAcc struct {
	key      usageKey
	row      UsageRow
	sessions map[string]struct{}
}

func (a *usageAcc) add(session string, t Tokens, cost sql.NullFloat64, bucket int) {
	a.sessions[session] = struct{}{}
	n := t.Input + t.Output + t.CacheRead + t.CacheWrite
	a.row.Requests++
	a.row.Tokens += n
	a.row.TokensByClass.Input += t.Input
	a.row.TokensByClass.Output += t.Output
	a.row.TokensByClass.CacheRead += t.CacheRead
	a.row.TokensByClass.CacheWrite += t.CacheWrite
	if cost.Valid {
		if a.row.CostUSD == nil {
			a.row.CostUSD = new(float64)
		}
		*a.row.CostUSD += cost.Float64
	} else if n > 0 {
		a.row.UnpricedRequests++
	}
	if a.row.TokensByBucket != nil {
		a.row.CostUSDByBucket[bucket] += cost.Float64
		a.row.TokensByBucket[bucket] += n
	}
}

func (a *usageAcc) sum() UsageSum {
	a.row.Sessions = len(a.sessions)
	return a.row.UsageSum
}

func costOf(s UsageSum) float64 {
	if s.CostUSD == nil {
		return 0
	}
	return *s.CostUSD
}

// Usage adds up the requests of a period by every combination of q.By. It
// reads them row by row, which over this many rows is faster than GROUP BY.
func (s *Store) Usage(ctx context.Context, q UsageQuery) (Usage, error) {
	if err := statsRange(q.Filter); err != nil {
		return Usage{}, err
	}
	on := map[string]bool{}
	out := Usage{From: q.From, To: q.To, By: []string{}, Rows: []UsageRow{}, Origins: []UsageRow{}, Buckets: []int64{}}
	for _, g := range q.By {
		if !slices.Contains(UsageGroups, g) {
			return Usage{}, badQuery("cannot group by %q; use %s", g, strings.Join(UsageGroups, ", "))
		}
		if !on[g] {
			out.By = append(out.By, g)
		}
		on[g] = true
	}
	if q.Bucket != "" {
		loc, err := loadLocation(q.TZ)
		if err != nil {
			return Usage{}, err
		}
		if out.Buckets, err = buckets(q.From, q.To, q.Bucket, loc); err != nil {
			return Usage{}, err
		}
	}
	root, err := s.roots(ctx)
	if err != nil {
		return Usage{}, err
	}
	if out.DetailFrom, err = retentionCutoff(ctx, s.r); err != nil {
		return Usage{}, err
	}
	names, err := s.namer(ctx, GroupProject)
	if err != nil {
		return Usage{}, err
	}

	acc := func(m map[usageKey]*usageAcc, k usageKey) *usageAcc {
		a := m[k]
		if a == nil {
			a = &usageAcc{key: k, sessions: map[string]struct{}{}}
			a.row = UsageRow{ProjectID: k.project, Agent: k.agent, Model: k.model, Effort: k.effort, Origin: k.origin, Kind: k.kind}
			if n := len(out.Buckets); n > 0 {
				a.row.CostUSDByBucket, a.row.TokensByBucket = make([]float64, n), make([]int64, n)
			}
			m[k] = a
		}
		return a
	}
	groups, origins, total := map[usageKey]*usageAcc{}, map[usageKey]*usageAcc{}, map[usageKey]*usageAcc{}
	all := acc(total, usageKey{})
	pick := func(g, v string) string {
		if on[g] {
			return v
		}
		return ""
	}
	part := strings.ToLower(q.Model)
	f := q.Filter
	f.Model = ""
	w, args := where(scope{Filter: f}, requestFilter, "r.error_type IS NULL")
	err = s.each(ctx, `SELECT r.session_id, r.ts, s.agent, COALESCE(s.project_id, 0), r.model, COALESCE(r.effort, ''), r.origin, r.kind,
			r.input_tokens, r.output_tokens, r.cache_read_tokens, r.cache_write_tokens, r.cost_usd
		FROM requests r JOIN sessions s ON s.id = r.session_id`+w, args, func(scan func(...any) error) error {
		var session, agent, mdl, effort, origin, kind string
		var ts, project int64
		var t Tokens
		var cost sql.NullFloat64
		if err := scan(&session, &ts, &agent, &project, &mdl, &effort, &origin, &kind, &t.Input, &t.Output, &t.CacheRead, &t.CacheWrite, &cost); err != nil {
			return err
		}
		if part != "" && !strings.Contains(strings.ToLower(mdl), part) {
			return nil
		}
		k := usageKey{agent: pick(GroupAgent, agent), model: pick(GroupModel, mdl), effort: pick(GroupEffort, effort), origin: pick(GroupOrigin, origin), kind: pick(GroupKind, kind)}
		if on[GroupProject] {
			k.project = project
		}
		b := 0
		if len(out.Buckets) > 0 {
			b = bucketIndex(out.Buckets, ts)
		}
		top := root(session)
		for _, a := range []*usageAcc{all, acc(origins, usageKey{origin: origin}), acc(groups, k)} {
			a.add(top, t, cost, b)
		}
		return nil
	})
	if err != nil {
		return Usage{}, fmt.Errorf("usage: %w", err)
	}
	out.Total = all.sum()
	finish := func(m map[usageKey]*usageAcc) []*usageAcc {
		list := make([]*usageAcc, 0, len(m))
		for _, a := range m {
			a.sum()
			if c := costOf(out.Total); c > 0 {
				a.row.CostShare = costOf(a.row.UsageSum) / c
			}
			if on[GroupProject] {
				a.row.Project = names(fmt.Sprint(a.key.project))
			}
			list = append(list, a)
		}
		// Groups without a price come after those with one, by their tokens.
		slices.SortFunc(list, func(a, b *usageAcc) int {
			return cmp.Or(cmp.Compare(costOf(b.row.UsageSum), costOf(a.row.UsageSum)), cmp.Compare(b.row.Tokens, a.row.Tokens),
				cmp.Compare(fmt.Sprint(a.key), fmt.Sprint(b.key)))
		})
		return list
	}
	list := finish(groups)
	out.Groups = len(list)
	rest := usageAcc{sessions: map[string]struct{}{}}
	for i, a := range list {
		if q.Limit <= 0 || i < q.Limit {
			out.Rows = append(out.Rows, a.row)
			continue
		}
		for id := range a.sessions {
			rest.sessions[id] = struct{}{}
		}
		rest.row.Requests += a.row.Requests
		rest.row.Tokens += a.row.Tokens
		rest.row.UnpricedRequests += a.row.UnpricedRequests
		if a.row.CostUSD != nil {
			if rest.row.CostUSD == nil {
				rest.row.CostUSD = new(float64)
			}
			*rest.row.CostUSD += *a.row.CostUSD
		}
	}
	out.Rest = rest.sum()
	for _, a := range finish(origins) {
		a.row.Project, a.row.CostUSDByBucket, a.row.TokensByBucket = "", nil, nil
		out.Origins = append(out.Origins, a.row)
	}
	return out, nil
}
