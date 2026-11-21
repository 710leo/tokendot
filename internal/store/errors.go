package store

import (
	"cmp"
	"context"
	"slices"
	"strings"
)

// errorRequest and errorTool select the failed spans with the same
// predicates as Totals.APIErrors and Totals.ToolFailures.
const (
	errorRequest = "r.error_type IS NOT NULL"
	errorTool    = "t.ok = 0"
)

// ErrorGroups counts the failed spans in scope: API errors by error type,
// failed tool calls by tool name. Groups are ordered by count, largest first,
// requests before tools.
func (s *Store) ErrorGroups(ctx context.Context, f Filter) ([]ErrorGroup, error) {
	if err := validRange(f); err != nil {
		return nil, err
	}
	sc := scope{Filter: f}
	var llm, tool []ErrorGroup
	w, args := where(sc, requestFilter, errorRequest)
	err := s.each(ctx, `SELECT r.error_type, COUNT(*) FROM requests r`+sessionJoin(sc, "", "r")+w+` GROUP BY 1`,
		args, func(scan func(...any) error) error {
			g := ErrorGroup{Type: SpanLLM}
			if err := scan(&g.Name, &g.Count); err != nil {
				return err
			}
			g.Key = SpanLLM + ":" + g.Name
			llm = append(llm, g)
			return nil
		})
	if err != nil {
		return nil, err
	}
	w, args = where(sc, toolFilter, errorTool)
	err = s.each(ctx, `SELECT t.name, MAX(t.kind), COUNT(*) FROM tool_calls t`+sessionJoin(sc, "", "t")+w+` GROUP BY 1`,
		args, func(scan func(...any) error) error {
			g := ErrorGroup{Type: SpanTool}
			if err := scan(&g.Name, &g.Kind, &g.Count); err != nil {
				return err
			}
			g.Key = SpanTool + ":" + g.Name
			tool = append(tool, g)
			return nil
		})
	if err != nil {
		return nil, err
	}
	byCount := func(a, b ErrorGroup) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Name, b.Name))
	}
	slices.SortFunc(llm, byCount)
	slices.SortFunc(tool, byCount)
	return append(append([]ErrorGroup{}, llm...), tool...), nil
}

// errorSpanFrom is what follows a failed span's own columns in its query:
// the session's agent and file, the top-level session's title and the
// project, and the FROM clause over table aliased as a.
func errorSpanFrom(table, a string) string {
	return strings.ReplaceAll(`s.agent, {a}.session_id, COALESCE({a}.turn_id, ''),
		COALESCE(NULLIF(ps.title, ''), NULLIF(s.title, ''), ''), COALESCE(p.name, ''),
		s.file_path, f.missing_since IS NOT NULL, {a}.src_off
		FROM `+table+` {a} JOIN sessions s ON s.id = {a}.session_id
		LEFT JOIN sessions ps ON ps.id = s.parent_id
		LEFT JOIN projects p ON p.id = s.project_id
		LEFT JOIN source_files f ON f.path = s.file_path`, "{a}", a)
}

// ErrorSpans lists the failed spans in scope, newest first.
func (s *Store) ErrorSpans(ctx context.Context, q ErrorQuery) (ErrorList, error) {
	if err := validRange(q.Filter); err != nil {
		return ErrorList{}, err
	}
	if q.Limit <= 0 {
		return ErrorList{}, badQuery("limit must be positive")
	}
	typ, name, _ := strings.Cut(q.Key, ":")
	switch {
	case q.Key == "":
	case typ != SpanLLM && typ != SpanTool, name == "":
		return ErrorList{}, badQuery("unknown error group %q", q.Key)
	}
	sc := scope{Filter: q.Filter}
	out := ErrorList{Spans: []ErrorSpan{}}

	// The joins mention s, so the filter's session columns are always there.
	if q.Key == "" || typ == SpanLLM {
		w, args := errorWhere(sc, requestFilter, errorRequest, "r.error_type = ?", name)
		if err := s.collectErrors(ctx, &out, q.Limit, `SELECT r.id, '', r.model, r.error_type, COALESCE(r.error_status, 0), r.ts, `+
			errorSpanFrom("requests", "r")+w, SpanLLM, args); err != nil {
			return ErrorList{}, err
		}
	}
	if q.Key == "" || typ == SpanTool {
		w, args := errorWhere(sc, toolFilter, errorTool, "t.name = ?", name)
		if err := s.collectErrors(ctx, &out, q.Limit, `SELECT t.id, t.kind, t.name, '', 0, t.ts, `+
			errorSpanFrom("tool_calls", "t")+w, SpanTool, args); err != nil {
			return ErrorList{}, err
		}
	}
	slices.SortStableFunc(out.Spans, func(a, b ErrorSpan) int { return cmp.Or(cmp.Compare(b.TS, a.TS), cmp.Compare(a.ID, b.ID)) })
	if len(out.Spans) > q.Limit {
		out.Spans = out.Spans[:q.Limit]
	}
	return out, nil
}

// errorWhere is the WHERE clause of the failed spans of one source. With a
// name it also keeps only that group; where puts the extra conditions first,
// so the name's argument leads.
func errorWhere(sc scope, c cols, failed, byName, name string) (string, []any) {
	if name == "" {
		return where(sc, c, failed)
	}
	w, args := where(sc, c, byName, failed)
	return w, append([]any{name}, args...)
}

