package store

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

// The query tests compare the store against this oracle, which recomputes
// every metric from the in-memory records with plain loops.

// genStart is 2026-03-04 00:00 UTC; the eight generated days include the
// US daylight-saving change on 2026-03-08.
var (
	genStart = time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC).UnixMilli()
	genEnd   = genStart + 8*24*hourMS
)

type dataset struct {
	batches  []Batch
	sessions map[string]model.Session
	project  map[string]int64 // session -> project id, filled after apply
	reqs     []model.Request
	turns    []model.Turn
	tools    []model.ToolCall
	events   []model.SessionEvent
}

var genModels = []string{"m0", "m1", "m2", "m3", "m4", "m5", "m6", "m7", "unpriced", "m9"}

// genTools are the tools of the generated calls, as name and kind. There are
// more of them than MaxSeries, so a series by name has groups to leave out.
var genTools = [][2]string{
	{"Bash", model.ToolExec}, {"Read", model.ToolRead}, {"Grep", model.ToolSearch}, {"Glob", model.ToolSearch},
	{"Edit", model.ToolEdit}, {"Write", model.ToolEdit}, {"WebFetch", model.ToolWeb}, {"Agent", model.ToolAgent},
	{"mcp__a__x", model.ToolMCP}, {"mcp__a__y", model.ToolMCP}, {"Skill", model.ToolOther},
}

