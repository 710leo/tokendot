package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
)

// spanSample is one model request or tool call in scope.
type spanSample struct {
	ts     int64
	typ    string
	kind   string // tool kind
	name   string // model or tool name
	dur    sql.NullInt64
	failed bool
	// ttft is the time to first token of a successful request, and gen the
	// speed of its timed generation stretch, in tokens per second.
	ttft sql.NullInt64
	gen  sql.NullFloat64
}

// key returns the group of a sample at the given level, and the kind and
// name that describe the group.
func (sp spanSample) key(by string) (key, kind, name string) {
	switch {
	case by == SpanByName:
		return sp.typ + ":" + sp.name, sp.kind, sp.name
	case sp.typ == SpanTool:
		return SpanTool + ":" + sp.kind, sp.kind, ""
	}
	return SpanLLM, "", ""
}

func validSpanBy(by string) error {
	if by != SpanByType && by != SpanByName {
		return badQuery("unknown span level %q", by)
	}
	return nil
}

// spanSamples returns every model request and tool call in scope. Advisor
// and derived rows are not spans of their own: an advisor call runs inside
// the request that carries it.
func (s *Store) spanSamples(ctx context.Context, sc scope) ([]spanSample, error) {
	var out []spanSample
	// The generation speed comes from the stretch of output whose tokens and
	// timing the adapter knows (§16.17). It decides whether the stretch is
	// long enough to measure, so every stretch with a duration counts here.
	w, args := where(sc, requestFilter, "r.kind = 'message'")
	err := s.each(ctx, `SELECT r.ts, r.model, r.duration_ms, r.error_type IS NOT NULL,
			CASE WHEN r.error_type IS NULL THEN r.ttft_ms END,
			CASE WHEN r.error_type IS NULL AND r.gen_tokens IS NOT NULL AND r.gen_ms > 0
				THEN r.gen_tokens * 1000.0 / r.gen_ms END
		FROM requests r`+sessionJoin(sc, "", "r")+w, args,
		func(scan func(...any) error) error {
			sp := spanSample{typ: SpanLLM}
			if err := scan(&sp.ts, &sp.name, &sp.dur, &sp.failed, &sp.ttft, &sp.gen); err != nil {
				return err
			}
			out = append(out, sp)
			return nil
		})
	if err != nil {
		return nil, err
	}
	w, args = where(sc, toolFilter)
	err = s.each(ctx, `SELECT t.ts, t.kind, t.name, t.duration_ms, t.ok IS 0
		FROM tool_calls t`+sessionJoin(sc, "", "t")+w, args, func(scan func(...any) error) error {
		sp := spanSample{typ: SpanTool}
		if err := scan(&sp.ts, &sp.kind, &sp.name, &sp.dur, &sp.failed); err != nil {
			return err
		}
		out = append(out, sp)
		return nil
	})
	return out, err
}

// medianFloat is the median of xs, which it sorts; an even count averages
// the middle two. Nil when xs is empty.
func medianFloat(xs []float64) *float64 {
	if len(xs) == 0 {
		return nil
	}
	slices.Sort(xs)
	n := len(xs)
	m := xs[n/2]
	if n%2 == 0 {
		m = (xs[n/2-1] + xs[n/2]) / 2
	}
	return &m
}

// percentile is the nearest-rank percentile of sorted, which must not be empty.
func percentile(sorted []int64, p int) int64 {
	i := (len(sorted)*p + 99) / 100
	return sorted[max(i, 1)-1]
}

// stat is one statistic of xs, which it sorts; nil when xs is empty.
func stat(xs []int64, name string) *int64 {
	if len(xs) == 0 {
		return nil
	}
	if name == StatP50 {
		return median(xs)
	}
	slices.Sort(xs)
	p := 99
	if name == StatP90 {
		p = 90
	}
	v := percentile(xs, p)
	return &v
}

// fill sets the duration statistics of row from durs, which it sorts.
func (row *SpanRow) fill(durs []int64) {
	row.Timed = int64(len(durs))
	if len(durs) == 0 {
		return
	}
	row.P50MS = median(durs) // sorts
	p90, p99, top := percentile(durs, 90), percentile(durs, 99), durs[len(durs)-1]
	row.P90MS, row.P99MS, row.MaxMS = &p90, &p99, &top
	for _, d := range durs {
		row.TotalMS += d
	}
}

