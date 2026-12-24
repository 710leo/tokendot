package detect

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/store"
)

type detectorInfo struct {
	id, category, unit string
}

// detectorList is every detector, in the order findings are listed.
var detectorList = []detectorInfo{
	{CacheRebuild, CategoryCost, "count"},
	{PremiumReadonly, CategoryCost, "percent"},
	{ContextPressure, CategoryCost, "count"},
	{LargeCommandOutput, CategoryCost, "count"},
	{ToolFailureLoop, CategoryReliability, "count"},
	{RateLimited, CategoryReliability, "count"},
	{LongSessions, CategoryCost, "count"},
	{AdvisorCost, CategoryCost, "percent"},
	{UnverifiedEdits, CategoryQuality, "percent"},
	{OpenerWithoutAnchor, CategoryCollaboration, "percent"},
}

// scanList is every detector of a Scan.
var scanList = append(slices.Clip(detectorList),
	detectorInfo{InterruptedTurns, CategoryCollaboration, "count"},
	detectorInfo{CorrectionTurns, CategoryQuality, "count"},
)

// goodOrder is the order good patterns are listed in.
var goodOrder = []string{GoodVerifiedEdits, GoodAnchoredOpens, GoodNoFailureLoop, GoodNoRebuilds}

func detectorByID(id string) (detectorInfo, bool) {
	for _, d := range detectorList {
		if d.id == id {
			return d, true
		}
	}
	return detectorInfo{}, false
}

// Detector thresholds and limits.
const (
	maxEvidence = 5
	maxProjects = 10

	rebuildHit = 3

	premiumMinShare    = 0.05
	readonlyMaxOutput  = 2000
	readonlyHitPercent = 30
	readonlyHitTurns   = 10

	compactionsPerSession = 2
	pressureHit           = 2

	largeOutputHit = 10

	loopHit = 1

	rateLimitHit = 5

	longMinRequests = 300
	longLookback    = 90 // local days
	longHit         = 1

	advisorHitPercent = 5
	advisorHitUSD     = 5

	unverifiedHitPercent = 50
	unverifiedHitTotal   = 5

	openerGapMS         = 30 * 60 * 1000
	openerMinChars      = 20
	anchorHitPercent    = 40
	anchorHitTotal      = 10
	promptAnchorBits    = 1 | 2 | 4 | 8 // model.PromptHasPath | HasURL | HasImage | HasErrorText
	promptIsCommandFlag = 16            // model.PromptIsCommand

	goodEditsTotal     = 5
	goodEditsMaxShare  = 20
	goodOpenersTotal   = 10
	goodOpenersMaxMiss = 20
	goodLoopCalls      = 200
	goodRebuildReqs    = 100
	goodRebuildSess    = 5
)

type windowResult struct {
	from, to int64
	det      map[string]*detResult
	good     []Good
}

type detResult struct {
	metric   *float64
	hit      bool
	params   map[string]float64
	labels   map[string]string
	impact   Impact
	evidence []Evidence
	projects []ProjectCount
}

func newResult() *detResult {
	return &detResult{params: map[string]float64{}, labels: map[string]string{}, impact: Impact{Kind: ImpactNone}, evidence: []Evidence{}}
}

// item is an evidence candidate before it is resolved to its top-level session.
type item struct {
	session string // the session the row belongs to, possibly a subagent
	turn    string
	idx     int // turn index when the query already knows it
	ts      int64
	value   float64
	label   string
	usd     float64 // what it cost, when the detector knows
}

type session struct {
	id, parent, agent, title, project string
	projectID                         int64
	started                           int64
	top                               string
	// excluded marks TokenDot's own analysis sessions, and anything under
	// them, which must not influence any finding.
	excluded bool
	// filtered marks the sessions whose top-level session the pass's
	// sessionFilter leaves out.
	filtered bool
}

// ignored reports whether the rows of a session count nowhere.
func (s *session) ignored() bool { return s.excluded || s.filtered }

// sessionFilter limits the top-level sessions a pass counts, for the
// statistics page; a subagent follows its top-level session. The zero value
// keeps every session, as the findings page does.
type sessionFilter struct {
	agent   string
	project int64
}

func (f sessionFilter) active() bool { return f.agent != "" || f.project != 0 }

func (f sessionFilter) keeps(top *session) bool {
	return (f.agent == "" || top.agent == f.agent) && (f.project == 0 || top.projectID == f.project)
}

// lookbackStart is the earliest moment a window ending at to reads: the start
// of the long_sessions lookback.
func lookbackStart(to int64, loc *time.Location) int64 {
	return time.UnixMilli(to).In(loc).AddDate(0, 0, -longLookback).UnixMilli()
}