func genDataset(seed uint64) *dataset {
	rng := rand.New(rand.NewPCG(seed, 1))
	d := &dataset{sessions: map[string]model.Session{}}
	cwds := []string{"/w/a", "/w/b", "/w/c", "/w/none"}
	projects := map[string]ProjectInfo{
		"/w/a": {Root: "/w/a", Name: "alpha", Kind: "repo"},
		"/w/b": {Root: "/w/b", Name: "beta", Kind: "repo"},
		"/w/c": {Root: "/w/c", Name: "gamma", Kind: "dir"},
	}
	n := 0
	id := func(prefix string) string { n++; return fmt.Sprintf("%s%04d", prefix, n) }

	newSession := func(sid, parent, cwd string, start int64) *Batch {
		file := "/f/" + sid + ".jsonl"
		s := sess(sid, parent, cwd, file, start, start)
		b := &Batch{File: FileState{Path: file, Agent: agentOf(sid), SessionID: sid, ParserVersion: 1}, Projects: projects}
		b.Sessions = []model.Session{s}
		return b
	}
	fill := func(b *Batch, codex, sub bool, count int, models []string) {
		s := &b.Sessions[0]
		origin := model.OriginHuman
		if codex && rng.IntN(3) == 0 {
			origin = model.OriginAutomation
		}
		if sub {
			origin = model.OriginSubagent
		}
		var turnIDs []string
		for range 1 + rng.IntN(5) {
			t := model.Turn{ID: id("t"), SessionID: s.ID, Agent: s.Agent, StartedAt: s.StartedAt + rng.Int64N(5*hourMS),
				Model: models[rng.IntN(len(models))], Origin: origin, Ended: model.TurnCompleted, SrcOff: 1}
			if !sub && !codex && rng.IntN(2) == 0 {
				t.Origin = model.OriginAutomation
			}
			switch rng.IntN(10) {
			case 0:
				t.Ended = model.TurnOpen
			case 1:
				t.Ended = model.TurnInterrupted
				t.DurationMS = i64(rng.Int64N(50000))
			case 2: // finished but without a duration: not counted
			default:
				t.DurationMS = i64(1000 + rng.Int64N(120000))
			}
			if codex && t.DurationMS != nil {
				t.TTFTMS = i64(100 + rng.Int64N(3000))
			}
			if rng.IntN(8) == 0 {
				t.Model = ""
			}
			turnIDs = append(turnIDs, t.ID)
			b.Turns = append(b.Turns, t)
		}
		for range count {
			ts := s.StartedAt + rng.Int64N(6*hourMS)
			m := models[rng.IntN(len(models))]
			r := rq(id("r"), s.ID, ts, m, rng.Int64N(500), rng.Int64N(2000), rng.Int64N(50000), rng.Int64N(3000))
			r.CacheWrite1hTokens = r.CacheWriteTokens / 3
			r.Origin = origin
			if !codex && !sub && rng.IntN(3) == 0 {
				r.Origin = model.OriginAutomation
			}
			r.TurnID = turnIDs[rng.IntN(len(turnIDs))]
			if !codex && rng.IntN(10) == 0 {
				r.Kind = model.KindAdvisor
			}
			r.CostUSD = testPricer(r)
			// Durations come from the counter, not from rng, so adding them
			// left the rest of the generated data as it was. One request in
			// seven has none.
			if n%7 != 0 {
				d := int64(300 + n*7919%60000)
				r.StartedAt, r.DurationMS = ts-d, &d
				// Two Claude Code requests in three also know their first
				// token, which can come after the duration.
				if !codex && n%3 != 0 {
					ttft := int64(n * 104729 % 6000)
					r.TTFTMS = &ttft
				}
			}
			if !codex && rng.IntN(20) == 0 {
				r = model.Request{ID: r.ID, SessionID: s.ID, TurnID: r.TurnID, Agent: s.Agent, TS: ts, Model: m, Origin: r.Origin,
					Kind: model.KindMessage, ErrorType: model.ErrServerError, ErrorStatus: 529}
			}
			// Three requests in four, of both agents, have a timed generation
			// stretch, from the counter too; one in eleven took no time and
			// gives no speed. Failed requests and advisor calls keep theirs,
			// which the speed must leave out.
			if n%4 != 0 {
				gen := int64(n * 6151 % 20000)
				if n%11 == 0 {
					gen = 0
				}
				r.GenTokens, r.GenMS = i64(int64(50+n*7907%3000)), &gen
			}
			b.Requests = append(b.Requests, r)
			s.LastAt = max(s.LastAt, ts)
		}
		for range rng.IntN(6) {
			c := model.ToolCall{ID: id("c"), SessionID: s.ID, TurnID: turnIDs[rng.IntN(len(turnIDs))],
				TS: s.StartedAt + rng.Int64N(6*hourMS), Name: "Bash", Kind: model.ToolExec,
				Model: models[rng.IntN(len(models))], Origin: origin, SrcOff: 2}
			switch rng.IntN(3) {
			case 0:
				c.OK = bptr(false)
			case 1:
				c.OK = bptr(true)
			}
			// As with requests: the tool and its duration follow the counter.
			tool := genTools[n%len(genTools)]
			c.Name, c.Kind = tool[0], tool[1]
			if c.OK != nil {
				c.DurationMS = i64(int64(n * 104729 % 20000))
			}
			// So do the changed lines and the commit and pull request flags.
			switch c.Kind {
			case model.ToolEdit:
				if n%3 != 0 {
					c.LinesAdded, c.LinesRemoved = intp(n%50), intp(n%13)
				}
			case model.ToolExec:
				c.GitCommit, c.PRCreate = n%3 == 0, n%7 == 0
				if n%2 == 0 {
					c.LinesAdded = intp(n % 9) // a command that edited files
				}
			}
			b.ToolCalls = append(b.ToolCalls, c)
		}
		for range rng.IntN(3) {
			kind := []string{model.EventInterrupt, model.EventCompaction, model.EventModeChange}[rng.IntN(3)]
			b.Events = append(b.Events, model.SessionEvent{ID: id("e"), SessionID: s.ID,
				TS: s.StartedAt + rng.Int64N(6*hourMS), Kind: kind, Data: "{}", SrcOff: 3})
		}
	}

	sameStart := genStart + 50*hourMS // several sessions share it, to test cursor ties
	for i := range 60 {
		codex := i%4 == 3
		agent := "claude-code:"
		models := genModels
		if codex {
			agent = "codex:"
			models = []string{"gpt-a", "gpt-b"}
		}
		start := genStart + rng.Int64N(7*24*hourMS)
		if i%10 == 5 {
			start = sameStart
		}
		sid := id(agent + "s")
		b := newSession(sid, "", cwds[rng.IntN(len(cwds))], start)
		fill(b, codex, false, 5+rng.IntN(40), models)
		d.batches = append(d.batches, *b)
		if !codex && i%3 == 0 {
			for k := range 1 + rng.IntN(2) {
				cid := sid + "/agent-" + strconv.Itoa(k)
				cb := newSession(cid, sid, cwds[rng.IntN(len(cwds))], start+rng.Int64N(hourMS))
				sub := models
				if i == 0 {
					sub = []string{"subonly"} // a model only a subagent used
				}
				fill(cb, false, true, 3+rng.IntN(10), sub)
				d.batches = append(d.batches, *cb)
			}
		}
	}
	for _, b := range d.batches {
		for _, s := range b.Sessions {
			d.sessions[s.ID] = s
		}
		d.reqs = append(d.reqs, b.Requests...)
		d.turns = append(d.turns, b.Turns...)
		d.tools = append(d.tools, b.ToolCalls...)
		d.events = append(d.events, b.Events...)
	}
	return d
}

