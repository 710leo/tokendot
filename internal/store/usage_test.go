package store

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

// sumOf is what the generated requests that match add up to.
func (d *dataset) sumOf(f Filter, match func(r model.Request) bool) (sum UsageSum, tokens Tokens) {
	sessions := map[string]bool{}
	for _, r := range d.reqs {
		if r.ErrorType != "" || !d.keep(f, r.SessionID, r.TS, r.Model, r.Origin) || !match(r) {
			continue
		}
		top, _, _ := strings.Cut(r.SessionID, "/agent-")
		sessions[top] = true
		sum.Requests++
		sum.Tokens += r.InputTokens + r.OutputTokens + r.CacheReadTokens + r.CacheWriteTokens
		tokens.Input += r.InputTokens
		tokens.Output += r.OutputTokens
		tokens.CacheRead += r.CacheReadTokens
		tokens.CacheWrite += r.CacheWriteTokens
		if r.CostUSD == nil {
			sum.UnpricedRequests++
			continue
		}
		if sum.CostUSD == nil {
			sum.CostUSD = new(float64)
		}
		*sum.CostUSD += *r.CostUSD
	}
	sum.Sessions = len(sessions)
	return sum, tokens
}

func sameSum(a, b UsageSum) bool {
	return a.Sessions == b.Sessions && a.Requests == b.Requests && a.Tokens == b.Tokens && a.UnpricedRequests == b.UnpricedRequests &&
		(a.CostUSD == nil) == (b.CostUSD == nil) && near(costOf(a), costOf(b))
}

func TestUsageAgainstOracle(t *testing.T) {
	ctx := context.Background()
	s, d := loadedDataset(t)
	for _, f := range testFilters(t, s) {
		f = withRange(f, genStart+72*hourMS+17*minute, genStart+120*hourMS)
		for _, by := range [][]string{nil, {GroupModel}, {GroupProject, GroupModel}, {GroupAgent, GroupOrigin, GroupKind}} {
			u, err := s.Usage(ctx, UsageQuery{Filter: f, By: by, Bucket: BucketDay, TZ: "Asia/Shanghai"})
			if err != nil {
				t.Fatal(err)
			}
			if want, _ := d.sumOf(f, func(model.Request) bool { return true }); !sameSum(u.Total, want) {
				t.Fatalf("%+v by %v: total %+v, want %+v", f, by, u.Total, want)
			}
			// The page's numbers over the same period must be these.
			if page, err := s.Summary(ctx, f); err != nil || page.Current.Requests != u.Total.Requests || !near(page.Current.CostUSD, costOf(u.Total)) || page.Current.UnpricedRequests != u.Total.UnpricedRequests {
				t.Fatalf("%+v: usage %+v, summary %+v, %v", f, u.Total, page.Current, err)
			}
			var requests int64
			var share float64
			for i, r := range u.Rows {
				want, tokens := d.sumOf(f, func(q model.Request) bool {
					return (r.ProjectID == 0 || d.project[q.SessionID] == r.ProjectID) && (!slices.Contains(by, GroupProject) || r.ProjectID != 0 || d.project[q.SessionID] == 0) &&
						(r.Model == "" || q.Model == r.Model) && (r.Agent == "" || q.Agent == r.Agent) && (r.Origin == "" || string(q.Origin) == r.Origin) && (r.Kind == "" || string(q.Kind) == r.Kind)
				})
				if !sameSum(r.UsageSum, want) || r.TokensByClass != tokens {
					t.Fatalf("%+v by %v: row %+v, want %+v %+v", f, by, r, want, tokens)
				}
				var cost float64
				var n int64
				for b := range u.Buckets {
					cost, n = cost+r.CostUSDByBucket[b], n+r.TokensByBucket[b]
				}
				if !near(cost, costOf(r.UsageSum)) || n != r.Tokens {
					t.Fatalf("%+v by %v: the buckets of %+v add up to %v and %d", f, by, r, cost, n)
				}
				if i > 0 && costOf(u.Rows[i-1].UsageSum) < costOf(r.UsageSum) {
					t.Fatalf("by %v: not the most expensive first", by)
				}
				if slices.Contains(by, GroupProject) && (r.Project == "") != (r.ProjectID == 0) && r.ProjectID != 0 {
					t.Fatalf("no name: %+v", r)
				}
				requests, share = requests+r.Requests, share+r.CostShare
			}
			if requests != u.Total.Requests || u.Groups != len(u.Rows) || costOf(u.Total) > 0 && !near(share, 1) || !sameSum(u.Rest, UsageSum{}) {
				t.Fatalf("%+v by %v: %d requests in %d groups with share %v, rest %+v", f, by, requests, u.Groups, share, u.Rest)
			}
			var origins int64
			for _, o := range u.Origins {
				if o.Project != "" || o.CostUSDByBucket != nil {
					t.Fatalf("origin = %+v", o)
				}
				origins += o.Requests
			}
			if origins != u.Total.Requests {
				t.Fatalf("%d requests by origin, %d in all", origins, u.Total.Requests)
			}
		}
	}
}