// loadSessions reads every session with its top-level session. since bounds
// the search for TokenDot's own sessions to the span the windows read.
func (e *Engine) loadSessions(ctx context.Context, since int64) (map[string]*session, error) {
	out := map[string]*session{}
	err := e.query(ctx, `SELECT s.id, COALESCE(s.parent_id, ''), s.agent, COALESCE(s.title, ''), COALESCE(p.name, ''),
			COALESCE(s.project_id, 0), s.started_at
		FROM sessions s LEFT JOIN projects p ON p.id = s.project_id`, nil, func(scan func(...any) error) error {
		s := &session{}
		if err := scan(&s.id, &s.parent, &s.agent, &s.title, &s.project, &s.projectID, &s.started); err != nil {
			return err
		}
		out[s.id] = s
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Codex subagents can spawn subagents, so follow the chain to its root. A
	// missing parent ends the chain there; the seen set guards against a cycle.
	for _, s := range out {
		cur := s
		seen := map[string]bool{cur.id: true}
		for cur.parent != "" {
			p, ok := out[cur.parent]
			if !ok || seen[p.id] {
				break
			}
			seen[p.id] = true
			cur = p
		}
		s.top = cur.id
	}

	// A TokenDot session is one whose requests all come from TokenDot. Its
	// requests are filtered out by origin everywhere; this mark also drops its
	// turns, tool calls and events, and the session itself from populations.
	// The test runs per session, other origins first: an ordinary session is
	// settled by its first request, where a scan of the requests since would
	// read every one of them.
	err = e.query(ctx, `SELECT s.id FROM sessions s
		WHERE s.last_at >= ?
		  AND NOT EXISTS (SELECT 1 FROM requests o WHERE o.session_id = s.id AND o.origin <> 'tokendot')
		  AND EXISTS (SELECT 1 FROM requests r WHERE r.session_id = s.id AND r.origin = 'tokendot')`,
		[]any{since}, func(scan func(...any) error) error {
			var sid string
			if err := scan(&sid); err != nil {
				return err
			}
			if s, ok := out[sid]; ok {
				s.excluded = true
			}
			return nil
		})
	if err != nil {
		return nil, err
	}
	for _, s := range out {
		if out[s.top].excluded {
			s.excluded = true
		}
	}
	return out, nil
}

// skip reports whether a row of session sid counts nowhere: it belongs to
// TokenDot's own work, or to a session the filter leaves out. A row whose
// session is unknown cannot be placed under a filter, so a filter skips it.
func (c *computation) skip(sid string) bool {
	s, ok := c.sessions[sid]
	if !ok {
		return c.filter.active()
	}
	return s.ignored()
}

// pass is what the windows of one call share: the sessions, the filter
// applied to them, and the request counts the long_sessions lookbacks read.
type pass struct {
	sessions map[string]*session
	filter   sessionFilter
	counts   *requestCounts
}

// newPass loads what the windows ws, oldest first, need.
func (e *Engine) newPass(ctx context.Context, ws []window, loc *time.Location, f sessionFilter) (*pass, error) {
	sessions, err := e.loadSessions(ctx, lookbackStart(ws[0].to, loc))
	if err != nil {
		return nil, err
	}
	if f.active() {
		for _, s := range sessions {
			s.filtered = !f.keeps(sessions[s.top])
		}
	}
	counts, err := e.requestCounts(ctx, sessions, ws, loc)
	if err != nil {
		return nil, err
	}
	return &pass{sessions: sessions, filter: f, counts: counts}, nil
}

// started counts the top-level sessions that count and started in w.
func (p *pass) started(w window) int64 {
	var n int64
	for _, s := range p.sessions {
		if s.top == s.id && !s.ignored() && s.started >= w.from && s.started < w.to {
			n++
		}
	}
	return n
}

// requestCounts holds, for each top-level session, the successful message
// requests of it and its subagents between consecutive bounds: the end of
// every window of a pass and the start of its long_sessions lookback. A
// lookback is then the difference of two prefix sums, so the lookbacks of
// consecutive windows, which mostly overlap, are read from the database once.
type requestCounts struct {
	bounds []int64          // sorted, distinct
	prefix map[string][]int // top-level session -> requests in [bounds[0], bounds[i])
}

func (e *Engine) requestCounts(ctx context.Context, sessions map[string]*session, ws []window, loc *time.Location) (*requestCounts, error) {
	var bounds []int64
	for _, w := range ws {
		bounds = append(bounds, lookbackStart(w.to, loc), w.to)
	}
	slices.Sort(bounds)
	bounds = slices.Compact(bounds)
	rc := &requestCounts{bounds: bounds, prefix: map[string][]int{}}
	for i := range len(bounds) - 1 {
		err := e.query(ctx, `SELECT session_id, COUNT(*) FROM requests
			WHERE kind = 'message' AND error_type IS NULL AND origin <> 'tokendot' AND ts >= ? AND ts < ? GROUP BY session_id`,
			[]any{bounds[i], bounds[i+1]}, func(scan func(...any) error) error {
				var sid string
				var n int
				if err := scan(&sid, &n); err != nil {
					return err
				}
				t := top(sessions, sid).id
				p := rc.prefix[t]
				if p == nil {
					p = make([]int, len(bounds))
					rc.prefix[t] = p
				}
				p[i+1] += n
				return nil
			})
		if err != nil {
			return nil, err
		}
	}
	for _, p := range rc.prefix {
		for i := 1; i < len(p); i++ {
			p[i] += p[i-1]
		}
	}
	return rc, nil
}

// between returns the requests of top-level session id in [from, to), which
// must both be bounds.
func (rc *requestCounts) between(id string, from, to int64) int {
	p := rc.prefix[id]
	if p == nil {
		return 0
	}
	i, _ := slices.BinarySearch(rc.bounds, from)
	j, _ := slices.BinarySearch(rc.bounds, to)
	return p[j] - p[i]
}

// top returns the top-level session of a row's session. A row whose session is
// unknown stands for itself.
func top(sessions map[string]*session, id string) *session {
	if s, ok := sessions[id]; ok {
		return sessions[s.top]
	}
	return &session{id: id, top: id}
}

func pct(n, d int) *float64 {
	if d == 0 {
		return nil
	}
	v := float64(n) * 100 / float64(d)
	return &v
}

func num(v float64) *float64 { return &v }

func val(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

// step computes one or more detectors over a window.
type step func(*computation, *windowResult) error

var (
	// allSteps compute every detector, for the findings page.
	allSteps = []step{
		(*computation).cacheRebuild, (*computation).requestDetectors, (*computation).contextPressure, (*computation).largeOutput,
		(*computation).failureLoops, (*computation).longSessions, (*computation).unverifiedEdits, (*computation).openers,
	}
	// scanSteps are allSteps and what only a Scan has.
	scanSteps = append(slices.Clip(allSteps), (*computation).rework)
	// habitSteps compute the four detectors the statistics page shows.
	habitSteps = []step{(*computation).contextPressure, (*computation).longSessions, (*computation).unverifiedEdits, (*computation).openers}
)

// computeWindow runs the detectors of steps over [w.from, w.to). Evidence is
// resolved only when withEvidence is set, because it costs a query per turn
// index.
func (e *Engine) computeWindow(ctx context.Context, p *pass, w window, loc *time.Location, steps []step, withEvidence bool) (*windowResult, error) {
	c := &computation{e: e, ctx: ctx, pass: p, w: w, loc: loc, withEvidence: withEvidence}
	out := &windowResult{from: w.from, to: w.to, det: map[string]*detResult{}, good: []Good{}}
	for _, step := range steps {
		if err := step(c, out); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(out.good, func(a, b Good) int {
		return cmp.Compare(slices.Index(goodOrder, a.ID), slices.Index(goodOrder, b.ID))
	})
	if withEvidence {
		for _, d := range scanList {
			if out.det[d.id] == nil {
				continue
			}
			out.det[d.id].projects = c.projects[d.id]
			ev, err := c.resolve(c.items[d.id])
			if err != nil {
				return nil, err
			}
			out.det[d.id].evidence = ev
		}
	}
	return out, nil
}

type computation struct {
	e   *Engine
	ctx context.Context
	*pass
	w        window
	loc      *time.Location
	items    map[string][]item
	projects map[string][]ProjectCount

	withEvidence bool
}

func (c *computation) query(q string, args []any, row func(scan func(...any) error) error) error {
	return c.e.query(c.ctx, q, args, row)
}

// setItems keeps the strongest candidates; less orders strongest first.
func (c *computation) setItems(id string, items []item, less func(a, b item) int) {
	slices.SortStableFunc(items, func(a, b item) int {
		if r := less(a, b); r != 0 {
			return r
		}
		if r := cmp.Compare(b.ts, a.ts); r != 0 {
			return r
		}
		return cmp.Compare(a.session, b.session)
	})
	if c.items == nil {
		c.items, c.projects = map[string][]item{}, map[string][]ProjectCount{}
	}
	if c.withEvidence {
		c.projects[id] = c.byProject(items)
	}
	if len(items) > maxEvidence {
		items = items[:maxEvidence]
	}
	c.items[id] = items
}

// byProject counts the items per project, the most expensive first.
func (c *computation) byProject(items []item) []ProjectCount {
	byID := map[int64]*ProjectCount{}
	for _, it := range items {
		t := top(c.sessions, it.session)
		p := byID[t.projectID]
		if p == nil {
			p = &ProjectCount{ProjectID: t.projectID, Project: t.project}
			byID[t.projectID] = p
		}
		p.Count++
		p.USD += it.usd
	}
	out := make([]ProjectCount, 0, len(byID))
	for _, p := range byID {
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b ProjectCount) int {
		return cmp.Or(cmp.Compare(b.USD, a.USD), cmp.Compare(b.Count, a.Count), cmp.Compare(a.ProjectID, b.ProjectID))
	})
	return out[:min(len(out), maxProjects)]
}

func byValueDesc(a, b item) int { return cmp.Compare(b.value, a.value) }

func (c *computation) resolve(items []item) ([]Evidence, error) {
	out := make([]Evidence, 0, len(items))
	for _, it := range items {
		t := top(c.sessions, it.session)
		idx := it.idx
		// The interface opens the top-level session, where a position
		// counted inside a subagent session would point at the wrong turn.
		if it.session != t.id {
			idx = 0
		} else if idx == 0 && it.turn != "" {
			// The position counts every turn of the turn's own session, not
			// only those inside the window.
			err := c.query(`SELECT COUNT(*) FROM turns a JOIN turns t ON t.id = ?
				WHERE a.session_id = t.session_id AND (a.started_at < t.started_at OR (a.started_at = t.started_at AND a.id <= t.id))`,
				[]any{it.turn}, func(scan func(...any) error) error { return scan(&idx) })
			if err != nil {
				return nil, err
			}
		}
		out = append(out, Evidence{SessionID: t.id, Title: t.title, Project: t.project, TS: it.ts, Turn: idx, Value: it.value, Label: it.label})
	}
	return out, nil
}

// group accumulates rows per top-level session for session-level evidence.
// It remembers the latest row, including the session that row belongs to, so
// that a row in a subagent gets no turn index.
type group struct {
	n       int
	value   float64
	lastTS  int64
	turn    string
	session string
}

func (g *group) add(ts int64, turn, session string) {
	g.n++
	if g.n == 1 || ts >= g.lastTS {
		g.lastTS, g.turn, g.session = ts, turn, session
	}
}

func groupItems(groups map[string]*group, value func(*group) float64) []item {
	items := make([]item, 0, len(groups))
	for _, g := range groups {
		items = append(items, item{session: g.session, turn: g.turn, ts: g.lastTS, value: value(g)})
	}
	return items
}

func (c *computation) cacheRebuild(out *windowResult) error {
	r := newResult()
	// The causes come from store.MissCause over the sequence the statistics
	// page builds: per physical session (a subagent has its own prompt cache),
	// over the session's whole history so the previous request can be days
	// before the window, successful message requests only. TokenDot's own
	// requests are not looked at, so they are not in the sequence either;
	// they have sessions of their own, where the two pages agree anyway.
	// A request that missed fewer than RebuildMinTokens is never a rebuild,
	// so only sessions with a larger one are sequenced, and only such
	// requests are classified.
	var items []item
	var count, long, short, tokens int64
	var usd float64
	err := c.query(`WITH cand AS (
			SELECT DISTINCT session_id FROM requests
			WHERE kind = 'message' AND error_type IS NULL AND origin <> 'tokendot' AND ts >= ? AND ts < ?
			  AND input_tokens + cache_write_tokens >= ?),
		seq AS (
			SELECT session_id, COALESCE(turn_id, '') AS turn_id, ts, model, input_tokens AS input,
			       cache_read_tokens AS cr, cache_write_tokens AS cw, cache_write_1h_tokens AS cw1h,
			       ts - LAG(ts) OVER (PARTITION BY session_id ORDER BY ts, id) AS gap
			FROM requests
			WHERE session_id IN (SELECT session_id FROM cand)
			  AND kind = 'message' AND error_type IS NULL AND origin <> 'tokendot' AND ts < ?)
		SELECT session_id, turn_id, ts, model, input, cr, cw, cw1h, gap FROM seq WHERE ts >= ? AND input + cw >= ?`,
		[]any{c.w.from, c.w.to, store.RebuildMinTokens, c.w.to, c.w.from, store.RebuildMinTokens},
		func(scan func(...any) error) error {
			var it item
			var mdl string
			var input, cr, cw, cw1h int64
			var gap sql.NullInt64
			if err := scan(&it.session, &it.turn, &it.ts, &mdl, &input, &cr, &cw, &cw1h, &gap); err != nil {
				return err
			}
			missed := input + cw
			cause := store.MissCause(!gap.Valid, gap.Int64, missed, missed+cr)
			if (cause != store.MissIdleLong && cause != store.MissIdleShort) || c.skip(it.session) {
				return nil
			}
			count++
			if cause == store.MissIdleLong {
				long++
			} else {
				short++
			}
			tokens += missed
			actual := c.cost(model.Request{Model: mdl, InputTokens: input, CacheWriteTokens: cw, CacheWrite1hTokens: cw1h})
			atRead := c.cost(model.Request{Model: mdl, CacheReadTokens: missed})
			it.usd = max(0, actual-atRead)
			usd += it.usd
			it.value = float64(missed)
			items = append(items, it)
			return nil
		})
	if err != nil {
		return err
	}
	r.metric = num(float64(count))
	r.hit = count >= rebuildHit
	r.params["count"] = float64(count)
	r.params["tokens"] = float64(tokens)
	r.params["long"] = float64(long)
	r.params["short"] = float64(short)
	r.impact = Impact{Kind: ImpactConfirmed, USD: usd}
	c.setItems(CacheRebuild, items, byValueDesc)
	out.det[CacheRebuild] = r

	// no_cache_rebuilds counts sessions of either agent with at least 100
	// requests, using the store's definition of a request.
	reqs := map[string]int{}
	err = c.query(`SELECT session_id, COUNT(*) FROM requests
		WHERE ts >= ? AND ts < ? AND kind IN ('message', 'advisor') AND error_type IS NULL AND origin <> 'tokendot'
		GROUP BY session_id`,
		[]any{c.w.from, c.w.to}, func(scan func(...any) error) error {
			var sid string
			var n int
			if err := scan(&sid, &n); err != nil {
				return err
			}
			if !c.skip(sid) {
				reqs[top(c.sessions, sid).id] += n
			}
			return nil
		})
	if err != nil {
		return err
	}
	busy := 0
	for _, n := range reqs {
		if n >= goodRebuildReqs {
			busy++
		}
	}
	if busy >= goodRebuildSess && count == 0 {
		out.good = append(out.good, Good{ID: GoodNoRebuilds, Params: map[string]float64{"sessions": float64(busy)}})
	}
	return nil
}

// cost prices a request with the engine's price table; 0 without a price.
func (c *computation) cost(r model.Request) float64 {
	if c.e.prices == nil {
		return 0
	}
	if v := c.e.prices.Cost(r); v != nil {
		return *v
	}
	return 0
}

// requestDetectors covers the detectors that read requests by model and kind:
// premium_readonly, rate_limited and advisor_cost.
func (c *computation) requestDetectors(out *windowResult) error {
	costByModel := map[string]float64{}
	var total float64
	err := c.query(`SELECT session_id, model, COALESCE(SUM(cost_usd), 0) FROM requests
		WHERE ts >= ? AND ts < ? AND origin <> 'tokendot' GROUP BY session_id, model`,
		[]any{c.w.from, c.w.to}, func(scan func(...any) error) error {
			var sid, m string
			var v float64
			if err := scan(&sid, &m, &v); err != nil {
				return err
			}
			if !c.skip(sid) {
				costByModel[m] += v
				total += v
			}
			return nil
		})
	if err != nil {
		return err
	}
	if err := c.premiumReadonly(out, costByModel, total); err != nil {
		return err
	}

	rateLimits := map[string]*group{}
	advisorBySession := map[string]*group{}
	advisorCalls := map[string]int{}
	var advCost float64
	var advCallsN, advInput int
	err = c.query(`SELECT session_id, COALESCE(turn_id, ''), ts, model, kind, COALESCE(error_type, ''), COALESCE(cost_usd, 0), input_tokens
		FROM requests WHERE ts >= ? AND ts < ? AND origin <> 'tokendot' AND (kind = 'advisor' OR error_type = 'rate_limit')`,
		[]any{c.w.from, c.w.to}, func(scan func(...any) error) error {
			var sid, turn, mdl, kind, errType string
			var ts int64
			var cost float64
			var input int
			if err := scan(&sid, &turn, &ts, &mdl, &kind, &errType, &cost, &input); err != nil {
				return err
			}
			if c.skip(sid) {
				return nil
			}
			t := top(c.sessions, sid).id
			if errType == "rate_limit" {
				g := rateLimits[t]
				if g == nil {
					g = &group{}
					rateLimits[t] = g
				}
				g.add(ts, turn, sid)
			}
			// A failed advisor call costs nothing and is not a call.
			if kind == "advisor" && errType == "" {
				advCost += cost
				advCallsN++
				advInput += input
				advisorCalls[mdl]++
				g := advisorBySession[t]
				if g == nil {
					g = &group{}
					advisorBySession[t] = g
				}
				g.add(ts, turn, sid)
				g.value += cost
			}
			return nil
		})
	if err != nil {
		return err
	}

	rl := newResult()
	n := 0
	for _, g := range rateLimits {
		n += g.n
	}
	rl.metric = num(float64(n))
	rl.hit = n >= rateLimitHit
	rl.params["count"] = float64(n)
	c.setItems(RateLimited, groupItems(rateLimits, func(g *group) float64 { return float64(g.n) }), byValueDesc)
	out.det[RateLimited] = rl

	adv := newResult()
	if total > 0 {
		adv.metric = num(advCost * 100 / total)
	}
	adv.hit = adv.metric != nil && *adv.metric >= advisorHitPercent && advCost >= advisorHitUSD
	adv.params["share"] = val(adv.metric)
	adv.params["cost"] = advCost
	adv.params["calls"] = float64(advCallsN)
	adv.params["avg_input"] = 0
	if advCallsN > 0 {
		adv.params["avg_input"] = float64(advInput) / float64(advCallsN)
	}
	best := ""
	for m, k := range advisorCalls {
		if best == "" || k > advisorCalls[best] || (k == advisorCalls[best] && m < best) {
			best = m
		}
	}
	adv.labels["model"] = best
	calls := groupItems(advisorBySession, func(g *group) float64 { return g.value })
	for i := range calls {
		calls[i].usd = calls[i].value
	}
	c.setItems(AdvisorCost, calls, byValueDesc)
	out.det[AdvisorCost] = adv
	return nil
}

// premiumReadonly finds the most expensive model in use and the share of its
// tool-using turns that only read or searched and wrote little.
func (c *computation) premiumReadonly(out *windowResult, costByModel map[string]float64, total float64) error {
	r := newResult()
	r.impact = Impact{Kind: ImpactEstimated}
	out.det[PremiumReadonly] = r
	r.params["count"], r.params["share"], r.params["cost"] = 0, 0, 0
	r.labels["model"] = ""

	premium, bestOut := "", 0.0
	if total > 0 {
		for m, cost := range costByModel {
			if cost/total < premiumMinShare {
				continue
			}
			p, ok := c.e.prices.Lookup(m)
			if !ok {
				continue
			}
			if premium == "" || p.Output > bestOut || (p.Output == bestOut && (cost > costByModel[premium] || (cost == costByModel[premium] && m < premium))) {
				premium, bestOut = m, p.Output
			}
		}
	}
	if premium == "" {
		c.setItems(PremiumReadonly, nil, byValueDesc)
		return nil
	}
	r.labels["model"] = premium

	// Requests and tool calls of a turn happen at or after its start, so the
	// lower ts bound only narrows the scan; turns may run past the window end.
	var items []item
	withTools, readonly := 0, 0
	var cost float64
	err := c.query(`WITH tt AS (
			SELECT id, session_id, started_at FROM turns
			WHERE started_at >= ? AND started_at < ? AND model = ? AND origin NOT IN ('subagent', 'tokendot')),
		tc AS (
			SELECT turn_id, COUNT(*) AS n, SUM(CASE WHEN kind IN ('read', 'search') THEN 0 ELSE 1 END) AS other
			FROM tool_calls WHERE ts >= ? AND origin <> 'tokendot' AND turn_id IN (SELECT id FROM tt) GROUP BY turn_id),
		rq AS (
			SELECT turn_id, SUM(output_tokens) AS out, COALESCE(SUM(cost_usd), 0) AS cost
			FROM requests WHERE ts >= ? AND origin <> 'tokendot' AND turn_id IN (SELECT id FROM tt) GROUP BY turn_id)
		SELECT tt.id, tt.session_id, tt.started_at, tc.other, COALESCE(rq.out, 0), COALESCE(rq.cost, 0)
		FROM tt JOIN tc ON tc.turn_id = tt.id LEFT JOIN rq ON rq.turn_id = tt.id`,
		[]any{c.w.from, c.w.to, premium, c.w.from, c.w.from}, func(scan func(...any) error) error {
			var it item
			var other, output int
			var tcost float64
			if err := scan(&it.turn, &it.session, &it.ts, &other, &output, &tcost); err != nil {
				return err
			}
			if c.skip(it.session) {
				return nil
			}
			withTools++
			if other == 0 && output < readonlyMaxOutput {
				readonly++
				cost += tcost
				it.value, it.usd = tcost, tcost
				items = append(items, it)
			}
			return nil
		})
	if err != nil {
		return err
	}
	r.metric = pct(readonly, withTools)
	r.hit = r.metric != nil && *r.metric >= readonlyHitPercent && readonly >= readonlyHitTurns
	r.params["count"] = float64(readonly)
	r.params["share"] = val(r.metric)
	r.params["cost"] = cost
	r.impact = Impact{Kind: ImpactEstimated, Low: cost * 0.10, High: cost * 0.25}
	c.setItems(PremiumReadonly, items, byValueDesc)
	return nil
}

func (c *computation) contextPressure(out *windowResult) error {
	groups := map[string]*group{}
	err := c.query(`SELECT session_id, ts FROM session_events WHERE kind = 'compaction' AND ts >= ? AND ts < ?`,
		[]any{c.w.from, c.w.to}, func(scan func(...any) error) error {
			var sid string
			var ts int64
			if err := scan(&sid, &ts); err != nil {
				return err
			}
			if c.skip(sid) {
				return nil
			}
			t := top(c.sessions, sid).id
			if groups[t] == nil {
				groups[t] = &group{}
			}
			// Events belong to no turn.
			groups[t].add(ts, "", sid)
			return nil
		})
	if err != nil {
		return err
	}
	for sid, g := range groups {
		if g.n < compactionsPerSession {
			delete(groups, sid)
		}
	}
	r := newResult()
	r.metric = num(float64(len(groups)))
	r.hit = len(groups) >= pressureHit
	r.params["count"] = float64(len(groups))
	c.setItems(ContextPressure, groupItems(groups, func(g *group) float64 { return float64(g.n) }), byValueDesc)
	out.det[ContextPressure] = r
	return nil
}

func (c *computation) largeOutput(out *windowResult) error {
	var items []item
	chars := 0
	// Claude Code only: Codex's exec tool runs nested calls and returns their
	// combined JSON, so its size says nothing about one command's output.
	err := c.query(`SELECT c.session_id, COALESCE(c.turn_id, ''), c.ts, c.name, c.result_chars
		FROM tool_calls c JOIN sessions s ON s.id = c.session_id
		WHERE s.agent = 'claude-code' AND c.kind = 'exec' AND c.origin <> 'tokendot'
		  AND c.result_chars >= ? AND c.ts >= ? AND c.ts < ?`,
		[]any{store.LargeResultChars, c.w.from, c.w.to}, func(scan func(...any) error) error {
			var it item
			var n int
			if err := scan(&it.session, &it.turn, &it.ts, &it.label, &n); err != nil {
				return err
			}
			if c.skip(it.session) {
				return nil
			}
			it.value = float64(n)
			chars += n
			items = append(items, it)
			return nil
		})
	if err != nil {
		return err
	}
	r := newResult()
	r.metric = num(float64(len(items)))
	r.hit = len(items) >= largeOutputHit
	r.params["count"] = float64(len(items))
	r.params["chars"] = float64(chars)
	c.setItems(LargeCommandOutput, items, byValueDesc)
	out.det[LargeCommandOutput] = r
	return nil
}

func (c *computation) failureLoops(out *windowResult) error {
	type loopKey struct{ session, name, hash string }
	loops := map[loopKey]*group{}
	// A call without an input hash cannot be told apart from a different
	// call to the same tool, so it never forms a loop.
	err := c.query(`SELECT session_id, COALESCE(turn_id, ''), ts, name, input_hash FROM tool_calls
		WHERE ok = 0 AND ts >= ? AND ts < ? AND input_hash IS NOT NULL AND input_hash <> '' AND origin <> 'tokendot'`,
		[]any{c.w.from, c.w.to}, func(scan func(...any) error) error {
			var sid, turn, name, hash string
			var ts int64
			if err := scan(&sid, &turn, &ts, &name, &hash); err != nil {
				return err
			}
			if c.skip(sid) {
				return nil
			}
			k := loopKey{top(c.sessions, sid).id, name, hash}
			if loops[k] == nil {
				loops[k] = &group{}
			}
			loops[k].add(ts, turn, sid)
			return nil
		})
	if err != nil {
		return err
	}
	var items []item
	failures := 0
	for k, g := range loops {
		if g.n < store.LoopMinFailures {
			continue
		}
		failures += g.n
		items = append(items, item{session: g.session, turn: g.turn, ts: g.lastTS, value: float64(g.n), label: k.name})
	}
	r := newResult()
	r.metric = num(float64(len(items)))
	r.hit = len(items) >= loopHit
	r.params["count"] = float64(len(items))
	r.params["failures"] = float64(failures)
	c.setItems(ToolFailureLoop, items, func(a, b item) int {
		if v := byValueDesc(a, b); v != 0 {
			return v
		}
		return cmp.Compare(a.label, b.label)
	})
	out.det[ToolFailureLoop] = r

	calls := 0
	err = c.query(`SELECT session_id, COUNT(*) FROM tool_calls WHERE ts >= ? AND ts < ? AND origin <> 'tokendot' GROUP BY session_id`,
		[]any{c.w.from, c.w.to}, func(scan func(...any) error) error {
			var sid string
			var n int
			if err := scan(&sid, &n); err != nil {
				return err
			}
			if !c.skip(sid) {
				calls += n
			}
			return nil
		})
	if err != nil {
		return err
	}
	if calls >= goodLoopCalls && len(items) == 0 {
		out.good = append(out.good, Good{ID: GoodNoFailureLoop, Params: map[string]float64{"calls": float64(calls)}})
	}
	return nil
}

func (c *computation) longSessions(out *windowResult) error {
	// Every request of a session started in the lookback happens after its
	// start, so its requests in [lookFrom, w.to) are all it made before the
	// window end; later ones are not counted, so an old window keeps its value.
	lookFrom := lookbackStart(c.w.to, c.loc)
	var population []int
	for _, s := range c.sessions {
		if s.top == s.id && !s.ignored() && s.started >= lookFrom && s.started < c.w.to {
			population = append(population, c.counts.between(s.id, lookFrom, c.w.to))
		}
	}
	threshold := max(longMinRequests, percentile95(population))

	var items []item
	for _, s := range c.sessions {
		if s.top != s.id || s.ignored() || s.started < c.w.from || s.started >= c.w.to {
			continue
		}
		if n := c.counts.between(s.id, lookFrom, c.w.to); n >= threshold {
			items = append(items, item{session: s.id, ts: s.started, value: float64(n)})
		}
	}
	r := newResult()
	r.metric = num(float64(len(items)))
	r.hit = len(items) >= longHit
	r.params["count"] = float64(len(items))
	r.params["threshold"] = float64(threshold)
	c.setItems(LongSessions, items, byValueDesc)

	// The trigger point of a long session is the request that reached the
	// threshold.
	kept := c.items[LongSessions]
	for i := range kept {
		if !c.withEvidence {
			break
		}
		ids := []any{}
		for _, s := range c.sessions {
			if s.top == kept[i].session {
				ids = append(ids, s.id)
			}
		}
		args := append(ids, c.w.to, threshold-1)
		err := c.query(`SELECT session_id, ts, COALESCE(turn_id, '') FROM requests
			WHERE session_id IN (?`+strings.Repeat(", ?", len(ids)-1)+`) AND kind = 'message' AND error_type IS NULL AND origin <> 'tokendot' AND ts < ?
			ORDER BY ts, id LIMIT 1 OFFSET ?`, args, func(scan func(...any) error) error {
			return scan(&kept[i].session, &kept[i].ts, &kept[i].turn)
		})
		if err != nil {
			return err
		}
	}
	out.det[LongSessions] = r
	return nil
}

// percentile95 is the nearest-rank 95th percentile: the smallest value with
// at least 95% of the population at or below it. The rank is computed in
// integers so that, say, 20 sessions give rank 19 and not 20 through rounding.
// An empty population gives 0.
func percentile95(v []int) int {
	if len(v) == 0 {
		return 0
	}
	slices.Sort(v)
	return v[(95*len(v)+99)/100-1]
}

func (c *computation) unverifiedEdits(out *windowResult) error {
	// The session's majority origin, as the store computes it: the most
	// frequent origin among its own message requests, ties broken by name.
	type vote struct {
		origin string
		n      int
	}
	votes := map[string]vote{}
	err := c.query(`SELECT session_id, origin, COUNT(*) FROM requests
		WHERE kind = 'message' AND origin <> 'tokendot' AND ts >= ? AND ts < ? GROUP BY session_id, origin`,
		[]any{c.w.from, c.w.to}, func(scan func(...any) error) error {
			var sid string
			var v vote
			if err := scan(&sid, &v.origin, &v.n); err != nil {
				return err
			}
			cur, ok := votes[sid]
			if !ok || v.n > cur.n || (v.n == cur.n && v.origin < cur.origin) {
				votes[sid] = v
			}
			return nil
		})
	if err != nil {
		return err
	}

	type editSession struct {
		group
		verified bool
	}
	edits := map[string]*editSession{}
	// Codex applies its patches from inside a script, which is an exec call
	// with changed lines.
	err = c.query(`SELECT t.session_id, COALESCE(t.turn_id, ''), t.ts, t.kind = 'edit' OR (s.agent = 'codex' AND t.lines_added IS NOT NULL), t.verify
		FROM tool_calls t LEFT JOIN sessions s ON s.id = t.session_id
		WHERE t.ts >= ? AND t.ts < ? AND t.origin <> 'tokendot' AND (t.kind = 'edit' OR t.verify = 1 OR t.lines_added IS NOT NULL)`,
		[]any{c.w.from, c.w.to}, func(scan func(...any) error) error {
			var sid, turn string
			var ts int64
			var edit sql.NullBool
			var verify int
			if err := scan(&sid, &turn, &ts, &edit, &verify); err != nil {
				return err
			}
			if c.skip(sid) || (!edit.Bool && verify == 0) {
				return nil
			}
			t := top(c.sessions, sid).id
			es := edits[t]
			if es == nil {
				es = &editSession{}
				edits[t] = es
			}
			if verify == 1 {
				es.verified = true
			}
			if edit.Bool {
				es.add(ts, turn, sid)
			}
			return nil
		})
	if err != nil {
		return err
	}

	var items []item
	total := 0
	for sid, es := range edits {
		s, ok := c.sessions[sid]
		// agy imports edit calls, but it does not classify verification commands.
		if !ok || s.agent == model.AgentAgy || s.top != s.id || s.started < c.w.from || s.started >= c.w.to || votes[sid].origin != "human" || es.n == 0 {
			continue
		}
		total++
		if !es.verified {
			items = append(items, item{session: es.session, turn: es.turn, ts: es.lastTS, value: float64(es.n)})
		}
	}
	r := newResult()
	r.metric = pct(len(items), total)
	r.hit = r.metric != nil && *r.metric >= unverifiedHitPercent && total >= unverifiedHitTotal
	r.params["count"] = float64(len(items))
	r.params["total"] = float64(total)
	r.params["share"] = val(r.metric)
	c.setItems(UnverifiedEdits, items, byValueDesc)
	out.det[UnverifiedEdits] = r

	if total >= goodEditsTotal && val(r.metric) <= goodEditsMaxShare {
		out.good = append(out.good, Good{ID: GoodVerifiedEdits, Params: map[string]float64{"total": float64(total), "share": val(r.metric)}})
	}
	return nil
}

func (c *computation) openers(out *windowResult) error {
	// "First human turn" and "the previous turn" both look at the session's
	// whole history, which may start before the window. Short prompts and
	// commands are dropped only after a turn is known to be an opener, so a
	// command does not make the next prompt an opener.
	var items []item
	total := 0
	// agy imports prompt lengths without the flags for prompt anchors.
	err := c.query(`WITH ss AS (
			SELECT DISTINCT session_id FROM turns WHERE agent <> ? AND origin = 'human' AND started_at >= ? AND started_at < ?),
		t AS (
			SELECT id, session_id, started_at, origin, prompt_chars, prompt_flags,
			       LAG(started_at) OVER (PARTITION BY session_id ORDER BY started_at, id) AS prev,
			       SUM(CASE WHEN origin = 'human' THEN 1 ELSE 0 END)
			           OVER (PARTITION BY session_id ORDER BY started_at, id ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS humans,
			       ROW_NUMBER() OVER (PARTITION BY session_id ORDER BY started_at, id) AS idx
			FROM turns WHERE origin <> 'tokendot' AND session_id IN (SELECT session_id FROM ss))
		SELECT id, session_id, started_at, prompt_chars, prompt_flags, idx FROM t
		WHERE origin = 'human' AND started_at >= ? AND started_at < ?
		  AND (humans = 1 OR started_at - prev > ?)
		  AND prompt_chars >= ? AND (prompt_flags & ?) = 0`,
		[]any{model.AgentAgy, c.w.from, c.w.to, c.w.from, c.w.to, openerGapMS, openerMinChars, promptIsCommandFlag},
		func(scan func(...any) error) error {
			var it item
			var chars, flags int
			if err := scan(&it.turn, &it.session, &it.ts, &chars, &flags, &it.idx); err != nil {
				return err
			}
			if c.skip(it.session) {
				return nil
			}
			total++
			if flags&promptAnchorBits == 0 {
				it.value = float64(chars)
				items = append(items, it)
			}
			return nil
		})
	if err != nil {
		return err
	}
	r := newResult()
	r.metric = pct(len(items), total)
	r.hit = r.metric != nil && *r.metric >= anchorHitPercent && total >= anchorHitTotal
	r.params["count"] = float64(len(items))
	r.params["total"] = float64(total)
	r.params["share"] = val(r.metric)
	// Most recent first.
	c.setItems(OpenerWithoutAnchor, items, func(a, b item) int { return cmp.Compare(b.ts, a.ts) })
	out.det[OpenerWithoutAnchor] = r

	if total >= goodOpenersTotal && val(r.metric) <= goodOpenersMaxMiss {
		out.good = append(out.good, Good{ID: GoodAnchoredOpens, Params: map[string]float64{"total": float64(total), "share": val(r.metric)}})
	}
	return nil
}
