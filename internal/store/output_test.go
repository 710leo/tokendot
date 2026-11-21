package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

func TestOutputStats(t *testing.T) {
	ctx := context.Background()
	s := statsStore(t)
	from := base + day
	b := Batch{Projects: statsProjects, Sessions: []model.Session{
		sess("claude-code:a", "", "/w/a", "/a.jsonl", base-2*day, from),
		sess("claude-code:a/sub", "claude-code:a", "/w/a", "/a/sub.jsonl", from, from),
		sess("codex:x", "", "/w/b", "/x.jsonl", from, from),
	}}
	type out struct {
		added, removed *int
		commit, pr     bool
	}
	call := func(id, sid, name string, ts int64, ok *bool, o out) *model.ToolCall {
		c := model.ToolCall{ID: id, SessionID: sid, TS: ts, Name: name, Kind: model.ToolEdit, Model: "m1",
			Origin: model.OriginHuman, OK: ok, LinesAdded: o.added, LinesRemoved: o.removed, GitCommit: o.commit,
			PRCreate: o.pr, SrcOff: 1}
		if agentOf(sid) == model.AgentCodex {
			c.Model = "gpt"
		}
		b.ToolCalls = append(b.ToolCalls, c)
		return &b.ToolCalls[len(b.ToolCalls)-1]
	}
	yes, no := bptr(true), bptr(false)
	const a = "claude-code:a"
	// Bucket 0.
	h := from + hourMS
	call("e1", a, "Edit", h, yes, out{added: intp(10), removed: intp(2)})
	call("e2", a, "Edit", h+1, nil, out{added: intp(5), removed: intp(0)})               // unknown outcome: counts
	call("e3", a, "Edit", h+2, no, out{added: intp(100), removed: intp(100)})            // failed: does not
	call("e4", a, "Write", h+3, yes, out{added: intp(0), removed: intp(0)})              // an edit of no lines
	call("e5", a, "Bash", h+4, yes, out{added: intp(3)})                                 // one side known
	call("c1", a, "Bash", h+5, yes, out{commit: true})                                   // a commit
	call("c2", a, "Bash", h+6, no, out{commit: true})                                    // nothing to commit
	call("c3", a, "Bash", h+7, nil, out{commit: true, pr: true})                         // no known outcome: not counted
	call("n1", a, "Read", h+8, yes, out{})                                               // no output
	call("b1", a, "Bash", h+9, yes, out{added: intp(4), removed: intp(1), commit: true}) // edits and commits
	p1 := call("p1", "claude-code:a/sub", "Bash", h+10, yes, out{pr: true})
	p1.Origin, p1.Model = model.OriginSubagent, "m2"
	// Bucket 1, Codex.
	call("x1", "codex:x", "apply_patch", from+day+hourMS, yes, out{added: intp(7), removed: intp(3)})
	call("x2", "codex:x", "exec", from+day+2*hourMS, yes, out{commit: true, pr: true})
	// The previous period, before it, and the end of the period.
	call("q1", a, "Edit", from-hourMS, yes, out{added: intp(20), removed: intp(5)})
	call("q2", a, "Bash", from-2*hourMS, yes, out{commit: true})
	call("q3", a, "Edit", from-3*day, yes, out{added: intp(1000)})
	call("q4", a, "Edit", from+2*day, yes, out{added: intp(1000), commit: true})
	applyOK(t, s, b)

	q := StatsQuery{Filter: Filter{From: from, To: from + 2*day}, Bucket: BucketDay}
	got, err := s.OutputStats(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Buckets, []int64{from, from + day}) || !slices.Equal(got.LinesAdded, []int64{22, 7}) ||
		!slices.Equal(got.LinesRemoved, []int64{3, 3}) || !slices.Equal(got.Commits, []int64{2, 1}) || !slices.Equal(got.PRs, []int64{1, 1}) {
		t.Errorf("series = %+v", got)
	}
	if want := (OutputTotals{EditCalls: 6, LinesAdded: 29, LinesRemoved: 6, Commits: 3, PRs: 2}); got.Current != want {
		t.Errorf("current = %+v, want %+v", got.Current, want)
	}
	if want := (OutputTotals{EditCalls: 1, LinesAdded: 20, LinesRemoved: 5, Commits: 1}); got.Previous != want {
		t.Errorf("previous = %+v, want %+v", got.Previous, want)
	}

	// Agent and project through the session, origin and model on the call.
	ps, err := s.Projects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	beta := ps[slices.IndexFunc(ps, func(p Project) bool { return p.Name == "beta" })].ID
	codex := OutputTotals{EditCalls: 1, LinesAdded: 7, LinesRemoved: 3, Commits: 1, PRs: 1}
	for _, c := range []struct {
		f         Filter
		cur, prev OutputTotals
	}{
		{Filter{Agent: model.AgentCodex}, codex, OutputTotals{}},
		{Filter{ProjectID: beta}, codex, OutputTotals{}},
		{Filter{Agent: model.AgentClaudeCode}, OutputTotals{EditCalls: 5, LinesAdded: 22, LinesRemoved: 3, Commits: 2, PRs: 1},
			OutputTotals{EditCalls: 1, LinesAdded: 20, LinesRemoved: 5, Commits: 1}},
		{Filter{Origin: string(model.OriginSubagent)}, OutputTotals{PRs: 1}, OutputTotals{}},
		{Filter{Model: "m2"}, OutputTotals{PRs: 1}, OutputTotals{}},
		{Filter{Model: "nope"}, OutputTotals{}, OutputTotals{}},
	} {
		q := StatsQuery{Filter: withRange(c.f, from, from+2*day), Bucket: BucketDay}
		got, err := s.OutputStats(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if got.Current != c.cur || got.Previous != c.prev {
			t.Errorf("%+v: current %+v previous %+v, want %+v %+v", c.f, got.Current, got.Previous, c.cur, c.prev)
		}
	}

	// An empty period has zero values in every bucket, never nil slices.
	got, err = s.OutputStats(ctx, StatsQuery{Filter: Filter{From: base + 30*day, To: base + 31*day}, Bucket: BucketHour})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Buckets) != 24 || len(got.LinesAdded) != 24 || len(got.LinesRemoved) != 24 || len(got.Commits) != 24 ||
		len(got.PRs) != 24 || got.Current != (OutputTotals{}) || got.Previous != (OutputTotals{}) || slices.Max(got.LinesAdded) != 0 {
		t.Errorf("empty period = %+v", got)
	}
}

