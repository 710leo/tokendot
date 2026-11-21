package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

func TestErrorGroupsAddUpToTotals(t *testing.T) {
	ctx := context.Background()
	s, _ := loadedDataset(t)
	ranges := [][2]int64{
		{0, 0},
		{genStart + 72*hourMS + 17*minute, genStart + 120*hourMS - 3*minute},
	}
	for _, f := range testFilters(t, s) {
		for _, r := range ranges {
			f := withRange(f, r[0], r[1])
			sum, err := s.Summary(ctx, f)
			if err != nil {
				t.Fatal(err)
			}
			groups, err := s.ErrorGroups(ctx, f)
			if err != nil {
				t.Fatal(err)
			}
			var llm, tool int64
			for i, g := range groups {
				if g.Count <= 0 || g.Key != g.Type+":"+g.Name {
					t.Errorf("%+v: bad group %+v", f, g)
				}
				if i > 0 && groups[i-1].Type == g.Type && groups[i-1].Count < g.Count {
					t.Errorf("%+v: groups not ordered by count: %+v", f, groups)
				}
				switch g.Type {
				case SpanLLM:
					if tool > 0 {
						t.Errorf("%+v: request group after a tool group", f)
					}
					llm += g.Count
				case SpanTool:
					if g.Kind == "" {
						t.Errorf("%+v: tool group without a kind: %+v", f, g)
					}
					tool += g.Count
				}
			}
			var apiErrors int64
			if sum.Current.APIErrors != nil {
				apiErrors = *sum.Current.APIErrors
			}
			if llm != apiErrors || tool != sum.Current.ToolFailures {
				t.Errorf("%+v: groups add up to %d API errors and %d tool failures, totals say %d and %d",
					f, llm, tool, apiErrors, sum.Current.ToolFailures)
			}

			// Each group's list has as many spans as the group counts.
			all, err := s.ErrorSpans(ctx, ErrorQuery{Filter: f, Limit: 1 << 20})
			if err != nil {
				t.Fatal(err)
			}
			if all.Total != llm+tool || int64(len(all.Spans)) != all.Total {
				t.Errorf("%+v: all spans: total %d, %d listed, want %d", f, all.Total, len(all.Spans), llm+tool)
			}
			for i := 1; i < len(all.Spans); i++ {
				if all.Spans[i-1].TS < all.Spans[i].TS {
					t.Fatalf("%+v: spans not newest first", f)
				}
			}
			for _, g := range groups {
				l, err := s.ErrorSpans(ctx, ErrorQuery{Filter: f, Key: g.Key, Limit: 3})
				if err != nil {
					t.Fatal(err)
				}
				if l.Total != g.Count || len(l.Spans) != int(min(g.Count, 3)) {
					t.Errorf("%+v %s: total %d with %d spans, want %d", f, g.Key, l.Total, len(l.Spans), g.Count)
				}
				for _, sp := range l.Spans {
					name := sp.Name
					if sp.Type == SpanLLM {
						name = sp.ErrorType
					}
					if sp.Type != g.Type || name != g.Name || sp.SessionID == "" || sp.Agent == "" || sp.Path == "" {
						t.Errorf("%s: span %+v", g.Key, sp)
					}
				}
			}
		}
	}
}

func TestErrorSpansRejectsBadQueries(t *testing.T) {
	s, _ := loadedDataset(t)
	for _, q := range []ErrorQuery{
		{Limit: 0},
		{Limit: 5, Key: "llm"},
		{Limit: 5, Key: "llm:"},
		{Limit: 5, Key: "turn:x"},
		{Limit: 5, Filter: Filter{From: 10, To: 5}},
	} {
		if _, err := s.ErrorSpans(context.Background(), q); !errors.Is(err, ErrBadQuery) {
			t.Errorf("%+v: err = %v, want ErrBadQuery", q, err)
		}
	}
	if _, err := s.ErrorGroups(context.Background(), Filter{From: 10, To: 5}); !errors.Is(err, ErrBadQuery) {
		t.Errorf("ErrorGroups bad range: err = %v", err)
	}
}

