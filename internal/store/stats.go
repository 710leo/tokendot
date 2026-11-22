package store

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/710leo/tokendot/internal/model"
)

// The statistics page's blocks, docs/implementation-plan.md §16. They read
// the detail tables only: what they explain (causes, sizes, percentiles) is
// not in the hourly rollups.

// successful selects the requests the blocks count: model requests that
// did not fail. Advisor and derived rows carry no prompt of their own.
const successful = "r.kind = 'message' AND r.error_type IS NULL"

// statsRange checks the period of a statistics query, which must be bounded.
func statsRange(f Filter) error {
	if f.From <= 0 || f.To <= f.From {
		return badQuery("statistics need from < to")
	}
	return nil
}

// statsBuckets checks a StatsQuery and returns the buckets of its chart.
func statsBuckets(q StatsQuery) ([]int64, error) {
	if err := statsRange(q.Filter); err != nil {
		return nil, err
	}
	loc, err := loadLocation(q.TZ)
	if err != nil {
		return nil, err
	}
	return buckets(q.From, q.To, q.Bucket, loc)
}

// previous is the period of equal length right before f, as in Summary.
func previous(f Filter) Filter {
	pf := f
	pf.From, pf.To = max(f.From-(f.To-f.From), 0), f.From
	return pf
}

// rate is n out of d as a percentage; nil when d is below MinRateSamples.
func rate(n, d int64) *float64 {
	if d < MinRateSamples || d == 0 {
		return nil
	}
	v := float64(n) * 100 / float64(d)
	return &v
}

// p50p90 returns the median of xs, which it sorts, and its nearest-rank
// 90th percentile. The median is nil for no values, the P90 for fewer than
// MinRateSamples.
func p50p90(xs []int64) (p50, p90 *int64) {
	p50 = median(xs) // sorts
	if len(xs) >= MinRateSamples {
		v := percentile(xs, 90)
		p90 = &v
	}
	return p50, p90
}

// ------------------------------------------------------------------ prices

// priceUnit is the size of the single-class requests the unit prices are
// read with, so they come out per million tokens like the price table.
const priceUnit = 1_000_000

// unitPrices is what a million tokens of each class cost for one model.
type unitPrices struct {
	input, output, read, write5m, write1h float64
}

// prices reads unit prices from the store's pricer, one model at a time.
// Pricing is linear in each token class (§16.1), so a single-class request
// gives that class's price; asking once per model instead of once per row
// keeps the pricer's name lookup out of the inner loops.
type prices struct {
	pricer Pricer
	memo   map[string]unitPrices
}

func (s *Store) prices() *prices {
	return &prices{pricer: s.getPricer(), memo: map[string]unitPrices{}}
}

// of returns the unit prices of a model; all zero without a pricer or a price.
func (p *prices) of(m string) unitPrices {
	if u, ok := p.memo[m]; ok {
		return u
	}
	var u unitPrices
	if p.pricer != nil {
		one := func(r model.Request) float64 {
			r.Model = m
			if c := p.pricer(r); c != nil {
				return *c
			}
			return 0
		}
		u = unitPrices{
			input:   one(model.Request{InputTokens: priceUnit}),
			output:  one(model.Request{OutputTokens: priceUnit}),
			read:    one(model.Request{CacheReadTokens: priceUnit}),
			write5m: one(model.Request{CacheWriteTokens: priceUnit}),
			write1h: one(model.Request{CacheWriteTokens: priceUnit, CacheWrite1hTokens: priceUnit}),
		}
	}
	p.memo[m] = u
	return u
}

// write is the cost of cache writes, cw1h of them in the 1-hour tier. A
// 1-hour count above the total is charged as all 1-hour, as the pricer does.
func (u unitPrices) write(cw, cw1h int64) float64 {
	w1h := min(cw1h, cw)
	return (float64(cw-w1h)*u.write5m + float64(w1h)*u.write1h) / priceUnit
}

// missed is the cost of the input that missed the cache: uncached input
// and cache writes.
func (u unitPrices) missed(input, cw, cw1h int64) float64 {
	return float64(input)*u.input/priceUnit + u.write(cw, cw1h)
}

