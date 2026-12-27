package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

// slotMS is the granularity of the direct (non-rollup) path. Every time zone
// in use today has an offset that is a multiple of 15 minutes, so a 15-minute
// slot never straddles a local day or week boundary.
const slotMS = 15 * 60 * 1000

// maxBuckets caps a series so a careless range cannot build a huge response.
const maxBuckets = 20000

// scope is a Filter plus restrictions only the store itself uses.
type scope struct {
	Filter
	// sessions, when set, limits the query to these session IDs (the session
	// detail view). Rollups cannot express it, so it forces the direct path.
	sessions []string
}

// useRollup reports whether the additive metrics of f can be read from
// rollup_hourly: both ends must be whole hours (zero means unbounded).
func useRollup(f Filter) bool {
	return f.From%hourMS == 0 && f.To%hourMS == 0
}

func validRange(f Filter) error {
	if f.From < 0 || f.To < 0 {
		return badQuery("negative time")
	}
	if f.From != 0 && f.To != 0 && f.To <= f.From {
		return badQuery("to must be after from")
	}
	return nil
}

func loadLocation(tz string) (*time.Location, error) {
	if tz == "" {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, badQuery("unknown time zone %q", tz)
	}
	return loc, nil
}

// cols names the columns a filter applies to in one source.
type cols struct {
	ts, agent, model, origin, project, session string
}

var (
	rollupFilter  = cols{"hour", "agent", "model", "origin", "project_id", ""}
	requestFilter = cols{"r.ts", "s.agent", "r.model", "r.origin", "s.project_id", "r.session_id"}
	toolFilter    = cols{"t.ts", "s.agent", "t.model", "t.origin", "s.project_id", "t.session_id"}
	turnFilter    = cols{"t.started_at", "s.agent", "t.model", "t.origin", "s.project_id", "t.session_id"}
)