// TestOutputStatsAgainstOracle checks OutputStats against the generated
// calls under every test filter, with local day buckets.
func TestOutputStatsAgainstOracle(t *testing.T) {
	ctx := context.Background()
	s, d := loadedDataset(t)
	const tz = "America/New_York"
	loc := mustLoc(t, tz)
	saw := OutputTotals{}
	for _, f := range testFilters(t, s) {
		f := withRange(f, genStart+3*day+17*minute, genEnd-3*minute)
		got, err := s.OutputStats(ctx, StatsQuery{Filter: f, Bucket: BucketDay, TZ: tz})
		if err != nil {
			t.Fatal(err)
		}
		var cur, prev OutputTotals
		added := map[int64]int64{}
		commits := map[int64]int64{}
		for _, c := range d.tools {
			pf := previous(f)
			inCur, inPrev := d.keep(f, c.SessionID, c.TS, c.Model, c.Origin), d.keep(pf, c.SessionID, c.TS, c.Model, c.Origin)
			if !inCur && !inPrev {
				continue
			}
			tot := &prev
			if inCur {
				tot = &cur
			}
			edit := (c.OK == nil || *c.OK) && (c.LinesAdded != nil || c.LinesRemoved != nil)
			done := c.OK != nil && *c.OK
			if edit {
				tot.EditCalls++
				if c.LinesAdded != nil {
					tot.LinesAdded += int64(*c.LinesAdded)
					if inCur {
						added[oracleBucket(c.TS, BucketDay, loc)] += int64(*c.LinesAdded)
					}
				}
				if c.LinesRemoved != nil {
					tot.LinesRemoved += int64(*c.LinesRemoved)
				}
			}
			if done && c.GitCommit {
				tot.Commits++
				if inCur {
					commits[oracleBucket(c.TS, BucketDay, loc)]++
				}
			}
			if done && c.PRCreate {
				tot.PRs++
			}
		}
		if got.Current != cur || got.Previous != prev {
			t.Errorf("%+v: current %+v previous %+v, want %+v %+v", f, got.Current, got.Previous, cur, prev)
		}
		var sums OutputTotals
		for i, bk := range got.Buckets {
			if got.LinesAdded[i] != added[bk] || got.Commits[i] != commits[bk] {
				t.Errorf("%+v: bucket %s added %d commits %d, want %d %d", f, time.UnixMilli(bk).In(loc),
					got.LinesAdded[i], got.Commits[i], added[bk], commits[bk])
			}
			sums.LinesAdded += got.LinesAdded[i]
			sums.LinesRemoved += got.LinesRemoved[i]
			sums.Commits += got.Commits[i]
			sums.PRs += got.PRs[i]
		}
		if sums.LinesAdded != cur.LinesAdded || sums.LinesRemoved != cur.LinesRemoved || sums.Commits != cur.Commits || sums.PRs != cur.PRs {
			t.Errorf("%+v: buckets add up to %+v, totals %+v", f, sums, cur)
		}
		saw.EditCalls += cur.EditCalls
		saw.Commits += cur.Commits
		saw.PRs += cur.PRs
	}
	if saw.EditCalls == 0 || saw.Commits == 0 || saw.PRs == 0 {
		t.Fatalf("the generated calls exercised too little: %+v", saw)
	}
}
