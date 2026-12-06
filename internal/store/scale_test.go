package store

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

// TestScale applies about 300,000 requests across 1,000 sessions over 180
// days in file-sized increments and times the main queries. Run with -v to
// see the numbers.
func TestScale(t *testing.T) {
	if testing.Short() {
		t.Skip("scale check skipped with -short")
	}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "scale.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetPricer(testPricer)

	rng := rand.New(rand.NewPCG(42, 42))
	end := time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC).UnixMilli()
	start := end - 180*24*hourMS
	models := []string{"claude-opus-5-5", "claude-fable-5-2", "claude-haiku-5-5", "claude-opus-5"}
	cwds := []string{"/w/a", "/w/b", "/w/c", "/w/d", "/w/e", "/w/f"}
	projects := map[string]ProjectInfo{}
	for _, c := range cwds {
		projects[c] = ProjectInfo{Root: c, Name: c[3:], Kind: "repo"}
	}

	var batches []Batch
	requests := 0
	var lastParent string
	for i := range 1000 {
		codex := i%5 == 4
		sub := !codex && i%5 == 1 && lastParent != ""
		var sid, parent string
		switch {
		case codex:
			sid = fmt.Sprintf("codex:s%04d", i)
		case sub:
			parent = lastParent
			sid = fmt.Sprintf("%s/agent-%d", parent, i)
		default:
			sid = fmt.Sprintf("claude-code:s%04d", i)
			lastParent = sid
		}
		ms := models
		if codex {
			ms = []string{"gpt-5.5", "gpt-5.5-codex"}
		}
		sessStart := start + rng.Int64N(180*24*hourMS-8*hourMS)
		file := "/f/" + sid + ".jsonl"
		ss := sess(sid, parent, cwds[rng.IntN(len(cwds))], file, sessStart, sessStart)
		n := 150 + rng.IntN(300)
		origin := model.OriginHuman
		if sub {
			origin = model.OriginSubagent
		}
		var cur *Batch
		var turnID string
		var cumIn, cumOut int64
		for k := range n {
			if k%100 == 0 { // one ingest pass per ~100 new requests
				batches = append(batches, Batch{
					File:     FileState{Path: file, Agent: ss.Agent, SessionID: sid, ParserVersion: 1, CommittedOff: int64(k)},
					Projects: projects, Sessions: []model.Session{ss},
				})
				cur = &batches[len(batches)-1]
			}
			ts := sessStart + int64(k)*int64(30_000+rng.IntN(60_000))
			if k%10 == 0 {
				turnID = fmt.Sprintf("%s:t%d", sid, k)
				tn := model.Turn{ID: turnID, SessionID: sid, Agent: ss.Agent, StartedAt: ts, DurationMS: i64(5000 + rng.Int64N(300000)),
					Model: ms[0], Origin: origin, Ended: model.TurnCompleted, SrcOff: int64(k)}
				if codex {
					tn.TTFTMS = i64(200 + rng.Int64N(4000))
				}
				cur.Turns = append(cur.Turns, tn)
			}
			r := rq(fmt.Sprintf("%s:r%d", sid, k), sid, ts, ms[rng.IntN(len(ms))], rng.Int64N(50), rng.Int64N(3000),
				20000+rng.Int64N(200000), rng.Int64N(5000))
			r.TurnID, r.Origin = turnID, origin
			r.CostUSD = testPricer(r)
			// Durations, hashes and result sizes follow the counter, not rng,
			// so adding them left the rest of the generated data as it was.
			d := 3000 + int64(k*7919%60000)
			r.StartedAt, r.DurationMS = ts-3000, &d
			// Two Claude Code requests in three know their first token and
			// thinking time, as the ones that start by thinking do.
			if !codex && k%3 != 0 {
				r.TTFTMS, r.ThinkingMS = i64(500+int64(k*104729%4000)), i64(int64(k*7919%9000))
			}
			// Half the requests of both agents have a timed generation stretch.
			if k%2 == 0 {
				r.GenTokens, r.GenMS = i64(50+int64(k*7907%3000)), i64(1+int64(k*6151%20000))
			}
			cur.Requests = append(cur.Requests, r)
			cumIn += r.InputTokens
			cumOut += r.OutputTokens
			if rng.IntN(3) == 0 {
				ok := rng.IntN(10) != 0
				c := model.ToolCall{ID: r.ID + ":tool", SessionID: sid, TurnID: turnID, TS: ts,
					Name: "Bash", Kind: model.ToolExec, Model: r.Model, Origin: origin, OK: &ok, SrcOff: int64(k),
					DurationMS: i64(500 + int64(k*104729%30000)), ResultChars: k * 7919 % 40000, InputHash: fmt.Sprintf("h%d", k%7)}
				switch {
				case k%50 == 7:
					c.Name, c.Kind = "AskUserQuestion", model.ToolOther
				case k%4 == 1:
					c.Name, c.Kind = "Edit", model.ToolEdit
					c.LinesAdded, c.LinesRemoved = intp(k%40), intp(k%15)
				case k%20 == 2:
					c.GitCommit, c.PRCreate = true, k%100 == 2
				}
				cur.ToolCalls = append(cur.ToolCalls, c)
			}
			cur.Sessions[0].LastAt = ts
			ss.LastAt = ts
			requests++
		}
		if !codex && !sub {
			cur.Reported = append(cur.Reported, model.ReportedCost{SessionID: sid, Seq: 0, TS: ss.LastAt, Model: ms[0],
				InputTokens: cumIn + 1000, OutputTokens: cumOut + 500})
		}
	}

	t0 := time.Now()
	for _, b := range batches {
		if err := s.Apply(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	applyDur := time.Since(t0)

	f90 := Filter{From: end - 90*24*hourMS, To: end}
	timeIt := func(name string, fn func() error) time.Duration {
		if err := fn(); err != nil { // warm up the page cache once
			t.Fatal(err)
		}
		best := time.Duration(1 << 62)
		for range 5 {
			t0 := time.Now()
			if err := fn(); err != nil {
				t.Fatal(err)
			}
			best = min(best, time.Since(t0))
		}
		t.Logf("%-34s %8.2f ms (best of 5)", name, float64(best.Microseconds())/1000)
		return best
	}
	timeIt("Summary 90 days (rollups)", func() error { _, err := s.Summary(ctx, f90); return err })
	series := timeIt("Series cost/model/day 90 days", func() error {
		_, err := s.Series(ctx, SeriesQuery{Filter: f90, Measure: MeasureCost, Group: GroupModel, Bucket: BucketDay, TZ: "Asia/Shanghai"})
		return err
	})
	timeIt("Series turn_p50/model/day 90 days", func() error {
		_, err := s.Series(ctx, SeriesQuery{Filter: f90, Measure: MeasureTurnP50, Group: GroupModel, Bucket: BucketDay})
		return err
	})
	page := timeIt("Sessions first page (50)", func() error { _, err := s.Sessions(ctx, SessionQuery{}); return err })
	timeIt("Table by model 90 days", func() error { _, err := s.Table(ctx, TableQuery{Filter: f90, Group: GroupModel}); return err })
	timeIt("Today", func() error { _, err := s.Today(ctx, TodayQuery{Now: end - 3*hourMS}); return err })
	// The statistics blocks read both a period and the one before it.
	f30 := Filter{From: end - 30*24*hourMS, To: end}
	for _, p := range []struct {
		name string
		f    Filter
	}{{"30 days", f30}, {"90 days", f90}} {
		timeIt("Heads "+p.name, func() error { _, err := s.Heads(ctx, p.f); return err })
		timeIt("CacheStats/day "+p.name, func() error {
			_, err := s.CacheStats(ctx, StatsQuery{Filter: p.f, Bucket: BucketDay, TZ: "Asia/Shanghai"})
			return err
		})
		timeIt("ContextStats/day "+p.name, func() error {
			_, err := s.ContextStats(ctx, StatsQuery{Filter: p.f, Bucket: BucketDay, TZ: "Asia/Shanghai"})
			return err
		})
		timeIt("Series cost/token_type/day "+p.name, func() error {
			_, err := s.Series(ctx, SeriesQuery{Filter: p.f, Measure: MeasureCost, Group: GroupTokenType, Bucket: BucketDay})
			return err
		})
		timeIt("Table effort "+p.name, func() error { _, err := s.Table(ctx, TableQuery{Filter: p.f, Group: GroupEffort}); return err })
		timeIt("ModelStats "+p.name, func() error { _, err := s.ModelStats(ctx, p.f); return err })
		timeIt("ToolStats "+p.name, func() error { _, err := s.ToolStats(ctx, p.f); return err })
		timeIt("TurnStats/day "+p.name, func() error {
			_, err := s.TurnStats(ctx, StatsQuery{Filter: p.f, Bucket: BucketDay, TZ: "Asia/Shanghai"})
			return err
		})
		timeIt("ErrorStats/day "+p.name, func() error {
			_, err := s.ErrorStats(ctx, StatsQuery{Filter: p.f, Bucket: BucketDay, TZ: "Asia/Shanghai"})
			return err
		})
		timeIt("Spans by name "+p.name, func() error { _, err := s.Spans(ctx, SpanQuery{Filter: p.f, By: SpanByName}); return err })
	}
	// The new columns are in use, so the timings above include them.
	if countRows(t, s, "SELECT COUNT(*) FROM requests WHERE ttft_ms IS NOT NULL") == 0 ||
		countRows(t, s, "SELECT COUNT(*) FROM requests WHERE gen_ms > 0 AND agent = 'codex'") == 0 ||
		countRows(t, s, "SELECT COUNT(*) FROM tool_calls WHERE lines_added IS NOT NULL") == 0 ||
		countRows(t, s, "SELECT COUNT(*) FROM tool_calls WHERE git_commit = 1 AND ok = 1") == 0 ||
		countRows(t, s, "SELECT COUNT(*) FROM tool_calls WHERE pr_create = 1 AND ok = 1") == 0 {
		t.Fatal("no first token times, generation stretches, changed lines, commits or pull requests at scale")
	}

	if _, err := s.w.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("requests %d in %d batches, sessions 1000; apply total %v (%.0f requests/s)",
		requests, len(batches), applyDur.Round(time.Millisecond), float64(requests)/applyDur.Seconds())
	t.Logf("database file %.1f MB", float64(fi.Size())/(1<<20))
	if n := countRows(t, s, "SELECT COUNT(*) FROM requests WHERE kind = 'unrecorded'"); n == 0 {
		t.Fatal("no derived rows at scale")
	}
	// Shared CI runners are slower than a developer machine and vary from run
	// to run, so the targets are enforced only off CI; the log has the numbers.
	if os.Getenv("CI") != "" {
		return
	}
	if series > 50*time.Millisecond {
		t.Errorf("90-day series took %v, target 50 ms", series)
	}
	if page > 100*time.Millisecond {
		t.Errorf("sessions page took %v, target 100 ms", page)
	}
}