// TestErrorStatsMatchesErrorGroups checks that the series hold the groups of
// ErrorGroups for the same filter, the largest MaxSeries of them by name and
// the rest folded into "other", and that the rates count what Heads and the
// oracle count.
func TestErrorStatsMatchesErrorGroups(t *testing.T) {
	ctx := context.Background()
	s, d := loadedDataset(t)
	for _, f := range testFilters(t, s) {
		for _, r := range [][2]int64{{genStart + 4*day, genEnd}, {genStart + 72*hourMS + 17*minute, genStart + 120*hourMS - 3*minute}} {
			f := withRange(f, r[0], r[1])
			got, err := s.ErrorStats(ctx, StatsQuery{Filter: f, Bucket: BucketHour})
			if err != nil {
				t.Fatal(err)
			}
			groups, err := s.ErrorGroups(ctx, f)
			if err != nil {
				t.Fatal(err)
			}
			slices.SortFunc(groups, func(a, b ErrorGroup) int { return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Key, b.Key)) })
			keep, rest := groups, []ErrorGroup(nil)
			if len(groups) > MaxSeries {
				keep, rest = groups[:MaxSeries], groups[MaxSeries:]
			}
			if want := len(keep) + min(len(rest), 1); len(got.Series) != want {
				t.Fatalf("%+v: %d series, want %d: %+v", f, len(got.Series), want, got.Series)
			}
			for i, g := range keep {
				sr := got.Series[i]
				if sr.Key != g.Key || sr.Type != g.Type || sr.Kind != g.Kind || sr.Name != g.Name || sr.Total != g.Count {
					t.Errorf("%+v: series %d = %+v, want group %+v", f, i, sr, g)
				}
			}
			var restTotal int64
			var restNames []string
			for _, g := range rest {
				restTotal += g.Count
				restNames = append(restNames, g.Name)
			}
			if len(rest) > 0 {
				o := got.Series[len(got.Series)-1]
				if o.Key != "other" || o.Name != "other" || o.Type != "" || o.Kind != "" || o.Total != restTotal || !slices.Equal(got.Other, restNames) {
					t.Errorf("%+v: other = %+v names %v, want total %d names %v", f, o, got.Other, restTotal, restNames)
				}
			} else if got.Other != nil {
				t.Errorf("%+v: other names without an other series: %v", f, got.Other)
			}
			for _, sr := range got.Series {
				var sum int64
				for _, v := range sr.Values {
					sum += v
				}
				if len(sr.Values) != len(got.Buckets) || sum != sr.Total {
					t.Errorf("%+v: %s has %d values adding up to %d, total %d", f, sr.Key, len(sr.Values), sum, sr.Total)
				}
			}

			h, err := s.Heads(ctx, f)
			if err != nil {
				t.Fatal(err)
			}
			if got.Current.ToolCalls != h.Current.ToolCalls || got.Current.ToolFailures != h.Current.ToolFailures ||
				!nearPtr(got.Current.ToolFailureRate, h.Current.ToolFailureRate) || got.Previous.ToolCalls != h.Previous.ToolCalls ||
				got.Previous.ToolFailures != h.Previous.ToolFailures {
				t.Errorf("%+v: tool totals %+v / %+v, heads %+v / %+v", f, got.Current, got.Previous, h.Current, h.Previous)
			}
			var apiReqs, apiErrs int64
			for _, rq := range d.reqs {
				if rq.Kind == model.KindMessage && rq.Agent != model.AgentCodex && d.keep(f, rq.SessionID, rq.TS, rq.Model, rq.Origin) {
					apiReqs++
					if rq.ErrorType != "" {
						apiErrs++
					}
				}
			}
			if f.Agent == model.AgentCodex {
				if got.Current.APIErrors != nil || got.Current.APIErrorRate != nil || slices.ContainsFunc(got.APIErrorRate, func(p *float64) bool { return p != nil }) {
					t.Errorf("%+v: API errors for Codex: %+v", f, got.Current)
				}
			} else if got.Current.APIRequests != apiReqs || got.Current.APIErrors == nil || *got.Current.APIErrors != apiErrs ||
				!nearPtr(got.Current.APIErrorRate, rate(apiErrs, apiReqs)) {
				t.Errorf("%+v: API totals %+v, want %d of %d", f, got.Current, apiErrs, apiReqs)
			}
		}
	}
}