// where builds the WHERE clause of sc for one source.
func where(sc scope, c cols, extra ...string) (string, []any) {
	conds := append([]string{}, extra...)
	var args []any
	add := func(cond string, v any) {
		conds = append(conds, cond)
		args = append(args, v)
	}
	if sc.From != 0 {
		add(c.ts+" >= ?", sc.From)
	}
	if sc.To != 0 {
		add(c.ts+" < ?", sc.To)
	}
	if sc.Agent != "" {
		add(c.agent+" = ?", sc.Agent)
	}
	if sc.Model != "" {
		add(c.model+" = ?", sc.Model)
	}
	if sc.Origin != "" {
		add(c.origin+" = ?", sc.Origin)
	}
	if sc.ProjectID != 0 {
		add(c.project+" = ?", sc.ProjectID)
	}
	switch {
	case sc.sessions == nil:
	case len(sc.sessions) == 0:
		conds = append(conds, "0")
	default:
		conds = append(conds, c.session+" IN ("+placeholders(len(sc.sessions))+")")
		args = append(args, anys(sc.sessions)...)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// groupExpr is the SQL expression of a group in each source. Tool calls and
// turns are not requests, so under the kind group they count as "message":
// they belong to the main conversation, not to advisor or derived rows.
type groupExpr struct{ rollup, req, tool, turn string }

var groupExprs = map[string]groupExpr{
	"":           {"''", "''", "''", "''"},
	GroupModel:   {"model", "r.model", "COALESCE(t.model, '')", "COALESCE(t.model, '')"},
	GroupAgent:   {"agent", "s.agent", "s.agent", "s.agent"},
	GroupProject: {"project_id", "COALESCE(s.project_id, 0)", "COALESCE(s.project_id, 0)", "COALESCE(s.project_id, 0)"},
	GroupOrigin:  {"origin", "r.origin", "t.origin", "t.origin"},
	GroupKind:    {"kind", "r.kind", "'message'", "'message'"},
}

// effortExpr is the effort group. Effort is known per request only: rollups
// do not keep it and tool calls and turns have none, so the group always
// reads requests and its rows carry request metrics alone.
var effortExpr = groupExpr{req: "COALESCE(r.effort, '')"}

// sessionJoin returns the join of sessions onto alias when the filter or the
// group expression reads a session column, and "" otherwise; skipping it
// saves a primary-key lookup per row on the common unfiltered queries.
func sessionJoin(sc scope, expr, alias string) string {
	if sc.Agent == "" && sc.ProjectID == 0 && !strings.Contains(expr, "s.") {
		return ""
	}
	return " JOIN sessions s ON s.id = " + alias + ".session_id"
}

// groupOf returns the expressions of a group that splits requests by a
// column. The token_type group splits each request's tokens instead and has
// its own queries.
func groupOf(g string) (groupExpr, error) {
	if g == GroupEffort {
		return effortExpr, nil
	}
	e, ok := groupExprs[g]
	if !ok || g == "" {
		return groupExpr{}, badQuery("unknown group %q", g)
	}
	return e, nil
}

// additive holds the metrics that can be summed across hours and groups.
type additive struct {
	requests, apiErrors, unpriced int64
	tokens                        Tokens
	cost, advisor, unrecorded     float64
}

func (a *additive) add(b additive) {
	a.requests += b.requests
	a.apiErrors += b.apiErrors
	a.unpriced += b.unpriced
	a.tokens.Input += b.tokens.Input
	a.tokens.Output += b.tokens.Output
	a.tokens.CacheRead += b.tokens.CacheRead
	a.tokens.CacheWrite += b.tokens.CacheWrite
	a.cost += b.cost
	a.advisor += b.advisor
	a.unrecorded += b.unrecorded
}

type addRow struct {
	slot int64
	key  string
	v    additive
}

// additiveRows sums requests by group and, when slot > 0, by time slot. The
// rollup path supports only hour slots.
func (s *Store) additiveRows(ctx context.Context, sc scope, g groupExpr, slot int64, rollup bool) ([]addRow, error) {
	var q string
	var args []any
	if rollup && sc.sessions == nil {
		slotExpr := "0"
		if slot > 0 {
			slotExpr = "hour"
		}
		w, a := where(sc, rollupFilter)
		q = `SELECT ` + slotExpr + `, ` + g.rollup + `,
			SUM(CASE WHEN kind IN ('message', 'advisor') THEN requests - errors ELSE 0 END), SUM(errors),
			SUM(unpriced_requests), SUM(input_tokens), SUM(output_tokens), SUM(cache_read_tokens),
			SUM(cache_write_tokens), SUM(cost_usd),
			SUM(CASE WHEN kind = 'advisor' THEN cost_usd ELSE 0 END),
			SUM(CASE WHEN kind = 'unrecorded' THEN cost_usd ELSE 0 END)
			FROM rollup_hourly` + w + ` GROUP BY 1, 2`
		args = a
	} else {
		slotExpr := "0"
		if slot > 0 {
			slotExpr = "r.ts - (r.ts % " + strconv.FormatInt(slot, 10) + ")"
		}
		w, a := where(sc, requestFilter)
		q = `SELECT ` + slotExpr + `, ` + g.req + `,
			SUM(r.kind IN ('message', 'advisor') AND r.error_type IS NULL), SUM(r.error_type IS NOT NULL),
			SUM(r.error_type IS NULL AND r.cost_usd IS NULL), SUM(r.input_tokens), SUM(r.output_tokens),
			SUM(r.cache_read_tokens), SUM(r.cache_write_tokens), SUM(COALESCE(r.cost_usd, 0)),
			SUM(CASE WHEN r.kind = 'advisor' THEN COALESCE(r.cost_usd, 0) ELSE 0 END),
			SUM(CASE WHEN r.kind = 'unrecorded' THEN COALESCE(r.cost_usd, 0) ELSE 0 END)
			FROM requests r` + sessionJoin(sc, g.req, "r") + w + ` GROUP BY 1, 2`
		args = a
	}
	rows, err := s.r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []addRow
	for rows.Next() {
		var r addRow
		v := &r.v
		if err := rows.Scan(&r.slot, &r.key, &v.requests, &v.apiErrors, &v.unpriced, &v.tokens.Input,
			&v.tokens.Output, &v.tokens.CacheRead, &v.tokens.CacheWrite, &v.cost, &v.advisor, &v.unrecorded); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type countRow struct {
	slot int64
	key  string
	n    int64
}

// toolFailureRows counts failed tool calls by group and, when slot > 0, by slot.
func (s *Store) toolFailureRows(ctx context.Context, sc scope, g groupExpr, slot int64) ([]countRow, error) {
	slotExpr := "0"
	if slot > 0 {
		slotExpr = "t.ts - (t.ts % " + strconv.FormatInt(slot, 10) + ")"
	}
	w, args := where(sc, toolFilter, "t.ok = 0")
	rows, err := s.r.QueryContext(ctx, `SELECT `+slotExpr+`, `+g.tool+`, COUNT(*)
		FROM tool_calls t`+sessionJoin(sc, g.tool, "t")+w+` GROUP BY 1, 2`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []countRow
	for rows.Next() {
		var r countRow
		if err := rows.Scan(&r.slot, &r.key, &r.n); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type turnSample struct {
	started  int64
	key      string
	duration int64
	ttft     sql.NullInt64
}

// turnSamples returns the finished turns in scope. Medians need every value,
// so they are fetched rather than aggregated in SQL.
func (s *Store) turnSamples(ctx context.Context, sc scope, g groupExpr) ([]turnSample, error) {
	w, args := where(sc, turnFilter, "t.ended != 'open'", "t.duration_ms IS NOT NULL")
	rows, err := s.r.QueryContext(ctx, `SELECT t.started_at, `+g.turn+`, t.duration_ms, t.ttft_ms
		FROM turns t`+sessionJoin(sc, g.turn, "t")+w, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []turnSample
	for rows.Next() {
		var t turnSample
		if err := rows.Scan(&t.started, &t.key, &t.duration, &t.ttft); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// requestDurations returns the known durations of the model requests in
// scope, by group.
func (s *Store) requestDurations(ctx context.Context, sc scope, g groupExpr) (map[string][]int64, error) {
	w, args := where(sc, requestFilter, "r.kind = 'message'", "r.duration_ms IS NOT NULL")
	out := map[string][]int64{}
	err := s.each(ctx, `SELECT `+g.req+`, r.duration_ms FROM requests r`+sessionJoin(sc, g.req, "r")+w, args,
		func(scan func(...any) error) error {
			var k string
			var d int64
			if err := scan(&k, &d); err != nil {
				return err
			}
			out[k] = append(out[k], d)
			return nil
		})
	return out, err
}

// median of xs, which it sorts. An even count averages the middle two,
// rounded down.
func median(xs []int64) *int64 {
	if len(xs) == 0 {
		return nil
	}
	slices.Sort(xs)
	n := len(xs)
	m := xs[n/2]
	if n%2 == 0 {
		a, b := xs[n/2-1], xs[n/2]
		m = a + (b-a)/2
	}
	return &m
}

// noAPIErrors reports whether a scope is limited to an agent whose API errors
// are unavailable.
func noAPIErrors(agent string) bool { return agent == model.AgentCodex || agent == model.AgentAgy }

// totals computes Totals for every group in scope. Group "" yields one entry
// with key "".
func (s *Store) totals(ctx context.Context, sc scope, group string, rollup bool) (map[string]*Totals, error) {
	g := groupExprs[group]
	requestOnly := group == GroupEffort
	if requestOnly {
		g, rollup = effortExpr, false
	}
	adds, err := s.additiveRows(ctx, sc, g, 0, rollup)
	if err != nil {
		return nil, err
	}
	var fails []countRow
	var turns []turnSample
	if !requestOnly {
		if fails, err = s.toolFailureRows(ctx, sc, g, 0); err != nil {
			return nil, err
		}
		if turns, err = s.turnSamples(ctx, sc, g); err != nil {
			return nil, err
		}
	}
	reqDurs, err := s.requestDurations(ctx, sc, g)
	if err != nil {
		return nil, err
	}
	out := map[string]*Totals{}
	get := func(k string) *Totals {
		t := out[k]
		if t == nil {
			t = &Totals{}
			out[k] = t
		}
		return t
	}
	apiErrs := map[string]int64{}
	for _, r := range adds {
		t := get(r.key)
		t.CostUSD += r.v.cost
		t.AdvisorCostUSD += r.v.advisor
		t.UnrecordedCostUSD += r.v.unrecorded
		t.UnpricedRequests += r.v.unpriced
		t.Requests += r.v.requests
		t.Tokens.Input += r.v.tokens.Input
		t.Tokens.Output += r.v.tokens.Output
		t.Tokens.CacheRead += r.v.tokens.CacheRead
		t.Tokens.CacheWrite += r.v.tokens.CacheWrite
		apiErrs[r.key] += r.v.apiErrors
	}
	for _, r := range fails {
		get(r.key).ToolFailures += r.n
	}
	durs := map[string][]int64{}
	ttfts := map[string][]int64{}
	for _, t := range turns {
		get(t.key).Turns++
		durs[t.key] = append(durs[t.key], t.duration)
		if t.ttft.Valid {
			ttfts[t.key] = append(ttfts[t.key], t.ttft.Int64)
		}
	}
	if group == "" {
		get("")
	}
	for k, t := range out {
		t.TurnP50MS = median(durs[k])
		t.TTFTP50MS = median(ttfts[k])
		t.RequestP50MS = median(reqDurs[k])
		if !noAPIErrors(sc.Agent) && !(group == GroupAgent && noAPIErrors(k)) {
			n := apiErrs[k]
			t.APIErrors = &n
		}
	}
	return out, nil
}

// ------------------------------------------------------------------ Summary

// Summary compares [from, to) with the period of equal length before it. When
// either end is open there is no previous period and Previous stays empty.
func (s *Store) Summary(ctx context.Context, f Filter) (Summary, error) {
	return s.summary(ctx, f, useRollup(f))
}

func (s *Store) summary(ctx context.Context, f Filter, rollup bool) (Summary, error) {
	if err := validRange(f); err != nil {
		return Summary{}, err
	}
	out := Summary{From: f.From, To: f.To}
	cur, err := s.totals(ctx, scope{Filter: f}, "", rollup)
	if err != nil {
		return Summary{}, err
	}
	out.Current = *cur[""]
	prev := emptyTotals(f.Agent)
	if f.From != 0 && f.To != 0 {
		pf := f
		// Clamping at 0 makes the previous period open-ended at the start,
		// which is the same thing since no data predates 1970.
		pf.From, pf.To = max(f.From-(f.To-f.From), 0), f.From
		m, err := s.totals(ctx, scope{Filter: pf}, "", rollup)
		if err != nil {
			return Summary{}, err
		}
		prev = *m[""]
	}
	out.Previous = prev
	return out, nil
}

func emptyTotals(agent string) Totals {
	var t Totals
	if !noAPIErrors(agent) {
		t.APIErrors = new(int64)
	}
	return t
}

// ------------------------------------------------------------------- Table

// Table returns one row per group, ordered by cost, largest first.
func (s *Store) Table(ctx context.Context, q TableQuery) ([]TableRow, error) {
	return s.table(ctx, scope{Filter: q.Filter}, q.Group, useRollup(q.Filter))
}

func (s *Store) table(ctx context.Context, sc scope, group string, rollup bool) ([]TableRow, error) {
	if group == GroupTokenType {
		if err := validRange(sc.Filter); err != nil {
			return nil, err
		}
		return s.tokenTypeTable(ctx, sc)
	}
	if _, err := groupOf(group); err != nil {
		return nil, err
	}
	if err := validRange(sc.Filter); err != nil {
		return nil, err
	}
	m, err := s.totals(ctx, sc, group, rollup)
	if err != nil {
		return nil, err
	}
	names, err := s.namer(ctx, group)
	if err != nil {
		return nil, err
	}
	out := make([]TableRow, 0, len(m))
	for k, t := range m {
		out = append(out, TableRow{Key: k, Name: names(k), Totals: *t})
	}
	slices.SortFunc(out, func(a, b TableRow) int {
		if c := cmp.Compare(b.CostUSD, a.CostUSD); c != 0 {
			return c
		}
		return cmp.Compare(a.Key, b.Key)
	})
	return out, nil
}

// namer returns the display name function of a group.
func (s *Store) namer(ctx context.Context, group string) (func(string) string, error) {
	switch group {
	case GroupAgent:
		return agentName, nil
	case GroupProject:
		names := map[string]string{}
		rows, err := s.r.QueryContext(ctx, "SELECT id, name FROM projects")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id, name string
			if err := rows.Scan(&id, &name); err != nil {
				return nil, err
			}
			names[id] = name
		}
		return func(k string) string { return names[k] }, rows.Err()
	}
	return func(k string) string { return k }, nil
}

func agentName(k string) string {
	switch k {
	case model.AgentClaudeCode:
		return "Claude Code"
	case model.AgentCodex:
		return "Codex"
	case model.AgentAgy:
		return "Antigravity"
	case model.AgentKimiCode:
		return "Kimi Code"
	case model.AgentOpenCode:
		return "OpenCode"
	case model.AgentDsh:
		return "DeepSeek Harness"
	}
	return k
}

// ------------------------------------------------------------------ Series

var measureUnits = map[string]string{
	MeasureCost:         "usd",
	MeasureTokens:       "tokens",
	MeasureRequests:     "count",
	MeasureErrors:       "count",
	MeasureAPIErrors:    "count",
	MeasureToolFailures: "count",
	MeasureTurnP50:      "ms",
	MeasureTTFTP50:      "ms",
}

// groupMeasures lists the measures of the groups that support only some.
var groupMeasures = map[string][]string{
	GroupTokenType: {MeasureCost, MeasureTokens},
	GroupEffort:    {MeasureCost, MeasureTokens, MeasureRequests},
}

// buckets returns the start of every bucket that intersects [from, to).
func buckets(from, to int64, bucket string, loc *time.Location) ([]int64, error) {
	var next func(t time.Time) time.Time
	var t time.Time
	switch bucket {
	case Bucket5Min, Bucket15Min, BucketHour:
		step := time.Hour
		switch bucket {
		case Bucket5Min:
			step = 5 * time.Minute
		case Bucket15Min:
			step = 15 * time.Minute
		}
		ms := step.Milliseconds()
		t = time.UnixMilli(from - from%ms).UTC()
		next = func(t time.Time) time.Time { return t.Add(step) }
	case BucketDay, BucketWeek:
		l := time.UnixMilli(from).In(loc)
		back := 0
		if bucket == BucketWeek {
			back = (int(l.Weekday()) + 6) % 7 // days since Monday
		}
		t = time.Date(l.Year(), l.Month(), l.Day()-back, 0, 0, 0, 0, loc)
		step := 1
		if bucket == BucketWeek {
			step = 7
		}
		// Calendar arithmetic, not 24-hour steps, so days stay aligned to
		// local midnight across daylight-saving changes.
		next = func(t time.Time) time.Time {
			y, m, d := t.Date()
			return time.Date(y, m, d+step, 0, 0, 0, 0, loc)
		}
	default:
		return nil, badQuery("unknown bucket %q", bucket)
	}
	var out []int64
	for ; t.UnixMilli() < to; t = next(t) {
		if len(out) == maxBuckets {
			return nil, badQuery("range has more than %d buckets", maxBuckets)
		}
		out = append(out, t.UnixMilli())
	}
	return out, nil
}

// bucketIndex returns the bucket that holds ts.
func bucketIndex(bs []int64, ts int64) int {
	i := sort.Search(len(bs), func(i int) bool { return bs[i] > ts }) - 1
	return max(i, 0)
}

// Series returns one measure over time, split by one dimension.
func (s *Store) Series(ctx context.Context, q SeriesQuery) (Series, error) {
	return s.series(ctx, q, useRollup(q.Filter))
}

func (s *Store) series(ctx context.Context, q SeriesQuery, rollup bool) (Series, error) {
	unit, ok := measureUnits[q.Measure]
	if !ok {
		return Series{}, badQuery("unknown measure %q", q.Measure)
	}
	var g groupExpr
	var err error
	if q.Group != GroupTokenType {
		if g, err = groupOf(q.Group); err != nil {
			return Series{}, err
		}
	}
	median := q.Measure == MeasureTurnP50 || q.Measure == MeasureTTFTP50
	if median && q.Group == GroupKind {
		return Series{}, badQuery("measure %s cannot be grouped by kind", q.Measure)
	}
	if ms, ok := groupMeasures[q.Group]; ok && !slices.Contains(ms, q.Measure) {
		return Series{}, badQuery("measure %s cannot be grouped by %s", q.Measure, q.Group)
	}
	if q.Group == GroupTokenType && q.TokenType != "" {
		return Series{}, badQuery("group %s cannot be narrowed by a token type", q.Group)
	}
	switch q.TokenType {
	case "", TokenInput, TokenOutput, TokenCacheRead, TokenCacheWrite:
	default:
		return Series{}, badQuery("unknown token type %q", q.TokenType)
	}
	if q.From <= 0 || q.To <= q.From {
		return Series{}, badQuery("series needs from < to")
	}
	loc, err := loadLocation(q.TZ)
	if err != nil {
		return Series{}, err
	}
	bs, err := buckets(q.From, q.To, q.Bucket, loc)
	if err != nil {
		return Series{}, err
	}
	sc := scope{Filter: q.Filter}
	out := Series{Buckets: bs, Unit: unit, Series: []SeriesItem{}}
	switch {
	case median:
		err = s.medianSeries(ctx, &out, sc, q, g)
	case q.Group == GroupTokenType:
		err = s.tokenTypeSeries(ctx, &out, sc, q)
	default:
		err = s.additiveSeries(ctx, &out, sc, q, g, rollup && q.Group != GroupEffort)
	}
	if err != nil {
		return Series{}, err
	}
	names, err := s.namer(ctx, q.Group)
	if err != nil {
		return Series{}, err
	}
	for i := range out.Series {
		if out.Series[i].Key != "other" || out.Other == nil {
			out.Series[i].Name = names(out.Series[i].Key)
		} else {
			out.Series[i].Name = "other"
		}
	}
	return out, nil
}

func (s *Store) additiveSeries(ctx context.Context, out *Series, sc scope, q SeriesQuery, g groupExpr, rollup bool) error {
	// Rollups are hourly, so a bucket finer than an hour needs the detail
	// rows, and a 5-minute bucket needs slots no coarser than itself.
	fine := q.Bucket == Bucket5Min || q.Bucket == Bucket15Min
	rollup = rollup && useRollup(q.Filter) && !fine
	slot, toolSlot := int64(slotMS), int64(slotMS)
	if q.Bucket == Bucket5Min {
		slot, toolSlot = 5*60*1000, 5*60*1000
	}
	if rollup {
		slot = hourMS
	}
	vals := map[string][]float64{}
	put := func(key string, ts int64, v float64) {
		row := vals[key]
		if row == nil {
			row = make([]float64, len(out.Buckets))
			vals[key] = row
		}
		row[bucketIndex(out.Buckets, ts)] += v
	}
	if q.Measure != MeasureToolFailures && !(q.Measure == MeasureAPIErrors && noAPIErrors(q.Agent)) {
		rows, err := s.additiveRows(ctx, sc, g, slot, rollup)
		if err != nil {
			return err
		}
		for _, r := range rows {
			var v float64
			switch q.Measure {
			case MeasureCost:
				v = r.v.cost
			case MeasureTokens:
				v = float64(tokenValue(r.v.tokens, q.TokenType))
			case MeasureRequests:
				v = float64(r.v.requests)
			case MeasureErrors, MeasureAPIErrors:
				v = float64(r.v.apiErrors)
			}
			put(r.key, r.slot, v)
		}
	}
	if q.Measure == MeasureErrors || q.Measure == MeasureToolFailures {
		rows, err := s.toolFailureRows(ctx, sc, g, toolSlot)
		if err != nil {
			return err
		}
		for _, r := range rows {
			put(r.key, r.slot, float64(r.n))
		}
	}
	foldSeries(out, vals)
	return nil
}

// foldSeries adds the groups of an additive measure to out, largest total
// first, with the groups beyond MaxSeries summed into "other".
func foldSeries(out *Series, vals map[string][]float64) {
	type group struct {
		key   string
		total float64
		vals  []float64
	}
	var groups []group
	for k, v := range vals {
		var total float64
		for _, x := range v {
			total += x
		}
		// A group present only through zero values (unpriced cost, derived
		// rows under requests) adds nothing but a flat line.
		if total == 0 {
			continue
		}
		groups = append(groups, group{k, total, v})
	}
	slices.SortFunc(groups, func(a, b group) int {
		if c := cmp.Compare(b.total, a.total); c != 0 {
			return c
		}
		return cmp.Compare(a.key, b.key)
	})
	if len(groups) > MaxSeries {
		other := group{key: "other", vals: make([]float64, len(out.Buckets))}
		for _, gr := range groups[MaxSeries:] {
			out.Other = append(out.Other, gr.key)
			for i, x := range gr.vals {
				other.vals[i] += x
			}
		}
		groups = append(groups[:MaxSeries], other)
	}
	for _, gr := range groups {
		item := SeriesItem{Key: gr.key, Values: make([]*float64, len(gr.vals))}
		for i := range gr.vals {
			item.Values[i] = &gr.vals[i]
		}
		out.Series = append(out.Series, item)
	}
}

func tokenValue(t Tokens, typ string) int64 {
	switch typ {
	case TokenInput:
		return t.Input
	case TokenOutput:
		return t.Output
	case TokenCacheRead:
		return t.CacheRead
	case TokenCacheWrite:
		return t.CacheWrite
	}
	return t.Input + t.Output + t.CacheRead + t.CacheWrite
}

// -------------------------------------------------------------- token_type

// tokenClasses are the keys of the token_type group, in the order of Tokens.
var tokenClasses = [4]string{TokenInput, TokenOutput, TokenCacheRead, TokenCacheWrite}

// typeCell is the tokens and recorded cost of the requests of one time slot
// or bucket and one model.
type typeCell struct {
	slot                                int64
	model                               string
	input, output, read, write, write1h int64
	cost                                float64
}

func (c *typeCell) add(d typeCell) {
	c.input += d.input
	c.output += d.output
	c.read += d.read
	c.write += d.write
	c.write1h += d.write1h
	c.cost += d.cost
}

func (c typeCell) tokens() [4]int64 { return [4]int64{c.input, c.output, c.read, c.write} }

// costs splits the cell's recorded cost over the four classes in proportion
// to what the pricer charges for each, so the parts always add up to the
// recorded cost even where it came from other prices. Recorded cost that the
// pricer cannot split (the model has no price now) goes to output.
func (c typeCell) costs(u unitPrices) [4]float64 {
	if c.cost == 0 {
		return [4]float64{}
	}
	parts := [4]float64{float64(c.input) * u.input / priceUnit, float64(c.output) * u.output / priceUnit,
		u.atRead(c.read), u.write(c.write, c.write1h)}
	sum := parts[0] + parts[1] + parts[2] + parts[3]
	if sum == 0 {
		return [4]float64{1: c.cost}
	}
	k := c.cost / sum
	for i := range parts {
		parts[i] *= k
	}
	return parts
}

// typeCells sums the requests in scope by time slot and model; slot 0 sums
// by model alone. Every kind counts, as in the cost and token totals.
func (s *Store) typeCells(ctx context.Context, sc scope, slot int64) ([]typeCell, error) {
	slotExpr := "0"
	if slot > 0 {
		slotExpr = "r.ts - (r.ts % " + strconv.FormatInt(slot, 10) + ")"
	}
	w, args := where(sc, requestFilter)
	var out []typeCell
	err := s.each(ctx, `SELECT `+slotExpr+`, r.model, SUM(r.input_tokens), SUM(r.output_tokens), SUM(r.cache_read_tokens),
			SUM(r.cache_write_tokens), SUM(r.cache_write_1h_tokens), SUM(COALESCE(r.cost_usd, 0))
		FROM requests r`+sessionJoin(sc, "", "r")+w+` GROUP BY 1, 2`, args, func(scan func(...any) error) error {
		var c typeCell
		if err := scan(&c.slot, &c.model, &c.input, &c.output, &c.read, &c.write, &c.write1h, &c.cost); err != nil {
			return err
		}
		out = append(out, c)
		return nil
	})
	return out, err
}

// tokenTypeSeries splits cost or tokens over time by token class. The cost is
// split per time bucket and model, so the slots are folded into
// buckets first.
func (s *Store) tokenTypeSeries(ctx context.Context, out *Series, sc scope, q SeriesQuery) error {
	slot := int64(slotMS)
	if q.Bucket == Bucket5Min {
		slot = 5 * 60 * 1000
	}
	cells, err := s.typeCells(ctx, sc, slot)
	if err != nil {
		return err
	}
	type key struct {
		bucket int
		model  string
	}
	idx := map[key]int{}
	var keys []key
	var folded []typeCell // in query order, so sums do not depend on map order
	for _, c := range cells {
		k := key{bucketIndex(out.Buckets, c.slot), c.model}
		i, ok := idx[k]
		if !ok {
			i = len(folded)
			idx[k] = i
			keys = append(keys, k)
			folded = append(folded, typeCell{model: c.model})
		}
		folded[i].add(c)
	}
	pr := s.prices()
	vals := map[string][]float64{}
	for j, c := range folded {
		var v [4]float64
		if q.Measure == MeasureCost {
			v = c.costs(pr.of(c.model))
		} else {
			for i, n := range c.tokens() {
				v[i] = float64(n)
			}
		}
		for i, cls := range tokenClasses {
			row := vals[cls]
			if row == nil {
				row = make([]float64, len(out.Buckets))
				vals[cls] = row
			}
			row[keys[j].bucket] += v[i]
		}
	}
	foldSeries(out, vals)
	return nil
}

// tokenTypeTable returns one row per token class with its cost and its own
// tokens; every other field stays empty. Classes with neither are left out.
func (s *Store) tokenTypeTable(ctx context.Context, sc scope) ([]TableRow, error) {
	cells, err := s.typeCells(ctx, sc, 0)
	if err != nil {
		return nil, err
	}
	pr := s.prices()
	var cost [4]float64
	var tokens [4]int64
	for _, c := range cells {
		v, t := c.costs(pr.of(c.model)), c.tokens()
		for i := range cost {
			cost[i] += v[i]
			tokens[i] += t[i]
		}
	}
	out := []TableRow{}
	for i, k := range tokenClasses {
		if cost[i] == 0 && tokens[i] == 0 {
			continue
		}
		row := TableRow{Key: k, Name: k}
		row.CostUSD = cost[i]
		own := [4]*int64{&row.Tokens.Input, &row.Tokens.Output, &row.Tokens.CacheRead, &row.Tokens.CacheWrite}
		*own[i] = tokens[i]
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b TableRow) int {
		return cmp.Or(cmp.Compare(b.CostUSD, a.CostUSD), cmp.Compare(a.Key, b.Key))
	})
	return out, nil
}

func (s *Store) medianSeries(ctx context.Context, out *Series, sc scope, q SeriesQuery, g groupExpr) error {
	turns, err := s.turnSamples(ctx, sc, g)
	if err != nil {
		return err
	}
	type group struct {
		key string
		n   int
		per [][]int64 // values per bucket
	}
	byKey := map[string]*group{}
	for _, t := range turns {
		v := t.duration
		if q.Measure == MeasureTTFTP50 {
			if !t.ttft.Valid {
				continue
			}
			v = t.ttft.Int64
		}
		gr := byKey[t.key]
		if gr == nil {
			gr = &group{key: t.key, per: make([][]int64, len(out.Buckets))}
			byKey[t.key] = gr
		}
		i := bucketIndex(out.Buckets, t.started)
		gr.per[i] = append(gr.per[i], v)
		gr.n++
	}
	groups := make([]*group, 0, len(byKey))
	for _, gr := range byKey {
		groups = append(groups, gr)
	}
	slices.SortFunc(groups, func(a, b *group) int {
		if c := cmp.Compare(b.n, a.n); c != 0 {
			return c
		}
		return cmp.Compare(a.key, b.key)
	})
	if len(groups) > MaxSeries {
		other := &group{key: "other", per: make([][]int64, len(out.Buckets))}
		for _, gr := range groups[MaxSeries:] {
			out.Other = append(out.Other, gr.key)
			for i, xs := range gr.per {
				other.per[i] = append(other.per[i], xs...)
			}
		}
		groups = append(groups[:MaxSeries], other)
	}
	for _, gr := range groups {
		item := SeriesItem{Key: gr.key, Values: make([]*float64, len(out.Buckets))}
		for i, xs := range gr.per {
			if m := median(xs); m != nil {
				f := float64(*m)
				item.Values[i] = &f
			}
		}
		out.Series = append(out.Series, item)
	}
	return nil
}

// ------------------------------------------------------------------- Today

// Today returns the tray panel data for the local day of q.Now.
func (s *Store) Today(ctx context.Context, q TodayQuery) (Today, error) {
	loc, err := loadLocation(q.TZ)
	if err != nil {
		return Today{}, err
	}
	now := time.UnixMilli(q.Now).In(loc)
	y, mo, d := now.Date()
	dayStart := time.Date(y, mo, d, 0, 0, 0, 0, loc).UnixMilli()
	out := Today{DayStart: dayStart, Now: q.Now, ByModel: []TableRow{}, RateLimits: []RateLimitRow{}}

	out.Totals = emptyTotals("")
	if q.Now > dayStart {
		sc := scope{Filter: Filter{From: dayStart, To: q.Now}}
		m, err := s.totals(ctx, sc, "", false)
		if err != nil {
			return Today{}, err
		}
		out.Totals = *m[""]
		if out.ByModel, err = s.table(ctx, sc, GroupModel, false); err != nil {
			return Today{}, err
		}
	}

	// A previous day counts toward the baseline when it has any data at all,
	// so a day whose usage started later than now's time of day adds $0
	// rather than being skipped.
	var sum, sumTokens float64
	var days int
	for i := 1; i <= 7; i++ {
		start := time.Date(y, mo, d-i, 0, 0, 0, 0, loc).UnixMilli()
		end := time.Date(y, mo, d-i+1, 0, 0, 0, 0, loc).UnixMilli()
		upTo := time.Date(y, mo, d-i, now.Hour(), now.Minute(), now.Second(), now.Nanosecond(), loc).UnixMilli()
		upTo = min(upTo, end)
		var cost float64
		var tokens, n int64
		err := s.r.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN ts < ? THEN COALESCE(cost_usd, 0) ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN ts < ? THEN input_tokens + output_tokens + cache_read_tokens + cache_write_tokens ELSE 0 END), 0),
			COUNT(*) FROM requests WHERE ts >= ? AND ts < ?`, upTo, upTo, start, end).Scan(&cost, &tokens, &n)
		if err != nil {
			return Today{}, err
		}
		if n > 0 {
			sum += cost
			sumTokens += float64(tokens)
			days++
		}
	}
	if days > 0 {
		b, bt := sum/float64(days), sumTokens/float64(days)
		out.BaselineCostUSD, out.BaselineTokens = &b, &bt
	}

	// Codex can move the weekly window from secondary to primary and stop
	// reporting secondary. Show the newest snapshot for each known duration.
	rows, err := s.r.QueryContext(ctx, `SELECT agent, name, ts, used_percent, window_minutes, resets_at,
		COALESCE(plan_type, '') FROM (
			SELECT *, ROW_NUMBER() OVER (PARTITION BY agent, window_minutes ORDER BY ts DESC, name) AS rn
			FROM rate_limits
		) WHERE window_minutes <= 0 OR rn = 1 ORDER BY agent, name`)
	if err != nil {
		return Today{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var r RateLimitRow
		if err := rows.Scan(&r.Agent, &r.Name, &r.TS, &r.UsedPercent, &r.WindowMinutes, &r.ResetsAt, &r.PlanType); err != nil {
			return Today{}, err
		}
		out.RateLimits = append(out.RateLimits, r)
	}
	return out, rows.Err()
}

// -------------------------------------------------------- reference lists

// Projects returns every project ordered by name.
func (s *Store) Projects(ctx context.Context) ([]Project, error) {
	rows, err := s.r.QueryContext(ctx, "SELECT id, root, name, kind FROM projects ORDER BY name, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		var p Project
		if err := rows.Scan(&p.ID, &p.Root, &p.Name, &p.Kind); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Models returns every model name seen, including models only present in
// rollups of pruned history.
func (s *Store) Models(ctx context.Context) ([]string, error) {
	cutoff, err := retentionCutoff(ctx, s.r)
	if err != nil {
		return nil, err
	}
	// Rollups cover every request from the first whole hour after the cutoff;
	// only older requests (re-ingested after a prune) need a direct look.
	rows, err := s.r.QueryContext(ctx, `SELECT model FROM rollup_hourly
		UNION SELECT model FROM requests WHERE ts < ? ORDER BY 1`, ceilHour(cutoff))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Overview describes what the database holds.
func (s *Store) Overview(ctx context.Context) (Overview, error) {
	// A concurrent prune must not move the boundary between the cutoff
	// read and the query that combines detail with hourly counts.
	tx, err := s.r.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Overview{}, err
	}
	defer tx.Rollback()
	cutoff, err := retentionCutoff(ctx, tx)
	if err != nil {
		return Overview{}, err
	}
	out := Overview{Agents: []AgentOverview{}, RetentionCutoff: cutoff}
	byAgent := map[string]*AgentOverview{}
	get := func(a string) *AgentOverview {
		o := byAgent[a]
		if o == nil {
			o = &AgentOverview{Agent: a}
			byAgent[a] = o
		}
		return o
	}

	rows, err := tx.QueryContext(ctx, `SELECT agent, missing_since IS NOT NULL, COALESCE(last_error, '') != '',
		COALESCE(unknown_types, '') FROM source_files`)
	if err != nil {
		return Overview{}, err
	}
	for rows.Next() {
		var agent, unknown string
		var missing, failed bool
		if err := rows.Scan(&agent, &missing, &failed, &unknown); err != nil {
			rows.Close()
			return Overview{}, err
		}
		o := get(agent)
		o.Files++
		if missing {
			o.MissingFiles++
		}
		if failed {
			o.FileErrors++
		}
		if unknown != "" {
			var m map[string]int
			if err := json.Unmarshal([]byte(unknown), &m); err != nil {
				rows.Close()
				return Overview{}, fmt.Errorf("store: unknown_types: %w", err)
			}
			for k, n := range m {
				if o.UnknownTypes == nil {
					o.UnknownTypes = map[string]int{}
				}
				o.UnknownTypes[k] += n
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Overview{}, err
	}

	// /status runs on every refresh. Probe the two ends of requests_session
	// per session for the exact times (including errors and derived rows).
	// Rollups survive pruning, so count only complete hours from them. Read
	// any earlier detail directly, including late imports before the cutoff.
	rows, err = tx.QueryContext(ctx, `WITH counts AS (
			SELECT agent, SUM(requests - errors) AS n FROM rollup_hourly
			WHERE hour >= ?1 AND kind IN ('message', 'advisor') GROUP BY agent
			UNION ALL
			SELECT s.agent, COUNT(*) FROM requests r JOIN sessions s ON s.id = r.session_id
			WHERE r.ts < ?1 AND r.kind IN ('message', 'advisor') AND r.error_type IS NULL GROUP BY s.agent
		)
		SELECT s.agent, COUNT(*),
			COALESCE((SELECT SUM(n) FROM counts WHERE agent = s.agent), 0),
			COALESCE(MIN((SELECT MIN(ts) FROM requests WHERE session_id = s.id)), 0),
			COALESCE(MAX((SELECT MAX(ts) FROM requests WHERE session_id = s.id)), 0)
		FROM sessions s GROUP BY s.agent`, ceilHour(cutoff))
	if err != nil {
		return Overview{}, err
	}
	for rows.Next() {
		var agent string
		var sessions, n, first, last int64
		if err := rows.Scan(&agent, &sessions, &n, &first, &last); err != nil {
			rows.Close()
			return Overview{}, err
		}
		o := get(agent)
		o.Sessions, o.Requests, o.FirstTS, o.LastTS = sessions, n, first, last
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Overview{}, err
	}

	for _, o := range byAgent {
		out.Agents = append(out.Agents, *o)
	}
	slices.SortFunc(out.Agents, func(a, b AgentOverview) int { return cmp.Compare(a.Agent, b.Agent) })
	return out, nil
}