func (d *dataset) load(t *testing.T, s *Store) {
	t.Helper()
	// Subagent files before their parents half of the time, as ingest order
	// is arbitrary.
	for i := len(d.batches) - 1; i >= 0; i-- {
		applyOK(t, s, d.batches[i])
	}
	d.project = map[string]int64{}
	rows, err := s.r.Query("SELECT id, COALESCE(project_id, 0) FROM sessions")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var p int64
		if err := rows.Scan(&id, &p); err != nil {
			t.Fatal(err)
		}
		d.project[id] = p
	}
}

func inRange(f Filter, ts int64) bool {
	return (f.From == 0 || ts >= f.From) && (f.To == 0 || ts < f.To)
}

func (d *dataset) keep(f Filter, sid string, ts int64, m string, origin model.Origin) bool {
	s := d.sessions[sid]
	return inRange(f, ts) && (f.Agent == "" || s.Agent == f.Agent) && (f.Model == "" || m == f.Model) &&
		(f.Origin == "" || string(origin) == f.Origin) && (f.ProjectID == 0 || d.project[sid] == f.ProjectID)
}

// groupKey returns the group key of a record. kind is "" for non-requests.
func (d *dataset) groupKey(group, sid, m string, origin model.Origin, kind string) string {
	switch group {
	case GroupModel:
		return m
	case GroupAgent:
		return d.sessions[sid].Agent
	case GroupProject:
		return strconv.FormatInt(d.project[sid], 10)
	case GroupOrigin:
		return string(origin)
	case GroupKind:
		if kind == "" {
			return "message"
		}
		return kind
	}
	return ""
}

func oracleMedian(xs []int64) *int64 {
	if len(xs) == 0 {
		return nil
	}
	ys := slices.Clone(xs)
	slices.Sort(ys)
	var m int64
	if len(ys)%2 == 1 {
		m = ys[len(ys)/2]
	} else {
		m = (ys[len(ys)/2-1] + ys[len(ys)/2]) / 2
	}
	return &m
}