func TestErrorStatsRatesAndOther(t *testing.T) {
	ctx := context.Background()
	s := statsStore(t)
	from := base + day
	b := Batch{Projects: statsProjects, Sessions: []model.Session{
		sess("claude-code:a", "", "/w/a", "/a.jsonl", from-day, from),
		sess("codex:c", "", "/w/b", "/c.jsonl", from, from),
	}}
	n := 0
	req := func(sid string, ts int64, errType string, kind model.RequestKind) {
		n++
		r := rq(fmt.Sprintf("r%d", n), sid, ts, "m1", 10, 10, 0, 0)
		if errType != "" {
			r = model.Request{ID: r.ID, SessionID: sid, Agent: agentOf(sid), TS: ts, Model: "m1", Origin: model.OriginHuman,
				Kind: model.KindMessage, ErrorType: errType}
		}
		r.Kind = kind
		b.Requests = append(b.Requests, r)
	}
	call := func(name, kind string, ts int64, ok *bool) {
		n++
		b.ToolCalls = append(b.ToolCalls, model.ToolCall{ID: fmt.Sprintf("c%d", n), SessionID: "claude-code:a", TS: ts, Name: name,
			Kind: kind, Origin: model.OriginHuman, OK: ok, SrcOff: 1})
	}
	h0, h1 := from+10*minute, from+hourMS+10*minute
	// Hour 0: 20 Claude Code requests, 2 rate limited: 10%. Codex's 30
	// requests would dilute it to 4%. A failed advisor call is an error of
	// its own group, but not a model request.
	for range 18 {
		req("claude-code:a", h0, "", model.KindMessage)
	}
	req("claude-code:a", h0, model.ErrRateLimit, model.KindMessage)
	req("claude-code:a", h0, model.ErrRateLimit, model.KindMessage)
	for range 30 {
		req("codex:c", h0, "", model.KindMessage)
	}
	req("claude-code:a", h0, model.ErrServerError, model.KindAdvisor)
	// Hour 1: 6 requests are too few for a rate.
	for range 5 {
		req("claude-code:a", h1, "", model.KindMessage)
	}
	req("claude-code:a", h1, model.ErrOther, model.KindMessage)
	// The period before: one failed request.
	req("claude-code:a", from-hourMS, model.ErrOther, model.KindMessage)
	// Tool failures: T01 fails 12 times, T02 11 times, down to T10 3 times.
	for i := range 10 {
		for range 12 - i {
			call(fmt.Sprintf("T%02d", i+1), []string{model.ToolExec, model.ToolRead}[i%2], h0, bptr(false))
		}
	}
	for range 25 {
		call("T01", model.ToolExec, h1, bptr(true))
	}
	call("T01", model.ToolExec, h1, nil) // outcome unknown: in no rate
	applyOK(t, s, b)

	q := StatsQuery{Filter: Filter{From: from, To: from + 2*hourMS}, Bucket: BucketHour}
	got, err := s.ErrorStats(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, sr := range got.Series {
		keys = append(keys, sr.Key)
	}
	wantKeys := []string{"tool:T01", "tool:T02", "tool:T03", "tool:T04", "tool:T05", "tool:T06", "tool:T07", "tool:T08", "other"}
	if !slices.Equal(keys, wantKeys) {
		t.Fatalf("keys = %v, want %v", keys, wantKeys)
	}
	if t02 := got.Series[1]; t02.Type != SpanTool || t02.Kind != model.ToolRead || t02.Name != "T02" || t02.Total != 11 ||
		!slices.Equal(t02.Values, []int64{11, 0}) {
		t.Errorf("T02 = %+v", t02)
	}
	// Ties on the total keep key order: llm:other before llm:server_error.
	if o := got.Series[8]; o.Total != 4+3+2+1+1 || !slices.Equal(o.Values, []int64{10, 1}) ||
		!slices.Equal(got.Other, []string{"T09", "T10", model.ErrRateLimit, model.ErrOther, model.ErrServerError}) {
		t.Errorf("other = %+v names %v", o, got.Other)
	}
	if fmtF(got.APIErrorRate[0]) != "10" || got.APIErrorRate[1] != nil {
		t.Errorf("API error rate = %s %s, want 10 nil", fmtF(got.APIErrorRate[0]), fmtF(got.APIErrorRate[1]))
	}
	if fmtF(got.ToolFailureRate[0]) != "100" || fmtF(got.ToolFailureRate[1]) != "0" {
		t.Errorf("tool failure rate = %s %s", fmtF(got.ToolFailureRate[0]), fmtF(got.ToolFailureRate[1]))
	}
	cur := got.Current
	if cur.APIRequests != 26 || fmtI(cur.APIErrors) != "3" || fmtF(cur.APIErrorRate) != fmt.Sprint(3.0*100/26) ||
		cur.ToolCalls != 75+25 || cur.ToolFailures != 75 || fmtF(cur.ToolFailureRate) != "75" {
		t.Errorf("current = %+v errors %s rate %s", cur, fmtI(cur.APIErrors), fmtF(cur.APIErrorRate))
	}
	if prev := got.Previous; prev.APIRequests != 1 || fmtI(prev.APIErrors) != "1" || prev.APIErrorRate != nil || prev.ToolCalls != 0 {
		t.Errorf("previous = %+v", prev)
	}

	// Only Codex in scope: no API error numbers at all.
	q.Agent = model.AgentCodex
	if got, err = s.ErrorStats(ctx, q); err != nil {
		t.Fatal(err)
	}
	if got.Current.APIErrors != nil || got.Current.APIErrorRate != nil || got.Previous.APIErrors != nil ||
		got.APIErrorRate[0] != nil || got.APIErrorRate[1] != nil || len(got.Series) != 0 || got.Series == nil {
		t.Errorf("codex = %+v", got)
	}
}
