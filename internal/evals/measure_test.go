package evals

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/store"
)

func TestSizeAndLanguages(t *testing.T) {
	for lines, want := range map[int]string{0: "", 1: SizeSmall, 50: SizeSmall, 51: SizeMedium, 400: SizeMedium, 401: SizeLarge} {
		if got := sizeOf(lines); got != want {
			t.Errorf("sizeOf(%d) = %q, want %q", lines, got, want)
		}
	}
	for _, c := range []struct {
		exts map[string]int
		want []string
	}{
		{map[string]int{}, []string{}},
		{map[string]int{"": 3}, []string{}},
		{map[string]int{"ts": 2, "tsx": 2, "go": 3}, []string{"typescript", "go"}},
		// Much documentation about a little code is still work on the code.
		{map[string]int{"md": 9, "yaml": 5, "go": 1}, []string{"go", "docs", "config"}},
		{map[string]int{"zig": 1}, []string{"zig"}},
	} {
		if got := languagesOf(c.exts); !slices.Equal(got, c.want) {
			t.Errorf("languagesOf(%v) = %v, want %v", c.exts, got, c.want)
		}
	}
	for in, want := range map[string]string{"Go": "go", ".tsx": "typescript", "golang": "go", "C++": "cpp", "Python": "python", "py": "python", "zig": "zig"} {
		if got := languageOf(in); got != want {
			t.Errorf("languageOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTimeSplit(t *testing.T) {
	const s, m = 1000, 60_000
	for _, c := range []struct {
		name string
		end  int64
		fill func(*spans, *background)
		want TimeSplit
	}{
		{"nothing recorded", 5 * m, func(*spans, *background) {}, TimeSplit{OtherMS: 5 * m}},
		{"model and tool overlap", 60 * s, func(sp *spans, _ *background) {
			sp.reply(1, 30*s)
			sp.call("Bash", model.ToolExec, 20*s, 20*s)
		}, TimeSplit{ToolMS: 20 * s, ModelMS: 20*s - 1, OtherMS: 20*s + 1}},
		// Reading a file takes moments: the rest was a permission prompt.
		{"permission prompt", 5 * m, func(sp *spans, _ *background) { sp.call("Edit", model.ToolEdit, 0, 5*m) },
			TimeSplit{ToolMS: 30 * s, WaitingMS: 5*m - 30*s}},
		{"question to the user", 5 * m, func(sp *spans, _ *background) { sp.call("AskUserQuestion", model.ToolOther, 0, 5*m) }, TimeSplit{WaitingMS: 5 * m}},
		{"a long build", 25 * m, func(sp *spans, _ *background) { sp.call("Bash", model.ToolExec, 0, 25*m) }, TimeSplit{ToolMS: 10 * m, StalledMS: 15 * m}},
		// While a subagent works, neither its long call nor a question that
		// waits in the background is a hang.
		{"a subagent", 40 * m, func(sp *spans, _ *background) { sp.call("Agent", model.ToolAgent, 0, 40*m) }, TimeSplit{ToolMS: 40 * m}},
		{"a silent stretch", 60 * m, func(sp *spans, _ *background) { sp.reply(1, m); sp.reply(50*m, 10*m) },
			TimeSplit{ModelMS: 11 * m, StalledMS: 49*m - 1, OtherMS: 1}},
		{"a subagent works through the silence", 60 * m, func(sp *spans, b *background) {
			sp.reply(1, m)
			for at := int64(m); at < 60*m; at += 5 * m {
				b.add(at, 5*m)
			}
		}, TimeSplit{ToolMS: 59*m - 1, ModelMS: m, OtherMS: 1}},
		{"work after the turn does not count", 10 * s, func(sp *spans, _ *background) { sp.reply(5*s, 60*s) }, TimeSplit{ModelMS: 5 * s, OtherMS: 5 * s}},
	} {
		var sp spans
		var b background
		c.fill(&sp, &b)
		b.sort()
		got := sp.split(0, c.end, b)
		if got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		if sum := got.ModelMS + got.ToolMS + got.WaitingMS + got.StalledMS + got.OtherMS; sum != c.end {
			t.Errorf("%s: the parts add up to %d of %d", c.name, sum, c.end)
		}
	}
}

// queryFixture has five tasks and three sessions that are none.
func queryFixture(t *testing.T) (*Engine, *store.Store) {
	t.Helper()
	st := openStore(t)
	for _, s := range []sess{
		{id: "go-small", cwd: "/w/a", mdl: "claude-opus-5-5", edits: 1, lines: 10, exts: "go,md", cost: 1},
		{id: "go-large", cwd: "/w/a", mdl: "claude-opus-5-5", edits: 2, lines: 300, exts: "go", cost: 9, turns: 2},
		{id: "web", cwd: "/w/b", mdl: "claude-sonnet-5-5", edits: 1, lines: 60, exts: "tsx", cost: 3, minutes: 20},
		{id: "codex", cwd: "/w/b", agent: model.AgentCodex, mdl: "gpt-5.5", edits: 1, lines: 60, cost: 4},
		{id: "new-model", cwd: "/w/b", mdl: "brand-new", edits: 1, lines: 60, exts: "py", unpriced: true},
		{id: "question", cwd: "/w/a", mdl: "claude-opus-5-5", cost: 2},
		{id: "cron", cwd: "/w/a", mdl: "claude-opus-5-5", edits: 1, lines: 5, cost: 5, origin: model.OriginAutomation},
	} {
		s.file, s.start, s.turns = "/f/"+s.id, at(2, 0), max(s.turns, 1)
		addSession(t, st, s)
	}
	// It wrote its files with shell commands, and only the commit tells.
	addSession(t, st, sess{id: "commit", cwd: "/w/a", mdl: "claude-opus-5-5", cost: 1, file: "/f/commit", start: at(1, 0), turns: 1, commitAt: at(1, 5000)})
	return New(ctx, Options{Store: st, Runner: &fakeRunner{t: t}, DataDir: t.TempDir(), Now: nowFunc}), st
}

func ids(list []Session) string {
	var out []string
	for _, s := range list {
		_, id, _ := strings.Cut(s.ID, ":")
		out = append(out, id)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestSessionQuery(t *testing.T) {
	e, st := queryFixture(t)
	projects := map[string]int64{}
	if err := (querier{st.Reader()}).each(ctx, "SELECT name, id FROM projects", nil, func(scan func(...any) error) error {
		var name string
		var id int64
		err := scan(&name, &id)
		projects[name] = id
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		q    Query
		want string
	}{
		{Query{}, "codex commit go-large go-small new-model web"},
		{Query{Project: projects["a"]}, "commit go-large go-small"},
		{Query{Agent: model.AgentCodex}, "codex"},
		{Query{Model: "OPUS"}, "commit go-large go-small"},
		{Query{Language: "golang"}, "go-large go-small"},
		{Query{Language: "markdown"}, "go-small"}, // it touched documents too
		{Query{Size: SizeLarge}, "go-large"},
		{Query{From: at(1, -1), To: at(0, 0)}, "commit"},
	} {
		l, err := e.Sessions(ctx, c.q, "", 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(l.Items); got != c.want {
			t.Errorf("%+v: %s, want %s", c.q, got, c.want)
		}
		n, cost := l.Coverage.Sessions, l.Coverage.CostUSD
		for _, x := range l.Coverage.Excluded {
			n, cost = n+x.Sessions, cost+x.CostUSD
		}
		if n != l.Coverage.AllSessions || math.Abs(cost-l.Coverage.AllCostUSD) > 1e-9 || l.Total != len(l.Items) {
			t.Errorf("%+v: the coverage does not add up: %+v", c.q, l.Coverage)
		}
	}
	l, err := e.Sessions(ctx, Query{}, "cost", 2)
	if err != nil || len(l.Items) != 2 || l.Total != 6 || l.Items[0].ID != "claude-code:go-large" || l.Items[1].ID != "codex:codex" {
		t.Errorf("the two most expensive: %+v, %v", l.Items, err)
	}
	if want := []Excluded{{outNoChange, 1, 2}, {outAutomated, 1, 5}}; !reflect.DeepEqual(l.Coverage.Excluded, want) || l.Coverage.AllSessions != 8 || l.Coverage.UnpricedRequests != 1 {
		t.Errorf("coverage = %+v", l.Coverage)
	}
	// 20 minutes of which only the first seconds are recorded.
	l, err = e.Sessions(ctx, Query{}, "stalled", 1)
	if err != nil || l.Items[0].ID != "claude-code:web" || l.Items[0].ActiveMS != 20*60_000 || l.Items[0].WorkedMS != l.Items[0].ActiveMS-l.Items[0].Time.StalledMS {
		t.Errorf("the longest hang: %+v, %v", l.Items, err)
	}
	for _, q := range []Query{{Days: 400}, {Days: -1}, {Size: "huge"}, {From: at(1, 0), To: at(2, 0)}, {From: at(500, 0)}} {
		if _, err := e.Sessions(ctx, q, "", 0); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%+v: %v", q, err)
		}
	}
	if _, err := e.Sessions(ctx, Query{}, "color", 0); !errors.Is(err, ErrBadRequest) || !strings.Contains(err.Error(), "worked") {
		t.Errorf("unknown sort: %v", err)
	}
}

// A model without a price must not look like a free one.
func TestUnpricedCost(t *testing.T) {
	e, _ := queryFixture(t)
	h, err := e.History(ctx, Query{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.By, []string{"size", "model"}) || h.Rows[0].Size != SizeLarge || h.Rows[len(h.Rows)-1].Size != "" {
		t.Errorf("by %v, rows %+v", h.By, h.Rows)
	}
	for _, r := range h.Rows {
		if free := r.Model == "brand-new"; free != (r.CostUSDMedian == nil) || free != (r.UnpricedRequests == 1) || free != (r.Priced == 0) {
			t.Errorf("%s: median %v, priced %d, unpriced requests %d", r.Model, r.CostUSDMedian, r.Priced, r.UnpricedRequests)
		}
	}
	d, err := e.Session(ctx, "claude-code:new-model", false)
	if err != nil || d.CostUSD != nil || d.UnpricedRequests != 1 || d.Turns[0].CostUSD != nil || d.Turns[0].Tokens != 11_000 {
		t.Errorf("session = %+v, %v", d, err)
	}
}

func TestSessionDetail(t *testing.T) {
	f := newFixture(t)
	d, err := f.Session(ctx, f.id, false)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Usable || len(d.Turns) != 2 || d.Turns[0].Prompt != "raise the price to 20" {
		t.Fatalf("detail = %+v", d)
	}
	var cost float64
	for _, turn := range d.Turns {
		cost += *turn.CostUSD
	}
	if cost != *d.CostUSD {
		t.Errorf("the turns cost %v, the session %v", cost, *d.CostUSD)
	}

	// What a subagent did belongs to the turn it ran in, and its ID finds the
	// session that started it.
	start, price := at(3, 0), 0.5
	sub := model.Session{ID: f.id + ":sub", Agent: model.AgentClaudeCode, ParentID: f.id, StartedAt: start + 70_000, LastAt: start + 80_000, FilePath: "/sub"}
	if err := f.st.Apply(ctx, store.Batch{File: store.FileState{Path: "/sub", Agent: sub.Agent, SessionID: sub.ID}, Sessions: []model.Session{sub},
		Requests: []model.Request{{ID: "sub:r", SessionID: sub.ID, Agent: sub.Agent, TS: start + 75_000, Model: "claude-opus-5-5", Origin: model.OriginSubagent,
			Kind: model.KindMessage, OutputTokens: 5, CostUSD: &price}}}); err != nil {
		t.Fatal(err)
	}
	if d, err = f.Session(ctx, sub.ID, false); err != nil || d.ID != f.id || *d.CostUSD != 2.5 || *d.Turns[0].CostUSD != 1 || *d.Turns[1].CostUSD != 1.5 {
		t.Errorf("by the subagent's ID: %+v, %v", d, err)
	}

	// A question cannot be repeated as a task, but its time and cost can be seen.
	long := sess{id: "question", mdl: "m", cwd: f.repo.dir, root: f.repo.dir, start: at(2, 0), turns: 1, cost: 3}
	long.file = claudeFile(t, long, "main", []string{strings.Repeat("why? ", 200)})
	addSession(t, f.st, long)
	if d, err = f.Session(ctx, "claude-code:question", false); err != nil || d.Usable || d.Why != WhyNoTask || len(d.Turns) != 1 || !d.Turns[0].Truncated || len(d.Turns[0].Prompt) != briefPrompt {
		t.Errorf("a question: %+v, %v", d, err)
	}
	if d, err = f.Session(ctx, "claude-code:question", true); err != nil || d.Turns[0].Truncated || len(d.Turns[0].Prompt) != 999 {
		t.Errorf("in full: %d characters, %v", len(d.Turns[0].Prompt), err)
	}
	if _, err := f.Session(ctx, "claude-code:nope", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown session: %v", err)
	}
}

func TestCompare(t *testing.T) {
	change := at(10, 0)
	for _, c := range []struct {
		name          string
		n             int // tasks on each side
		before, after func(i int) sess
		matched       int
		enough        bool
		cost          string
	}{
		{"cheaper", 12, func(i int) sess { return sess{mdl: "m", lines: 10, cost: 4 + float64(i%3)} },
			func(i int) sess { return sess{mdl: "m", lines: 10, cost: 2 + float64(i%3)/2} }, 12, true, ChangeLower},
		{"dearer", 12, func(i int) sess { return sess{mdl: "m", lines: 10, cost: 2 + float64(i%3)/2} },
			func(i int) sess { return sess{mdl: "m", lines: 10, cost: 4 + float64(i%3)} }, 12, true, ChangeHigher},
		{"the same", 12, func(i int) sess { return sess{mdl: "m", lines: 10, cost: 4 + float64(i%3)} },
			func(i int) sess { return sess{mdl: "m", lines: 10, cost: 4 + float64((i+1)%3)} }, 12, true, ChangeUnclear},
		{"a clear difference between too few", 5, func(int) sess { return sess{mdl: "m", lines: 10, cost: 9} },
			func(int) sess { return sess{mdl: "m", lines: 10, cost: 1} }, 5, false, ChangeUnclear},
		// The tasks after the change are cheap because they are small, or
		// because another model did them: that is not the effect of the change.
		{"another size", 12, func(int) sess { return sess{mdl: "m", lines: 900, cost: 9} },
			func(int) sess { return sess{mdl: "m", lines: 10, cost: 1} }, 0, false, ChangeUnclear},
		{"another model", 12, func(int) sess { return sess{mdl: "big", lines: 10, cost: 9} },
			func(int) sess { return sess{mdl: "small", lines: 10, cost: 1} }, 0, false, ChangeUnclear},
		{"without prices", 12, func(int) sess { return sess{mdl: "m", lines: 10, unpriced: true} },
			func(int) sess { return sess{mdl: "m", lines: 10, unpriced: true} }, 12, true, ChangeUnclear},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := openStore(t)
			for i := range c.n {
				for side, s := range []sess{c.before(i), c.after(i)} {
					s.id, s.cwd, s.turns, s.edits = fmt.Sprint(side, "-", i), "/w", 1, 1
					s.file, s.start = "/f/"+s.id, change+int64(side*2-1)*int64(i+1)*3_600_000
					addSession(t, st, s)
				}
			}
			e := New(ctx, Options{Store: st, Runner: &fakeRunner{t: t}, DataDir: t.TempDir(), Now: nowFunc})
			r, err := e.Compare(ctx, Query{}, change)
			if err != nil {
				t.Fatal(err)
			}
			if r.Before.Sessions != c.n || r.After.Sessions != c.n || r.MatchedBefore != c.matched || r.MatchedAfter != c.matched || r.Enough != c.enough {
				t.Errorf("before %d, after %d, matched %d and %d, enough %v", r.Before.Sessions, r.After.Sessions, r.MatchedBefore, r.MatchedAfter, r.Enough)
			}
			m := r.Metrics[0]
			if m.Metric != "cost_usd" || m.Verdict != c.cost {
				t.Errorf("cost = %+v (change %v, p %v), want %s", m, deref(m.Change), deref(m.P), c.cost)
			}
			if m.Verdict == ChangeLower && math.Abs(*m.Change+0.5) > 0.01 {
				t.Errorf("change = %v, want half", *m.Change)
			}
			if again, _ := e.Compare(ctx, Query{}, change); !reflect.DeepEqual(again, r) {
				t.Error("the same question got another answer")
			}
		})
	}
	e, _ := queryFixture(t)
	for _, at := range []int64{0, testNow.UnixMilli() + 1000} {
		if _, err := e.Compare(ctx, Query{}, at); !errors.Is(err, ErrBadRequest) {
			t.Errorf("at %d: %v", at, err)
		}
	}
}

func deref(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}