func (d *dataset) totals(f Filter, group string) map[string]*Totals {
	out := map[string]*Totals{}
	get := func(k string) *Totals {
		if out[k] == nil {
			out[k] = &Totals{}
		}
		return out[k]
	}
	apiErr := map[string]int64{}
	for _, r := range d.reqs {
		if !d.keep(f, r.SessionID, r.TS, r.Model, r.Origin) {
			continue
		}
		k := d.groupKey(group, r.SessionID, r.Model, r.Origin, string(r.Kind))
		t := get(k)
		if r.CostUSD != nil {
			t.CostUSD += *r.CostUSD
			if r.Kind == model.KindAdvisor {
				t.AdvisorCostUSD += *r.CostUSD
			}
			if r.Kind == model.KindUnrecorded {
				t.UnrecordedCostUSD += *r.CostUSD
			}
		}
		if r.ErrorType != "" {
			apiErr[k]++
		} else {
			if r.CostUSD == nil {
				t.UnpricedRequests++
			}
			if r.Kind != model.KindUnrecorded {
				t.Requests++
			}
		}
		t.Tokens.Input += r.InputTokens
		t.Tokens.Output += r.OutputTokens
		t.Tokens.CacheRead += r.CacheReadTokens
		t.Tokens.CacheWrite += r.CacheWriteTokens
	}
	for _, c := range d.tools {
		if c.OK != nil && !*c.OK && d.keep(f, c.SessionID, c.TS, c.Model, c.Origin) {
			get(d.groupKey(group, c.SessionID, c.Model, c.Origin, "")).ToolFailures++
		}
	}
	reqDurs := map[string][]int64{}
	for _, r := range d.reqs {
		if r.Kind == model.KindMessage && r.DurationMS != nil && d.keep(f, r.SessionID, r.TS, r.Model, r.Origin) {
			k := d.groupKey(group, r.SessionID, r.Model, r.Origin, string(r.Kind))
			get(k)
			reqDurs[k] = append(reqDurs[k], *r.DurationMS)
		}
	}
	durs, ttfts := map[string][]int64{}, map[string][]int64{}
	for _, tn := range d.turns {
		if tn.Ended == model.TurnOpen || tn.DurationMS == nil || !d.keep(f, tn.SessionID, tn.StartedAt, tn.Model, tn.Origin) {
			continue
		}
		k := d.groupKey(group, tn.SessionID, tn.Model, tn.Origin, "")
		get(k).Turns++
		durs[k] = append(durs[k], *tn.DurationMS)
		if tn.TTFTMS != nil {
			ttfts[k] = append(ttfts[k], *tn.TTFTMS)
		}
	}
	if group == "" {
		get("")
	}
	for k, t := range out {
		t.TurnP50MS, t.TTFTP50MS = oracleMedian(durs[k]), oracleMedian(ttfts[k])
		t.RequestP50MS = oracleMedian(reqDurs[k])
		if f.Agent != "codex" && !(group == GroupAgent && k == "codex") {
			n := apiErr[k]
			t.APIErrors = &n
		}
	}
	return out
}

func eqPtr(a, b *int64) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

func sameTotals(a, b Totals) bool {
	return near(a.CostUSD, b.CostUSD) && near(a.AdvisorCostUSD, b.AdvisorCostUSD) &&
		near(a.UnrecordedCostUSD, b.UnrecordedCostUSD) && a.UnpricedRequests == b.UnpricedRequests &&
		a.Tokens == b.Tokens && a.Requests == b.Requests && eqPtr(a.APIErrors, b.APIErrors) &&
		a.ToolFailures == b.ToolFailures && a.Turns == b.Turns && eqPtr(a.TurnP50MS, b.TurnP50MS) &&
		eqPtr(a.TTFTP50MS, b.TTFTP50MS) && eqPtr(a.RequestP50MS, b.RequestP50MS)
}

func fmtTotals(t Totals) string {
	p := func(x *int64) string {
		if x == nil {
			return "nil"
		}
		return strconv.FormatInt(*x, 10)
	}
	return fmt.Sprintf("{cost %.9f adv %.9f unrec %.9f unpriced %d tok %+v req %d api %s tool %d turns %d p50 %s ttft %s req p50 %s}",
		t.CostUSD, t.AdvisorCostUSD, t.UnrecordedCostUSD, t.UnpricedRequests, t.Tokens, t.Requests, p(t.APIErrors),
		t.ToolFailures, t.Turns, p(t.TurnP50MS), p(t.TTFTP50MS), p(t.RequestP50MS))
}