// atRead is the cost of tokens at the cache-read price.
func (u unitPrices) atRead(tokens int64) float64 {
	return float64(tokens) * u.read / priceUnit
}

// ------------------------------------------------------------------- Heads

// Heads returns the section heads for [from, to) and the period before it.
func (s *Store) Heads(ctx context.Context, f Filter) (HeadSummary, error) {
	if err := statsRange(f); err != nil {
		return HeadSummary{}, err
	}
	// Summary decides the source of the cost from the current period and
	// uses it for both; so does this, so the costs agree exactly.
	rollup := useRollup(f)
	out := HeadSummary{From: f.From, To: f.To}
	var err error
	if out.Current, err = s.heads(ctx, f, rollup); err != nil {
		return HeadSummary{}, err
	}
	if out.Previous, err = s.heads(ctx, previous(f), rollup); err != nil {
		return HeadSummary{}, err
	}
	return out, nil
}

func (s *Store) heads(ctx context.Context, f Filter, rollup bool) (Heads, error) {
	var h Heads
	sc := scope{Filter: f}
	// The cost and tokens are read exactly as totals reads them for Summary.
	adds, err := s.additiveRows(ctx, sc, groupExprs[""], 0, rollup)
	if err != nil {
		return Heads{}, err
	}
	for _, r := range adds {
		h.CostUSD += r.v.cost
		h.Tokens += tokenValue(r.v.tokens, "")
	}

	// Turns leave out subagents unless the filter asks for an origin; the
	// waited turns are the human ones, or the filtered origin's.
	extra := []string{"t.ended != 'open'"}
	if f.Origin == "" {
		extra = append(extra, "t.origin <> '"+string(model.OriginSubagent)+"'")
	}
	waited := cmp.Or(f.Origin, string(model.OriginHuman))
	w, args := where(sc, turnFilter, extra...)
	var durs []int64
	err = s.each(ctx, `SELECT t.origin = ?, t.ended = ?, t.duration_ms FROM turns t`+sessionJoin(sc, "", "t")+w,
		append([]any{waited, model.TurnInterrupted}, args...), func(scan func(...any) error) error {
			var isWaited, interrupted bool
			var dur sql.NullInt64
			if err := scan(&isWaited, &interrupted, &dur); err != nil {
				return err
			}
			h.Turns++
			if !isWaited {
				return nil
			}
			h.WaitedTurns++
			if interrupted {
				h.InterruptedTurns++
			}
			if dur.Valid {
				durs = append(durs, dur.Int64)
			}
			return nil
		})
	if err != nil {
		return Heads{}, err
	}
	if h.Turns > 0 {
		v := h.CostUSD / float64(h.Turns)
		h.CostPerTurnUSD = &v
	}
	h.TurnTimed = int64(len(durs))
	h.TurnP50MS, h.TurnP90MS = p50p90(durs)
	h.InterruptRate = rate(h.InterruptedTurns, h.WaitedTurns)

	w, args = where(sc, toolFilter, "t.ok IS NOT NULL")
	err = s.r.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(t.ok = 0), 0) FROM tool_calls t`+
		sessionJoin(sc, "", "t")+w, args...).Scan(&h.ToolCalls, &h.ToolFailures)
	if err != nil {
		return Heads{}, err
	}
	h.ToolFailureRate = rate(h.ToolFailures, h.ToolCalls)
	return h, nil
}

// -------------------------------------------------------------- CacheStats

// missRow is one request in a statistics span with its place in its session.
type missRow struct {
	session string
	ts      int64
	model   string
	input   int64
	read    int64
	write   int64
	write1h int64
	first   bool  // no earlier request in the session
	gap     int64 // since the previous request; 0 when first
}

func (r missRow) missed() int64    { return r.input + r.write }
func (r missRow) inputSide() int64 { return r.input + r.read + r.write }
func (r missRow) cause() string    { return MissCause(r.first, r.gap, r.missed(), r.inputSide()) }

// missRows calls fn, in time order, for every request in span that passes
// its filters, with the gap to the previous request of the same physical
// session. The previous request is found before the model and origin filters
// apply and over the session's whole history (§16.3): it may predate the span
// or have another model or origin. Agent and project select whole sessions.
//
// The sequence is built here rather than with LAG in SQL: the window function
// and the sort it needs cost several times the scan itself.
func (s *Store) missRows(ctx context.Context, span Filter, fn func(missRow)) error {
	sc := scope{Filter: Filter{From: span.From, To: span.To, Agent: span.Agent, ProjectID: span.ProjectID}}
	w, args := where(sc, requestFilter, successful)
	var keep []string
	var kargs []any
	if span.Model != "" {
		keep = append(keep, "r.model = ?")
		kargs = append(kargs, span.Model)
	}
	if span.Origin != "" {
		keep = append(keep, "r.origin = ?")
		kargs = append(kargs, span.Origin)
	}
	if len(keep) == 0 {
		keep = []string{"1"}
	}
	type seqRow struct {
		missRow
		id   string
		keep bool
	}
	var rows []seqRow
	// requests_ts already yields ts order, so ORDER BY costs no sort.
	err := s.each(ctx, `SELECT r.session_id, r.id, r.ts, r.model, `+strings.Join(keep, " AND ")+`, r.input_tokens,
			r.cache_read_tokens, r.cache_write_tokens, r.cache_write_1h_tokens
		FROM requests r`+sessionJoin(sc, "", "r")+w+` ORDER BY r.ts`, append(kargs, args...),
		func(scan func(...any) error) error {
			var r seqRow
			if err := scan(&r.session, &r.id, &r.ts, &r.model, &r.keep, &r.input, &r.read, &r.write, &r.write1h); err != nil {
				return err
			}
			rows = append(rows, r)
			return nil
		})
	if err != nil {
		return err
	}
	// Requests of the same moment are ordered by id, as in the findings engine.
	for i := 0; i < len(rows); {
		j := i + 1
		for j < len(rows) && rows[j].ts == rows[i].ts {
			j++
		}
		if j-i > 1 {
			slices.SortFunc(rows[i:j], func(a, b seqRow) int { return cmp.Compare(a.id, b.id) })
		}
		i = j
	}
	var sessions []string
	seen := map[string]bool{}
	for _, r := range rows {
		if r.keep && !seen[r.session] {
			seen[r.session] = true
			sessions = append(sessions, r.session)
		}
	}
	last, err := s.lastBefore(ctx, sessions, span.From)
	if err != nil {
		return err
	}
	for _, r := range rows {
		prev, ok := last[r.session]
		last[r.session] = r.ts
		if !r.keep {
			continue
		}
		r.first = !ok
		if ok {
			r.gap = r.ts - prev
		}
		fn(r.missRow)
	}
	return nil
}

// maxIn caps the IN lists built from data, well under SQLite's limit on
// bound parameters.
const maxIn = 500

// lastBefore returns the time of the last successful request before ts of
// each of the sessions that has one.
func (s *Store) lastBefore(ctx context.Context, sessions []string, ts int64) (map[string]int64, error) {
	out := map[string]int64{}
	if ts <= 0 {
		return out, nil
	}
	for len(sessions) > 0 {
		chunk := sessions[:min(len(sessions), maxIn)]
		sessions = sessions[len(chunk):]
		err := s.each(ctx, `SELECT s.id, (SELECT r.ts FROM requests r WHERE r.session_id = s.id AND r.ts < ? AND `+successful+`
				ORDER BY r.ts DESC LIMIT 1) AS prev
			FROM sessions s WHERE s.id IN (`+placeholders(len(chunk))+`) AND prev IS NOT NULL`,
			append([]any{ts}, anys(chunk)...), func(scan func(...any) error) error {
				var id string
				var prev int64
				if err := scan(&id, &prev); err != nil {
					return err
				}
				out[id] = prev
				return nil
			})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// CacheStats returns the prompt-cache block for [from, to).
func (s *Store) CacheStats(ctx context.Context, q StatsQuery) (CacheStats, error) {
	bs, err := statsBuckets(q)
	if err != nil {
		return CacheStats{}, err
	}
	n := len(bs)
	out := CacheStats{Buckets: bs, HitRate: make([]*float64, n), Miss: make([]MissSeries, len(MissCauses)),
		Sessions: []RebuildSession{}}
	causeIdx := map[string]int{}
	for i, c := range MissCauses {
		out.Miss[i] = MissSeries{Cause: c, Values: make([]float64, n)}
		causeIdx[c] = i
	}
	reqs := make([]int64, n)
	side := make([]int64, n)
	read := make([]int64, n)
	bySession := map[string]*RebuildSession{}
	pr := s.prices()

	// One pass over both periods: the previous one only adds to its totals.
	span := q.Filter
	span.From = previous(q.Filter).From
	err = s.missRows(ctx, span, func(r missRow) {
		cur := r.ts >= q.From
		t := &out.Previous
		if cur {
			t = &out.Current
		}
		cause := r.cause()
		u := pr.of(r.model)
		missed := r.missed()
		cost := u.missed(r.input, r.write, r.write1h)
		t.Requests++
		t.InputSideTokens += r.inputSide()
		t.CacheReadTokens += r.read
		t.MissCostUSD += cost
		var extra float64
		if IsRebuild(cause) {
			extra = max(0, cost-u.atRead(missed))
			t.Rebuilds++
			t.RebuildTokens += missed
			t.RebuildCostUSD += cost
			t.RebuildExtraUSD += extra
		}
		if !cur {
			return
		}
		i := bucketIndex(bs, r.ts)
		reqs[i]++
		side[i] += r.inputSide()
		read[i] += r.read
		m := &out.Miss[causeIdx[cause]]
		m.Values[i] += cost
		m.Tokens += missed
		m.Requests++
		if IsRebuild(cause) {
			rs := bySession[r.session]
			if rs == nil {
				rs = &RebuildSession{SessionID: r.session}
				bySession[r.session] = rs
			}
			rs.Rebuilds++
			rs.Tokens += missed
			rs.ExtraUSD += extra
			rs.LastTS = max(rs.LastTS, r.ts)
		}
	})
	if err != nil {
		return CacheStats{}, err
	}
	for i := range n {
		if reqs[i] >= MinRateSamples && side[i] > 0 {
			v := float64(read[i]) * 100 / float64(side[i])
			out.HitRate[i] = &v
		}
	}
	for i := range out.Miss {
		for _, v := range out.Miss[i].Values {
			out.Miss[i].CostUSD += v
		}
	}
	for _, t := range []*CacheTotals{&out.Current, &out.Previous} {
		if t.InputSideTokens > 0 {
			v := float64(t.CacheReadTokens) * 100 / float64(t.InputSideTokens)
			t.HitRate = &v
		}
	}
	if out.Sessions, err = s.topRebuilds(ctx, bySession); err != nil {
		return CacheStats{}, err
	}
	return out, nil
}

// maxRebuildSessions is how many sessions CacheStats lists.
const maxRebuildSessions = 3

// topRebuilds folds rebuilds into their top-level sessions and returns the
// ones with the largest surcharge, with their titles and projects.
func (s *Store) topRebuilds(ctx context.Context, bySession map[string]*RebuildSession) ([]RebuildSession, error) {
	out := []RebuildSession{}
	if len(bySession) == 0 {
		return out, nil
	}
	roots, err := s.roots(ctx)
	if err != nil {
		return nil, err
	}
	byTop := map[string]*RebuildSession{}
	for sid, rs := range bySession {
		top := roots(sid)
		t := byTop[top]
		if t == nil {
			t = &RebuildSession{SessionID: top}
			byTop[top] = t
		}
		t.Rebuilds += rs.Rebuilds
		t.Tokens += rs.Tokens
		t.ExtraUSD += rs.ExtraUSD
		t.LastTS = max(t.LastTS, rs.LastTS)
	}
	for _, t := range byTop {
		out = append(out, *t)
	}
	slices.SortFunc(out, func(a, b RebuildSession) int {
		return cmp.Or(cmp.Compare(b.ExtraUSD, a.ExtraUSD), cmp.Compare(b.Tokens, a.Tokens), cmp.Compare(a.SessionID, b.SessionID))
	})
	out = out[:min(len(out), maxRebuildSessions)]
	ids := make([]string, len(out))
	idx := map[string]int{}
	for i, t := range out {
		ids[i] = t.SessionID
		idx[t.SessionID] = i
	}
	err = s.each(ctx, `SELECT s.id, COALESCE(s.title, ''), COALESCE(p.name, '')
		FROM sessions s LEFT JOIN projects p ON p.id = s.project_id WHERE s.id IN (`+placeholders(len(ids))+`)`,
		anys(ids), func(scan func(...any) error) error {
			var id, title, project string
			if err := scan(&id, &title, &project); err != nil {
				return err
			}
			out[idx[id]].Title, out[idx[id]].Project = title, project
			return nil
		})
	return out, err
}

// roots returns a function from a session ID to its top-level session. It
// follows parent_id to the end of the chain, since a Codex subagent can start
// subagents of its own, as the findings engine does. A parent without a row
// ends the chain there, and the seen set guards against a cycle.
func (s *Store) roots(ctx context.Context) (func(string) string, error) {
	type link struct {
		parent string
		known  bool // the parent has a row
	}
	parents := map[string]link{}
	err := s.each(ctx, `SELECT c.id, c.parent_id, p.id IS NOT NULL FROM sessions c
		LEFT JOIN sessions p ON p.id = c.parent_id WHERE c.parent_id IS NOT NULL`, nil,
		func(scan func(...any) error) error {
			var id string
			var l link
			if err := scan(&id, &l.parent, &l.known); err != nil {
				return err
			}
			parents[id] = l
			return nil
		})
	if err != nil {
		return nil, err
	}
	return func(id string) string {
		seen := map[string]bool{id: true}
		for {
			l, ok := parents[id]
			if !ok || !l.known || seen[l.parent] {
				return id
			}
			seen[l.parent] = true
			id = l.parent
		}
	}, nil
}

// ------------------------------------------------------------ ContextStats

// ContextStats returns the input-size block for [from, to).
func (s *Store) ContextStats(ctx context.Context, q StatsQuery) (ContextStats, error) {
	bs, err := statsBuckets(q)
	if err != nil {
		return ContextStats{}, err
	}
	n := len(bs)
	out := ContextStats{Buckets: bs, P50: make([]*int64, n), P90: make([]*int64, n),
		Bands: make([]ContextBand, len(ContextBands)), Start: []StartContext{}}
	for i, lo := range ContextBands {
		out.Bands[i].Min = lo
		if i+1 < len(ContextBands) {
			out.Bands[i].Max = ContextBands[i+1]
		}
	}

	span := q.Filter
	span.From = previous(q.Filter).From
	sc := scope{Filter: span}
	w, args := where(sc, requestFilter, successful)
	per := make([][]int64, n)
	var cur, prev []int64
	ttfts := make([][]int64, len(ContextBands))
	// The sessions of the period's requests are the candidates for Start: a
	// first request that counts there is one of these requests.
	var sessions []string
	seen := map[string]bool{}
	err = s.each(ctx, `SELECT r.ts, r.input_tokens + r.cache_read_tokens + r.cache_write_tokens, COALESCE(r.cost_usd, 0),
			CASE WHEN r.ts >= ? THEN r.session_id ELSE '' END, r.ttft_ms
		FROM requests r`+sessionJoin(sc, "", "r")+w, append([]any{q.From}, args...), func(scan func(...any) error) error {
		var ts, size int64
		var cost float64
		var sid string
		var ttft sql.NullInt64
		if err := scan(&ts, &size, &cost, &sid, &ttft); err != nil {
			return err
		}
		if ts < q.From {
			prev = append(prev, size)
			return nil
		}
		if !seen[sid] {
			seen[sid] = true
			sessions = append(sessions, sid)
		}
		cur = append(cur, size)
		i := bucketIndex(bs, ts)
		per[i] = append(per[i], size)
		band := bandOf(size)
		b := &out.Bands[band]
		b.Requests++
		b.CostUSD += cost
		if ttft.Valid {
			ttfts[band] = append(ttfts[band], ttft.Int64)
		}
		return nil
	})
	if err != nil {
		return ContextStats{}, err
	}
	for i, xs := range per {
		out.P50[i], out.P90[i] = p50p90(xs)
	}
	// Whether a larger context makes the first token slower (§16.16).
	for i, xs := range ttfts {
		out.Bands[i].TTFTTimed = int64(len(xs))
		out.Bands[i].TTFTP50MS = median(xs)
	}
	out.Current = ContextTotals{Requests: int64(len(cur))}
	out.Current.P50, out.Current.P90 = p50p90(cur)
	out.Previous = ContextTotals{Requests: int64(len(prev))}
	out.Previous.P50, out.Previous.P90 = p50p90(prev)

	if out.Start, err = s.startContext(ctx, q.Filter, sessions); err != nil {
		return ContextStats{}, err
	}
	return out, nil
}

// bandOf returns the ContextBands entry that holds an input side.
func bandOf(size int64) int {
	i := len(ContextBands) - 1
	for i > 0 && size < ContextBands[i] {
		i--
	}
	return i
}

// startContext returns, by agent, the median input side of the first request
// of the top-level sessions whose first request (over their whole history)
// falls in f. The candidates are the sessions with a request in f that passes
// the filters, so agent and project already hold for them; model and origin
// are checked on that first request.
func (s *Store) startContext(ctx context.Context, f Filter, candidates []string) ([]StartContext, error) {
	sizes := map[string][]int64{}
	for len(candidates) > 0 {
		chunk := candidates[:min(len(candidates), maxIn)]
		candidates = candidates[len(chunk):]
		err := s.each(ctx, `SELECT s.agent, f.ts, f.model, f.origin, f.input_tokens + f.cache_read_tokens + f.cache_write_tokens
			FROM sessions s JOIN requests f ON f.id = (SELECT r.id FROM requests r
				WHERE r.session_id = s.id AND `+successful+` ORDER BY r.ts, r.id LIMIT 1)
			WHERE s.parent_id IS NULL AND s.id IN (`+placeholders(len(chunk))+`)`, anys(chunk),
			func(scan func(...any) error) error {
				var agent, mdl, origin string
				var ts, size int64
				if err := scan(&agent, &ts, &mdl, &origin, &size); err != nil {
					return err
				}
				if ts < f.From || ts >= f.To || (f.Model != "" && mdl != f.Model) || (f.Origin != "" && origin != f.Origin) {
					return nil
				}
				sizes[agent] = append(sizes[agent], size)
				return nil
			})
		if err != nil {
			return nil, err
		}
	}
	out := make([]StartContext, 0, len(sizes))
	for agent, xs := range sizes {
		out = append(out, StartContext{Agent: agent, Sessions: int64(len(xs)), P50: *median(xs)})
	}
	slices.SortFunc(out, func(a, b StartContext) int { return cmp.Compare(a.Agent, b.Agent) })
	return out, nil
}

// -------------------------------------------------------------- ModelStats

// ModelStats returns the successful model requests in [from, to) by agent,
// model and effort, ordered by cost, then requests, model and effort.
func (s *Store) ModelStats(ctx context.Context, f Filter) ([]ModelEffortRow, error) {
	if err := statsRange(f); err != nil {
		return nil, err
	}
	sc := scope{Filter: f}
	w, args := where(sc, requestFilter, successful)
	out := []ModelEffortRow{}
	// The agent is always read, so the sessions join is too.
	err := s.each(ctx, `SELECT s.agent, r.model, COALESCE(r.effort, ''), COUNT(*), SUM(COALESCE(r.cost_usd, 0)),
			SUM(r.cost_usd IS NULL), SUM(r.input_tokens + r.cache_read_tokens + r.cache_write_tokens), SUM(r.output_tokens)
		FROM requests r JOIN sessions s ON s.id = r.session_id`+w+` GROUP BY 1, 2, 3`, args,
		func(scan func(...any) error) error {
			var m ModelEffortRow
			if err := scan(&m.Agent, &m.Model, &m.Effort, &m.Requests, &m.CostUSD, &m.Unpriced, &m.InputSideTokens, &m.OutputTokens); err != nil {
				return err
			}
			out = append(out, m)
			return nil
		})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b ModelEffortRow) int {
		return cmp.Or(cmp.Compare(b.CostUSD, a.CostUSD), cmp.Compare(b.Requests, a.Requests), cmp.Compare(a.Model, b.Model),
			cmp.Compare(a.Effort, b.Effort), cmp.Compare(a.Agent, b.Agent))
	})
	return out, nil
}

// --------------------------------------------------------------- ToolStats

// ToolStats returns the tool calls in [from, to) by agent and tool name,
// ordered by calls, then name.
func (s *Store) ToolStats(ctx context.Context, f Filter) ([]ToolRow, error) {
	if err := statsRange(f); err != nil {
		return nil, err
	}
	type key struct{ agent, name string }
	type acc struct {
		row  ToolRow
		durs []int64
	}
	// A failure loop is the same call (top-level session, name, input hash)
	// failing LoopMinFailures times in the period, as tool_failure_loop
	// counts it. Its failures are added to the row of the agent and tool.
	type failure struct {
		key
		session, hash string
	}
	byKey := map[key]*acc{}
	var failures []failure
	sc := scope{Filter: f}
	w, args := where(sc, toolFilter)
	err := s.each(ctx, `SELECT s.agent, t.name, t.kind, t.ok, t.duration_ms, t.result_chars, t.session_id, COALESCE(t.input_hash, '')
		FROM tool_calls t JOIN sessions s ON s.id = t.session_id`+w, args, func(scan func(...any) error) error {
		var k key
		var kind, session, hash string
		var ok sql.NullBool
		var dur sql.NullInt64
		var chars int64
		if err := scan(&k.agent, &k.name, &kind, &ok, &dur, &chars, &session, &hash); err != nil {
			return err
		}
		a := byKey[k]
		if a == nil {
			a = &acc{row: ToolRow{Agent: k.agent, Name: k.name}}
			byKey[k] = a
		}
		r := &a.row
		r.Kind = max(r.Kind, kind) // MAX(kind), as ErrorGroups reads it
		r.Calls++
		if ok.Valid {
			r.Outcomes++
			if !ok.Bool {
				r.Failures++
				// A call without an input hash cannot be told apart from a
				// different call to the same tool, so it never forms a loop.
				if hash != "" {
					failures = append(failures, failure{k, session, hash})
				}
			}
		}
		if dur.Valid {
			a.durs = append(a.durs, dur.Int64)
		}
		r.ResultChars += chars
		if chars >= LargeResultChars {
			r.LargeResults++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(failures) >= LoopMinFailures {
		roots, err := s.roots(ctx)
		if err != nil {
			return nil, err
		}
		type loopKey struct{ top, name, hash string }
		keys := make([]loopKey, len(failures))
		loops := map[loopKey]int64{}
		for i, fl := range failures {
			keys[i] = loopKey{roots(fl.session), fl.name, fl.hash}
			loops[keys[i]]++
		}
		for i, fl := range failures {
			if loops[keys[i]] >= LoopMinFailures {
				byKey[fl.key].row.LoopFailures++
			}
		}
	}
	out := make([]ToolRow, 0, len(byKey))
	for _, a := range byKey {
		a.row.FailureRate = rate(a.row.Failures, a.row.Outcomes)
		a.row.Timed = int64(len(a.durs))
		a.row.P50MS = median(a.durs)
		out = append(out, a.row)
	}
	slices.SortFunc(out, func(a, b ToolRow) int {
		return cmp.Or(cmp.Compare(b.Calls, a.Calls), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Agent, b.Agent))
	})
	return out, nil
}
