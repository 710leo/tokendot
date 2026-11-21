package store

import (
	"context"
	"errors"
	"testing"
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