// Spans returns the latency of every span group in scope, and of the turns.
func (s *Store) Spans(ctx context.Context, q SpanQuery) (SpanStats, error) {
	if err := validSpanBy(q.By); err != nil {
		return SpanStats{}, err
	}
	if err := validRange(q.Filter); err != nil {
		return SpanStats{}, err
	}
	sc := scope{Filter: q.Filter}
	samples, err := s.spanSamples(ctx, sc)
	if err != nil {
		return SpanStats{}, err
	}
	rows := map[string]*SpanRow{}
	durs := map[string][]int64{}
	ttfts := map[string][]int64{}
	gens := map[string][]float64{}
	for _, sp := range samples {
		k, kind, name := sp.key(q.By)
		row := rows[k]
		if row == nil {
			row = &SpanRow{Key: k, Type: sp.typ, Kind: kind, Name: name}
			rows[k] = row
		}
		row.Count++
		if sp.failed {
			row.Failures++
		}
		if sp.dur.Valid {
			durs[k] = append(durs[k], sp.dur.Int64)
		}
		if sp.ttft.Valid {
			ttfts[k] = append(ttfts[k], sp.ttft.Int64)
		}
		if sp.gen.Valid {
			gens[k] = append(gens[k], sp.gen.Float64)
		}
	}
	out := SpanStats{Turn: SpanRow{Key: SpanTurn, Type: SpanTurn}, Spans: make([]SpanRow, 0, len(rows))}
	for k, row := range rows {
		row.fill(durs[k])
		// Only request samples carry these, so tool rows keep 0 and nil.
		row.TTFTTimed = int64(len(ttfts[k]))
		row.TTFTP50MS = median(ttfts[k])
		row.GenTimed = int64(len(gens[k]))
		row.GenTPS = medianFloat(gens[k])
		out.Spans = append(out.Spans, *row)
	}
	slices.SortFunc(out.Spans, func(a, b SpanRow) int {
		if c := cmp.Compare(b.TotalMS, a.TotalMS); c != 0 {
			return c
		}
		return cmp.Compare(a.Key, b.Key)
	})

	turns, err := s.turnSamples(ctx, sc, groupExprs[""])
	if err != nil {
		return SpanStats{}, err
	}
	td := make([]int64, len(turns))
	for i, t := range turns {
		td[i] = t.duration
	}
	out.Turn.Count = int64(len(turns))
	out.Turn.fill(td)
	return out, nil
}