// oracleBucket is the start of the bucket holding ts, computed per value.
func oracleBucket(ts int64, bucket string, loc *time.Location) int64 {
	switch bucket {
	case Bucket5Min:
		return ts - ts%(5*minute)
	case Bucket15Min:
		return ts - ts%(15*minute)
	case BucketHour:
		return ts - ts%hourMS
	}
	t := time.UnixMilli(ts).In(loc)
	day := t.Day()
	if bucket == BucketWeek {
		day -= (int(t.Weekday()) + 6) % 7
	}
	return time.Date(t.Year(), t.Month(), day, 0, 0, 0, 0, loc).UnixMilli()
}

// series returns the oracle's unfolded values per group and bucket start.
func (d *dataset) series(q SeriesQuery, loc *time.Location) map[string]map[int64]*float64 {
	out := map[string]map[int64]*float64{}
	addV := func(k string, ts int64, v float64) {
		if out[k] == nil {
			out[k] = map[int64]*float64{}
		}
		b := oracleBucket(ts, q.Bucket, loc)
		if out[k][b] == nil {
			out[k][b] = new(float64)
		}
		*out[k][b] += v
	}
	f := q.Filter
	switch q.Measure {
	case MeasureTurnP50, MeasureTTFTP50:
		vals := map[string]map[int64][]int64{}
		for _, tn := range d.turns {
			if tn.Ended == model.TurnOpen || tn.DurationMS == nil || !d.keep(f, tn.SessionID, tn.StartedAt, tn.Model, tn.Origin) {
				continue
			}
			v := tn.DurationMS
			if q.Measure == MeasureTTFTP50 {
				v = tn.TTFTMS
			}
			if v == nil {
				continue
			}
			k := d.groupKey(q.Group, tn.SessionID, tn.Model, tn.Origin, "")
			if vals[k] == nil {
				vals[k] = map[int64][]int64{}
			}
			b := oracleBucket(tn.StartedAt, q.Bucket, loc)
			vals[k][b] = append(vals[k][b], *v)
		}
		for k, m := range vals {
			out[k] = map[int64]*float64{}
			for b, xs := range m {
				f := float64(*oracleMedian(xs))
				out[k][b] = &f
			}
		}
		return out
	}
	if q.Measure != MeasureToolFailures && !(q.Measure == MeasureAPIErrors && f.Agent == "codex") {
		for _, r := range d.reqs {
			if !d.keep(f, r.SessionID, r.TS, r.Model, r.Origin) {
				continue
			}
			k := d.groupKey(q.Group, r.SessionID, r.Model, r.Origin, string(r.Kind))
			var v float64
			switch q.Measure {
			case MeasureCost:
				if r.CostUSD != nil {
					v = *r.CostUSD
				}
			case MeasureTokens:
				v = float64(tokenValue(Tokens{r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens}, q.TokenType))
			case MeasureRequests:
				if r.ErrorType == "" && r.Kind != model.KindUnrecorded {
					v = 1
				}
			case MeasureErrors, MeasureAPIErrors:
				if r.ErrorType != "" {
					v = 1
				}
			}
			addV(k, r.TS, v)
		}
	}
	if q.Measure == MeasureErrors || q.Measure == MeasureToolFailures {
		for _, c := range d.tools {
			if c.OK != nil && !*c.OK && d.keep(f, c.SessionID, c.TS, c.Model, c.Origin) {
				addV(d.groupKey(q.Group, c.SessionID, c.Model, c.Origin, ""), c.TS, 1)
			}
		}
	}
	// Drop groups whose total is zero, as the store does.
	for k, m := range out {
		var total float64
		for _, v := range m {
			total += *v
		}
		if total == 0 {
			delete(out, k)
		}
	}
	return out
}