func TestUsageLimitAndModel(t *testing.T) {
	ctx := context.Background()
	s, d := loadedDataset(t)
	all, err := s.Usage(ctx, UsageQuery{Filter: Filter{From: genStart, To: genStart + 400*hourMS}, By: []string{GroupModel}})
	if err != nil {
		t.Fatal(err)
	}
	some, err := s.Usage(ctx, UsageQuery{Filter: Filter{From: genStart, To: genStart + 400*hourMS}, By: []string{GroupModel, GroupModel}, Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	top := map[string]bool{}
	for _, r := range some.Rows {
		top[r.Model] = true
	}
	rest, _ := d.sumOf(Filter{}, func(r model.Request) bool { return !top[r.Model] })
	if len(some.Rows) != 3 || some.Groups != all.Groups || len(some.By) != 1 || !sameSum(some.Rest, rest) || !sameSum(some.Total, all.Total) {
		t.Errorf("limit 3: %v of %d groups, rest %+v, want %+v", slices.Collect(maps.Keys(top)), some.Groups, some.Rest, rest)
	}
	// Tokens without a price come last, and not with a cost of 0.
	if last := all.Rows[len(all.Rows)-1]; last.Model != "unpriced" || last.CostUSD != nil || last.UnpricedRequests != last.Requests {
		t.Errorf("last row = %+v", last)
	}
	part, err := s.Usage(ctx, UsageQuery{Filter: Filter{From: genStart, To: genStart + 400*hourMS, Model: "GPT"}, By: []string{GroupModel}})
	if err != nil || len(part.Rows) != 2 {
		t.Errorf("models with gpt: %+v, %v", part.Rows, err)
	}
	for _, q := range []UsageQuery{{Filter: Filter{From: 5, To: 4}}, {Filter: Filter{From: 1, To: 2}, By: []string{"color"}}, {Filter: Filter{From: 1, To: 2}, Bucket: "year"}, {Filter: Filter{From: 1, To: 2}, Bucket: BucketDay, TZ: "Nowhere"}} {
		if _, err := s.Usage(ctx, q); !errors.Is(err, ErrBadQuery) {
			t.Errorf("%+v: %v", q, err)
		}
	}
}

func TestInstructions(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	for i, v := range []InstructionVersion{{Path: "/b", SeenAt: 5, At: 4, Hash: "1", Size: 1, Mtime: 4}, {Path: "/a", SeenAt: 6, At: 6, Hash: "2"},
		{Path: "/a", SeenAt: 9, At: 8}, {Path: "/b", SeenAt: 5, At: 4, Hash: "1", Size: 1, Mtime: 7}} {
		if err := s.SaveInstruction(ctx, v); err != nil {
			t.Fatal(strconv.Itoa(i), err)
		}
	}
	got, err := s.Instructions(ctx)
	want := []InstructionVersion{{Path: "/a", SeenAt: 6, At: 6, Hash: "2"}, {Path: "/a", SeenAt: 9, At: 8}, {Path: "/b", SeenAt: 5, At: 4, Hash: "1", Size: 1, Mtime: 7}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
}