// collectErrors adds the newest limit spans of query q to out and their count
// to out.Total.
func (s *Store) collectErrors(ctx context.Context, out *ErrorList, limit int, q, typ string, args []any) error {
	var n int64
	if err := s.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM (`+q+`)`, args...).Scan(&n); err != nil {
		return err
	}
	out.Total += n
	return s.each(ctx, q+` ORDER BY 6 DESC LIMIT ?`, append(args, limit), func(scan func(...any) error) error {
		e := ErrorSpan{Type: typ}
		if err := scan(&e.ID, &e.Kind, &e.Name, &e.ErrorType, &e.ErrorStatus, &e.TS, &e.Agent, &e.SessionID,
			&e.TurnID, &e.SessionTitle, &e.ProjectName, &e.Path, &e.Missing, &e.SrcOff); err != nil {
			return err
		}
		e.Missing = e.Missing || e.Path == ""
		out.Spans = append(out.Spans, e)
		return nil
	})
}

// ErrorStats returns the failed spans of [from, to) by ErrorGroup key over
// time, with the API error rate and the tool failure rate; the totals also
// cover the period before it. §16.11.
//
// The rows are summed here rather than grouped in SQL: SQLite sorts every row
// to group them, which costs more than reading them.
func (s *Store) ErrorStats(ctx context.Context, q StatsQuery) (ErrorStats, error) {
	bs, err := statsBuckets(q)
	if err != nil {
		return ErrorStats{}, err
	}
	n := len(bs)
	out := ErrorStats{Buckets: bs, Series: []ErrorSeries{}, APIErrorRate: make([]*float64, n), ToolFailureRate: make([]*float64, n)}
	span := q.Filter
	span.From = previous(q.Filter).From
	sc := scope{Filter: span}

	groups := map[string]*ErrorSeries{}
	group := func(typ, name string) *ErrorSeries {
		k := typ + ":" + name
		g := groups[k]
		if g == nil {
			g = &ErrorSeries{Key: k, Type: typ, Name: name, Values: make([]int64, n)}
			groups[k] = g
		}
		return g
	}
	apiRequests, apiErrors := make([]int64, n), make([]int64, n)
	toolCalls, toolFailures := make([]int64, n), make([]int64, n)
	var curAPIErrors, prevAPIErrors int64

	// The failed requests of every kind, as ErrorGroups selects them, and the
	// model requests the API error rate counts: those of agents that record
	// API errors. A request carries its session's agent, so telling the
	// agents apart needs no join.
	w, args := where(sc, requestFilter, "(r.kind = 'message' OR "+errorRequest+")")
	err = s.each(ctx, `SELECT r.ts, COALESCE(r.error_type, ''), r.kind = 'message', r.agent FROM requests r`+
		sessionJoin(sc, "", "r")+w, args, func(scan func(...any) error) error {
		var ts int64
		var errType, agent string
		var message bool
		if err := scan(&ts, &errType, &message, &agent); err != nil {
			return err
		}
		cur := ts >= q.From
		i := 0
		if cur {
			i = bucketIndex(bs, ts)
			if errType != "" {
				group(SpanLLM, errType).Values[i]++
			}
		}
		if !message || noAPIErrors(agent) {
			return nil
		}
		t, failed := &out.Previous, &prevAPIErrors
		if cur {
			t, failed = &out.Current, &curAPIErrors
			apiRequests[i]++
		}
		t.APIRequests++
		if errType != "" {
			*failed++
			if cur {
				apiErrors[i]++
			}
		}
		return nil
	})
	if err != nil {
		return ErrorStats{}, err
	}

	w, args = where(sc, toolFilter, "t.ok IS NOT NULL")
	err = s.each(ctx, `SELECT t.ts, t.name, t.kind, t.ok FROM tool_calls t`+sessionJoin(sc, "", "t")+w, args,
		func(scan func(...any) error) error {
			var ts int64
			var name, kind string
			var ok bool
			if err := scan(&ts, &name, &kind, &ok); err != nil {
				return err
			}
			t := &out.Previous
			if ts >= q.From {
				t = &out.Current
				i := bucketIndex(bs, ts)
				toolCalls[i]++
				if !ok {
					toolFailures[i]++
					g := group(SpanTool, name)
					g.Values[i]++
					g.Kind = max(g.Kind, kind) // MAX(kind) of the failed calls, as ErrorGroups reads it
				}
			}
			t.ToolCalls++
			if !ok {
				t.ToolFailures++
			}
			return nil
		})
	if err != nil {
		return ErrorStats{}, err
	}

	records := !noAPIErrors(q.Agent)
	for i := range n {
		if records {
			out.APIErrorRate[i] = rate(apiErrors[i], apiRequests[i])
		}
		out.ToolFailureRate[i] = rate(toolFailures[i], toolCalls[i])
	}
	for _, p := range []struct {
		t      *ErrorTotals
		failed int64
	}{{&out.Current, curAPIErrors}, {&out.Previous, prevAPIErrors}} {
		if records {
			failed := p.failed
			p.t.APIErrors = &failed
			p.t.APIErrorRate = rate(failed, p.t.APIRequests)
		}
		p.t.ToolFailureRate = rate(p.t.ToolFailures, p.t.ToolCalls)
	}

	// The groups as Series orders them: largest total first, the ones beyond
	// MaxSeries summed into "other".
	list := make([]*ErrorSeries, 0, len(groups))
	for _, g := range groups {
		for _, v := range g.Values {
			g.Total += v
		}
		list = append(list, g)
	}
	slices.SortFunc(list, func(a, b *ErrorSeries) int { return cmp.Or(cmp.Compare(b.Total, a.Total), cmp.Compare(a.Key, b.Key)) })
	if len(list) > MaxSeries {
		other := &ErrorSeries{Key: "other", Name: "other", Values: make([]int64, n)}
		for _, g := range list[MaxSeries:] {
			out.Other = append(out.Other, g.Name)
			for i, v := range g.Values {
				other.Values[i] += v
			}
			other.Total += g.Total
		}
		list = append(list[:MaxSeries], other)
	}
	for _, g := range list {
		out.Series = append(out.Series, *g)
	}
	return out, nil
}