// checkSeries compares a store series with the oracle, unfolding "other".
func checkSeries(t *testing.T, label string, got Series, want map[string]map[int64]*float64, q SeriesQuery, loc *time.Location) {
	t.Helper()
	bs := got.Buckets
	if len(bs) == 0 {
		t.Fatalf("%s: no buckets", label)
	}
	if bs[0] > q.From || oracleBucket(q.From, q.Bucket, loc) != bs[0] || oracleBucket(q.To-1, q.Bucket, loc) != bs[len(bs)-1] {
		t.Fatalf("%s: buckets %v do not cover [%d, %d)", label, bs, q.From, q.To)
	}
	for i, b := range bs {
		if oracleBucket(b, q.Bucket, loc) != b {
			t.Fatalf("%s: bucket %d (%d) is not a boundary", label, i, b)
		}
		if i > 0 && oracleBucket(b-1, q.Bucket, loc) != bs[i-1] {
			t.Fatalf("%s: gap before bucket %d", label, i)
		}
	}
	median := q.Measure == MeasureTurnP50 || q.Measure == MeasureTTFTP50
	value := func(m map[int64]*float64, b int64) *float64 {
		if v := m[b]; v != nil {
			return v
		}
		if median {
			return nil
		}
		return new(float64)
	}
	seen := map[string]bool{}
	other := map[string]bool{}
	for _, k := range got.Other {
		other[k] = true
	}
	for idx, item := range got.Series {
		if len(item.Values) != len(bs) {
			t.Fatalf("%s: %s has %d values for %d buckets", label, item.Key, len(item.Values), len(bs))
		}
		if item.Key == "other" && len(got.Other) > 0 {
			if idx != len(got.Series)-1 || len(got.Series) != MaxSeries+1 {
				t.Fatalf("%s: other at %d of %d", label, idx, len(got.Series))
			}
			if median {
				continue // median of the merged groups; checked separately
			}
			for i, b := range bs {
				var sum float64
				for k := range other {
					sum += *value(want[k], b)
				}
				if !near(*item.Values[i], sum) {
					t.Fatalf("%s: other[%d] = %v, want %v", label, i, *item.Values[i], sum)
				}
			}
			continue
		}
		seen[item.Key] = true
		w, ok := want[item.Key]
		if !ok {
			t.Fatalf("%s: unexpected group %q", label, item.Key)
		}
		for i, b := range bs {
			g, wv := item.Values[i], value(w, b)
			if (g == nil) != (wv == nil) || (g != nil && !near(*g, *wv)) {
				t.Fatalf("%s: %s[%d] = %v, want %v", label, item.Key, i, deref(g), deref(wv))
			}
		}
	}
	for k := range want {
		if !seen[k] && !other[k] {
			t.Fatalf("%s: group %q missing", label, k)
		}
	}
	if len(want) > MaxSeries && len(got.Other) != len(want)-MaxSeries {
		t.Fatalf("%s: %d groups folded, want %d", label, len(got.Other), len(want)-MaxSeries)
	}
}

func deref(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func sameSeries(a, b Series) bool {
	if !slices.Equal(a.Buckets, b.Buckets) || a.Unit != b.Unit || !slices.Equal(a.Other, b.Other) || len(a.Series) != len(b.Series) {
		return false
	}
	for i := range a.Series {
		x, y := a.Series[i], b.Series[i]
		if x.Key != y.Key || x.Name != y.Name || len(x.Values) != len(y.Values) {
			return false
		}
		for j := range x.Values {
			p, q := x.Values[j], y.Values[j]
			if (p == nil) != (q == nil) || (p != nil && !near(*p, *q)) {
				return false
			}
		}
	}
	return true
}

func loadedDataset(t *testing.T) (*Store, *dataset) {
	t.Helper()
	s := openTest(t)
	s.SetPricer(testPricer)
	d := genDataset(7)
	d.load(t, s)
	if n := countRows(t, s, "SELECT COUNT(*) FROM requests WHERE kind = 'unrecorded'"); n != 0 {
		t.Fatalf("generated data has no reports, yet %d derived rows", n)
	}
	return s, d
}