// SpanSeries returns one latency statistic over time, one line per span group.
func (s *Store) SpanSeries(ctx context.Context, q SpanSeriesQuery) (Series, error) {
	if err := validSpanBy(q.By); err != nil {
		return Series{}, err
	}
	switch q.Stat {
	case StatP50, StatP90, StatP99:
	default:
		return Series{}, badQuery("unknown statistic %q", q.Stat)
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
	samples, err := s.spanSamples(ctx, scope{Filter: q.Filter})
	if err != nil {
		return Series{}, err
	}
	type group struct {
		key, name string
		total     int64
		per       [][]int64 // durations per bucket
	}
	byKey := map[string]*group{}
	for _, sp := range samples {
		if !sp.dur.Valid {
			continue
		}
		k, _, name := sp.key(q.By)
		gr := byKey[k]
		if gr == nil {
			gr = &group{key: k, name: name, per: make([][]int64, len(bs))}
			byKey[k] = gr
		}
		i := bucketIndex(bs, sp.ts)
		gr.per[i] = append(gr.per[i], sp.dur.Int64)
		gr.total += sp.dur.Int64
	}
	groups := make([]*group, 0, len(byKey))
	for _, gr := range byKey {
		groups = append(groups, gr)
	}
	slices.SortFunc(groups, func(a, b *group) int {
		if c := cmp.Compare(b.total, a.total); c != 0 {
			return c
		}
		return cmp.Compare(a.key, b.key)
	})
	out := Series{Buckets: bs, Unit: "ms", Series: []SeriesItem{}}
	for i, gr := range groups {
		if i >= MaxSeries {
			out.Other = append(out.Other, gr.key)
			continue
		}
		item := SeriesItem{Key: gr.key, Name: gr.name, Values: make([]*float64, len(bs))}
		for j, xs := range gr.per {
			if v := stat(xs, q.Stat); v != nil {
				f := float64(*v)
				item.Values[j] = &f
			}
		}
		out.Series = append(out.Series, item)
	}
	return out, nil
}

// TurnSpans lists the model requests and tool calls of one turn in the order
// they started. An unknown turn has no spans.
func (s *Store) TurnSpans(ctx context.Context, turnID string) ([]Span, error) {
	out := []Span{}
	// Requests and tool calls are indexed by session, not by turn.
	var sid string
	err := s.r.QueryRowContext(ctx, "SELECT session_id FROM turns WHERE id = ?", turnID).Scan(&sid)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	args := []any{sid, turnID}
	err = s.each(ctx, `SELECT id, model, COALESCE(started_at, ts), duration_ms, ttft_ms, COALESCE(error_type, ''),
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_usd
		FROM requests WHERE session_id = ? AND turn_id = ? AND kind = 'message'`, args, func(scan func(...any) error) error {
		sp := Span{Type: SpanLLM, Tokens: &Tokens{}}
		var dur, ttft sql.NullInt64
		var cost sql.NullFloat64
		if err := scan(&sp.ID, &sp.Name, &sp.StartedAt, &dur, &ttft, &sp.ErrorType, &sp.Tokens.Input, &sp.Tokens.Output,
			&sp.Tokens.CacheRead, &sp.Tokens.CacheWrite, &cost); err != nil {
			return err
		}
		if dur.Valid {
			sp.DurationMS = &dur.Int64
		}
		if ttft.Valid {
			sp.TTFTMS = &ttft.Int64
		}
		if cost.Valid {
			sp.CostUSD = &cost.Float64
		}
		ok := sp.ErrorType == ""
		sp.OK = &ok
		out = append(out, sp)
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = s.each(ctx, `SELECT id, kind, name, ts, duration_ms, ok, result_chars FROM tool_calls WHERE session_id = ? AND turn_id = ?`,
		args, func(scan func(...any) error) error {
			sp := Span{Type: SpanTool}
			var dur sql.NullInt64
			var ok sql.NullBool
			if err := scan(&sp.ID, &sp.Kind, &sp.Name, &sp.StartedAt, &dur, &ok, &sp.ResultChars); err != nil {
				return err
			}
			if dur.Valid {
				sp.DurationMS = &dur.Int64
			}
			if ok.Valid {
				sp.OK = &ok.Bool
			}
			out = append(out, sp)
			return nil
		})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b Span) int {
		if c := cmp.Compare(a.StartedAt, b.StartedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out, nil
}

// SessionFiles returns the session file of a top-level session and of each
// of its subagents, the session itself first, with the turns each file holds.
func (s *Store) SessionFiles(ctx context.Context, id string) ([]SessionFile, error) {
	var out []SessionFile
	idx := map[string]int{}
	err := s.each(ctx, `SELECT s.id, s.agent, s.file_path, f.missing_since IS NOT NULL
		FROM sessions s LEFT JOIN source_files f ON f.path = s.file_path
		WHERE s.id = ?1 OR s.parent_id = ?1 ORDER BY s.id != ?1, s.id`, []any{id}, func(scan func(...any) error) error {
		var f SessionFile
		if err := scan(&f.SessionID, &f.Agent, &f.Path, &f.Missing); err != nil {
			return err
		}
		// Usage recorded without a session file has nothing to read.
		f.Missing = f.Missing || f.Path == ""
		idx[f.SessionID] = len(out)
		out = append(out, f)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(out) == 0 || out[0].SessionID != id {
		return nil, fmt.Errorf("%w: session %s", ErrNotFound, id)
	}
	ids := make([]string, len(out))
	for i, f := range out {
		ids[i] = f.SessionID
	}
	err = s.each(ctx, `SELECT session_id, id FROM turns WHERE session_id IN (`+placeholders(len(ids))+`)
		ORDER BY started_at, id`, anys(ids), func(scan func(...any) error) error {
		var sid, turn string
		if err := scan(&sid, &turn); err != nil {
			return err
		}
		f := &out[idx[sid]]
		f.TurnIDs = append(f.TurnIDs, turn)
		return nil
	})
	return out, err
}

// SpanSource says which session file holds a span: a tool call or a request.
func (s *Store) SpanSource(ctx context.Context, spanID string) (SpanSource, bool, error) {
	for _, q := range []struct{ typ, table string }{{SpanTool, "tool_calls"}, {SpanLLM, "requests"}} {
		src := SpanSource{Type: q.typ}
		err := s.r.QueryRowContext(ctx, `SELECT s.agent, s.file_path, f.missing_since IS NOT NULL
			FROM `+q.table+` x JOIN sessions s ON s.id = x.session_id
			LEFT JOIN source_files f ON f.path = s.file_path WHERE x.id = ?`, spanID).Scan(&src.Agent, &src.Path, &src.Missing)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return SpanSource{}, false, err
		}
		src.Missing = src.Missing || src.Path == ""
		return src, true, nil
	}
	return SpanSource{}, false, nil
}
