package store

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

const (
	pID   = "claude-code:p1"
	cID   = "claude-code:p1/agent-x"
	xID   = "codex:x1"
	pFile = "/f/p1.jsonl"
	cFile = "/f/p1/subagents/agent-x.jsonl"
	xFile = "/f/x1.jsonl"
)

var sampleProjects = map[string]ProjectInfo{
	"/w/a":     {Root: "/w/a", Name: "a", Kind: "repo"},
	"/w/b/sub": {Root: "/w/b", Name: "b", Kind: "repo"},
}

// sampleBatch holds three sessions (a Claude Code parent with one subagent
// and a Codex session) and one of every record type.
func sampleBatch() Batch {
	b := Batch{
		File:     FileState{Path: pFile, Agent: model.AgentClaudeCode, SessionID: pID, Size: 900, MtimeMS: 5, CommittedOff: 900, ParserVersion: 1, UnknownTypes: map[string]int{"x": 2}},
		Projects: sampleProjects,
		Sessions: []model.Session{
			sess(pID, "", "/w/a", pFile, base, base+5*60*minute),
			sess(cID, pID, "/w/a", cFile, base+30*minute, base+90*minute),
			sess(xID, "", "/w/b/sub", xFile, base+10*minute, base+4*60*minute),
		},
	}
	add := func(r model.Request) { b.Requests = append(b.Requests, r) }
	add(rq("cc:1", pID, base+5*minute, "opus", 100, 200, 1000, 400))
	first := rq("cc:2", pID, base+65*minute, "opus", 50, 100, 500, 200)
	first.StartedAt, first.DurationMS, first.TTFTMS, first.ThinkingMS = base+64*minute, i64(minute), i64(0), i64(1500)
	add(first)
	adv := rq("cc:2:adv0", pID, base+65*minute, "opus", 1000, 50, 0, 0)
	adv.Kind = model.KindAdvisor
	add(adv)
	h := rq("cc:3", pID, base+70*minute, "haiku", 10, 20, 0, 0)
	h.Origin = model.OriginAutomation
	add(h)
	add(model.Request{ID: "cc:err:1", SessionID: pID, Agent: "claude-code", TS: base + 71*minute, Model: "opus",
		Origin: model.OriginHuman, Kind: model.KindMessage, ErrorType: model.ErrRateLimit, ErrorStatus: 429, SrcOff: 7})
	un := rq("cc:4", pID, base+130*minute, "unpriced", 7, 7, 7, 7)
	un.CostUSD = nil
	add(un)
	sub := rq("cc:5", cID, base+40*minute, "opus", 5, 10, 100, 0)
	sub.Origin = model.OriginSubagent
	add(sub)
	for i := int64(0); i < 4; i++ {
		x := rq("cx:"+string(rune('a'+i)), xID, base+(15+i*60)*minute, "gpt", 300, 30, 900, 0)
		x.ReasoningTokens = 10
		add(x)
	}
	b.Turns = []model.Turn{
		{ID: "cc:t:1", SessionID: pID, Agent: "claude-code", StartedAt: base + 4*minute, DurationMS: i64(60000), Model: "opus", Origin: model.OriginHuman, Ended: model.TurnCompleted, PromptChars: 10, PromptFlags: model.PromptHasPath | model.PromptHasURL, SrcOff: 1},
		{ID: "cc:t:2", SessionID: pID, Agent: "claude-code", StartedAt: base + 64*minute, Model: "opus", Origin: model.OriginHuman, Ended: model.TurnOpen, SrcOff: 2},
		{ID: "cx:t1", SessionID: xID, Agent: "codex", StartedAt: base + 14*minute, DurationMS: i64(9000), TTFTMS: i64(800), Model: "gpt", Origin: model.OriginHuman, Ended: model.TurnCompleted, SrcOff: 3},
	}
	b.Requests[0].TurnID = "cc:t:1"
	b.ToolCalls = []model.ToolCall{
		{ID: "cc:tool:1", SessionID: pID, TurnID: "cc:t:1", TS: base + 6*minute, Name: "Bash", Kind: model.ToolExec, Model: "opus", Origin: model.OriginHuman, OK: bptr(false), Verify: true, GitCommit: true, SrcOff: 4},
		{ID: "cc:tool:2", SessionID: pID, TurnID: "cc:t:1", TS: base + 7*minute, Name: "Read", Kind: model.ToolRead, Model: "opus", Origin: model.OriginHuman, OK: bptr(true), LinesAdded: intp(0), LinesRemoved: intp(3), SrcOff: 5},
		{ID: "cx:tool:1", SessionID: xID, TS: base + 16*minute, Name: "exec", Kind: model.ToolExec, Model: "gpt", Origin: model.OriginHuman, SrcOff: 6},
	}
	b.Events = []model.SessionEvent{
		{ID: "cc:ev:1", SessionID: pID, TS: base + 8*minute, Kind: model.EventCompaction, Data: `{"trigger":"auto"}`, SrcOff: 8},
		{ID: "cc:ev:2", SessionID: cID, TS: base + 45*minute, Kind: model.EventInterrupt, Data: `{"during_tool":true}`, SrcOff: 9},
	}
	b.Reported = []model.ReportedCost{
		{SessionID: pID, Seq: 0, TS: base + 100*minute, Model: "opus", InputTokens: 1200, OutputTokens: 400, CacheReadTokens: 2000, CacheWriteTokens: 700, CostUSD: 1.5, SrcOff: 10},
	}
	b.RateLimits = []model.RateLimit{
		{Agent: "codex", Name: "primary", TS: base + 20*minute, UsedPercent: 12, WindowMinutes: 300, ResetsAt: base + 300*minute, PlanType: "pro"},
	}
	return b
}

// halves splits every record list of b into two batches. Both halves carry
// the sessions and projects, as an adapter re-emits a session it updates.
func halves(b Batch) (Batch, Batch) {
	split := func(n int) int { return n / 2 }
	// The first half saw less of each session: a later start is impossible,
	// but an earlier last record is what an increment looks like.
	early := make([]model.Session, len(b.Sessions))
	for i, ss := range b.Sessions {
		ss.LastAt = ss.StartedAt
		ss.Title = ""
		early[i] = ss
	}
	h1 := Batch{File: b.File, Projects: b.Projects, Sessions: early}
	h1.File.CommittedOff = b.File.CommittedOff / 2
	h2 := Batch{File: b.File, Projects: b.Projects, Sessions: b.Sessions}
	h1.Requests, h2.Requests = b.Requests[:split(len(b.Requests))], b.Requests[split(len(b.Requests)):]
	h1.Turns, h2.Turns = b.Turns[:split(len(b.Turns))], b.Turns[split(len(b.Turns)):]
	h1.ToolCalls, h2.ToolCalls = b.ToolCalls[:split(len(b.ToolCalls))], b.ToolCalls[split(len(b.ToolCalls)):]
	h1.Events, h2.Events = b.Events[:split(len(b.Events))], b.Events[split(len(b.Events)):]
	h1.Reported, h2.Reported = b.Reported[:split(len(b.Reported))], b.Reported[split(len(b.Reported)):]
	h1.RateLimits, h2.RateLimits = b.RateLimits[:split(len(b.RateLimits))], b.RateLimits[split(len(b.RateLimits)):]
	return h1, h2
}

func TestApplyIdempotent(t *testing.T) {
	s := openTest(t)
	s.SetPricer(testPricer)
	b := sampleBatch()
	applyOK(t, s, b)
	first := dump(t, s)
	if first["requests"] == "" || first["rollup_hourly"] == "" || !containsKind(t, s, "unrecorded") {
		t.Fatal("sample batch stored nothing or derived nothing")
	}
	if countRows(t, s, "SELECT prompt_flags FROM turns WHERE id = 'cc:t:1'") != int64(model.PromptHasPath|model.PromptHasURL) ||
		countRows(t, s, "SELECT verify FROM tool_calls WHERE id = 'cc:tool:1'") != 1 ||
		countRows(t, s, "SELECT verify FROM tool_calls WHERE id = 'cc:tool:2'") != 0 {
		t.Fatal("prompt_flags or verify not stored")
	}
	applyOK(t, s, b)
	sameDump(t, "apply twice", first, dump(t, s))
	checkRollups(t, s, "apply twice")

	s2 := openTest(t)
	s2.SetPricer(testPricer)
	h1, h2 := halves(b)
	applyOK(t, s2, h1)
	checkRollups(t, s2, "first half")
	applyOK(t, s2, h2)
	sameDump(t, "halves", first, dump(t, s2))
	checkRollups(t, s2, "halves")
}

// TestRoundTripTTFTAndOutput stores the timing and output fields through Apply and
// RecordRequests and reads them back: a zero stays a zero, nil stays NULL,
// and a replaced record takes the new values.
func TestRoundTripTTFTAndOutput(t *testing.T) {
	s := openTest(t)
	s.SetPricer(testPricer)
	b := sampleBatch()
	applyOK(t, s, b)

	for _, c := range []struct {
		id             string
		ttft, thinking *int64
	}{{"cc:1", nil, nil}, {"cc:2", i64(0), i64(1500)}, {unrecID("p1", "opus", base), nil, nil}} {
		r, ok := requestRow(t, s, c.id)
		if !ok || !eqPtr(r.TTFTMS, c.ttft) || !eqPtr(r.ThinkingMS, c.thinking) {
			t.Errorf("request %s: found %v ttft %s thinking %s, want %s %s", c.id, ok, fmtI(r.TTFTMS), fmtI(r.ThinkingMS),
				fmtI(c.ttft), fmtI(c.thinking))
		}
	}
	if r, _ := requestRow(t, s, unrecID("p1", "opus", base)); r.Kind != model.KindUnrecorded {
		t.Fatalf("derived row = %+v", r)
	}
	tool := func(id string) string {
		return queryText(t, s, "SELECT lines_added, lines_removed, git_commit, pr_create FROM tool_calls WHERE id = ?", id)
	}
	for id, want := range map[string]string{"cc:tool:1": " NULL NULL 1 0\n", "cc:tool:2": " 0 3 0 0\n", "cx:tool:1": " NULL NULL 0 0\n"} {
		if got := tool(id); got != want {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
	}

	// The next read of the file replaces the records with what it says now.
	b.Requests[1].TTFTMS, b.Requests[1].ThinkingMS = i64(700), nil
	b.ToolCalls[1].LinesAdded, b.ToolCalls[1].LinesRemoved, b.ToolCalls[1].PRCreate, b.ToolCalls[1].Exts = intp(4), nil, true, "go,ts"
	applyOK(t, s, b)
	if r, _ := requestRow(t, s, "cc:2"); !eqPtr(r.TTFTMS, i64(700)) || r.ThinkingMS != nil {
		t.Errorf("replaced request: ttft %s thinking %s", fmtI(r.TTFTMS), fmtI(r.ThinkingMS))
	}
	if got := tool("cc:tool:2"); got != " 4 NULL 0 1\n" {
		t.Errorf("replaced cc:tool:2 = %q", got)
	}
	if got := queryText(t, s, "SELECT exts FROM tool_calls WHERE id IN ('cc:tool:1', 'cc:tool:2') ORDER BY id"); got != " NULL\n go,ts\n" {
		t.Errorf("stored extensions = %q", got)
	}

	// Usage recorded without a session file keeps the fields as well.
	ctx := context.Background()
	own := rq("td:1", "claude-code:td", base+3*hourMS, "opus", 10, 10, 0, 0)
	own.Origin, own.TTFTMS, own.ThinkingMS = model.OriginTokenDot, i64(250), i64(0)
	if err := s.RecordRequests(ctx, model.Session{ID: "claude-code:td", Agent: "claude-code", StartedAt: own.TS, LastAt: own.TS},
		[]model.Request{own}); err != nil {
		t.Fatal(err)
	}
	if r, ok := requestRow(t, s, "td:1"); !ok || !eqPtr(r.TTFTMS, i64(250)) || !eqPtr(r.ThinkingMS, i64(0)) {
		t.Errorf("recorded request: ttft %s thinking %s", fmtI(r.TTFTMS), fmtI(r.ThinkingMS))
	}
	checkRollups(t, s, "round trip")
}

// TestRoundTripGenStretch stores the timed generation stretch
// through Apply and RecordRequests and reads it back. Derived rows have none,
// and repricing keeps it.
func TestRoundTripGenStretch(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	s.SetPricer(testPricer)
	b := sampleBatch()
	req := func(id string) *model.Request {
		t.Helper()
		i := slices.IndexFunc(b.Requests, func(r model.Request) bool { return r.ID == id })
		if i < 0 {
			t.Fatalf("no request %s in the sample", id)
		}
		return &b.Requests[i]
	}
	cc, cx := req("cc:2"), req("cx:a")
	cc.GenTokens, cc.GenMS = i64(1200), i64(0)
	cx.GenTokens, cx.GenMS = i64(140), i64(2000)
	applyOK(t, s, b)

	check := func(label string, want map[string][2]*int64) {
		t.Helper()
		for id, w := range want {
			r, ok := requestRow(t, s, id)
			if !ok || !eqPtr(r.GenTokens, w[0]) || !eqPtr(r.GenMS, w[1]) {
				t.Errorf("%s: request %s: found %v gen %s tokens in %s ms, want %s in %s", label, id, ok,
					fmtI(r.GenTokens), fmtI(r.GenMS), fmtI(w[0]), fmtI(w[1]))
			}
		}
	}
	check("apply", map[string][2]*int64{
		"cc:1": {nil, nil}, "cc:2": {i64(1200), i64(0)}, "cx:a": {i64(140), i64(2000)}, unrecID("p1", "opus", base): {nil, nil},
	})

	// The next read of the file replaces the records with what it says now.
	cc.GenTokens, cc.GenMS = nil, nil
	cx.GenMS = i64(1000)
	applyOK(t, s, b)
	check("replace", map[string][2]*int64{"cc:2": {nil, nil}, "cx:a": {i64(140), i64(1000)}})

	// Usage recorded without a session file keeps the stretch as well.
	own := rq("td:1", "claude-code:td", base+3*hourMS, "opus", 10, 300, 0, 0)
	own.Origin, own.GenTokens, own.GenMS = model.OriginTokenDot, i64(300), i64(1500)
	if err := s.RecordRequests(ctx, model.Session{ID: "claude-code:td", Agent: "claude-code", StartedAt: own.TS, LastAt: own.TS},
		[]model.Request{own}); err != nil {
		t.Fatal(err)
	}
	check("record", map[string][2]*int64{"td:1": {i64(300), i64(1500)}})

	if err := s.Reprice(ctx); err != nil {
		t.Fatal(err)
	}
	check("reprice", map[string][2]*int64{
		"cc:2": {nil, nil}, "cx:a": {i64(140), i64(1000)}, "td:1": {i64(300), i64(1500)}, unrecID("p1", "opus", base): {nil, nil},
	})
	checkRollups(t, s, "gen round trip")
}

func containsKind(t *testing.T, s *Store, kind string) bool {
	return countRows(t, s, "SELECT COUNT(*) FROM requests WHERE kind = ?", kind) > 0
}

func TestFileState(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	b := sampleBatch()
	applyOK(t, s, b)
	got, ok, err := s.File(ctx, pFile)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got.Path != pFile || got.CommittedOff != 900 || got.UnknownTypes["x"] != 2 || got.SessionID != pID || got.MissingSince != 0 {
		t.Fatalf("file = %+v", got)
	}
	if _, ok, _ := s.File(ctx, "/nope"); ok {
		t.Fatal("unknown file found")
	}
	if err := s.MarkMissing(ctx, pFile, 77); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetFile(ctx, pFile); err != nil {
		t.Fatal(err)
	}
	files, err := s.Files(ctx)
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	if f := files[0]; f.CommittedOff != 0 || f.MissingSince != 77 || f.Size != 900 {
		t.Fatalf("after reset = %+v", f)
	}
	// An empty session ID round-trips as empty.
	b2 := Batch{File: FileState{Path: "/f/empty.jsonl", Agent: "codex", ParserVersion: 1}}
	applyOK(t, s, b2)
	if f, _, _ := s.File(ctx, "/f/empty.jsonl"); f.SessionID != "" || f.UnknownTypes != nil {
		t.Fatalf("empty file = %+v", f)
	}
}

func TestRateLimitKeepsNewest(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	rl := func(ts int64, pct float64) Batch {
		return Batch{RateLimits: []model.RateLimit{{Agent: "codex", Name: "primary", TS: ts, UsedPercent: pct, WindowMinutes: 300, ResetsAt: ts + 1}}}
	}
	applyOK(t, s, rl(200, 20))
	applyOK(t, s, rl(100, 10)) // older snapshot from another file
	today, err := s.Today(ctx, TodayQuery{Now: base})
	if err != nil {
		t.Fatal(err)
	}
	if len(today.RateLimits) != 1 || today.RateLimits[0].UsedPercent != 20 {
		t.Fatalf("rate limits = %+v", today.RateLimits)
	}
}

func TestRollupInvariant(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	s.SetPricer(testPricer)
	b := sampleBatch()
	applyOK(t, s, b)
	checkRollups(t, s, "apply")

	// Same request ID with changed tokens.
	r := b.Requests[0]
	r.InputTokens, r.OutputTokens = 999, 888
	r.CostUSD = testPricer(r)
	applyOK(t, s, Batch{Requests: []model.Request{r}})
	checkRollups(t, s, "update tokens")

	// Same request ID moved to another hour: the old hour must lose it.
	r.TS = base + 200*minute
	applyOK(t, s, Batch{Requests: []model.Request{r}})
	checkRollups(t, s, "move hour")
	if n := countRows(t, s, "SELECT SUM(input_tokens) FROM rollup_hourly WHERE hour = ? AND model = 'opus' AND kind = 'message' AND origin = 'human'", base); n != 0 {
		t.Fatalf("old hour still has %d input tokens", n)
	}

	// The cwd is remapped to another project; the session moves with it.
	remap := map[string]ProjectInfo{"/w/a": {Root: "/w/other", Name: "other", Kind: "dir"}}
	applyOK(t, s, Batch{Projects: remap, Sessions: []model.Session{b.Sessions[0]}})
	checkRollups(t, s, "remap project")
	var other int64
	if err := s.r.QueryRow("SELECT id FROM projects WHERE root = '/w/other'").Scan(&other); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, s, "SELECT COUNT(*) FROM rollup_hourly WHERE project_id = ?", other); n == 0 {
		t.Fatal("no rollup rows for the new project")
	}

	// A manual mapping is never overwritten by ingest.
	if _, err := s.w.Exec("UPDATE cwd_projects SET manual = 1 WHERE cwd = '/w/a'"); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, Batch{Projects: sampleProjects, Sessions: []model.Session{b.Sessions[0]}})
	if n := countRows(t, s, "SELECT project_id FROM cwd_projects WHERE cwd = '/w/a'"); n != other {
		t.Fatalf("manual mapping overwritten: %d", n)
	}
	checkRollups(t, s, "manual mapping")

	if err := s.ResetFile(ctx, cFile); err != nil {
		t.Fatal(err)
	}
	checkRollups(t, s, "reset subagent file")
	if n := countRows(t, s, "SELECT COUNT(*) FROM sessions WHERE id = ?", cID); n != 0 {
		t.Fatal("subagent session survived reset")
	}
	if err := s.ResetFile(ctx, pFile); err != nil {
		t.Fatal(err)
	}
	checkRollups(t, s, "reset parent file")
	for _, tb := range []string{"requests", "turns", "tool_calls", "session_events", "reported_costs"} {
		if n := countRows(t, s, "SELECT COUNT(*) FROM "+tb+" WHERE session_id = ?", pID); n != 0 {
			t.Fatalf("%s rows of reset session remain: %d", tb, n)
		}
	}
	applyOK(t, s, b)
	checkRollups(t, s, "re-apply")

	s.SetPricer(func(r model.Request) *float64 { return f64(float64(r.InputTokens) / 1000) })
	if err := s.Reprice(ctx); err != nil {
		t.Fatal(err)
	}
	checkRollups(t, s, "reprice")
	if got, _ := requestRow(t, s, "cc:2"); got.CostUSD == nil || *got.CostUSD != 0.05 {
		t.Fatalf("repriced cost = %v", got.CostUSD)
	}

	if _, err := s.w.Exec("DELETE FROM rollup_hourly"); err != nil {
		t.Fatal(err)
	}
	if err := s.RebuildRollups(ctx); err != nil {
		t.Fatal(err)
	}
	checkRollups(t, s, "rebuild")

	// Prune between hours 1 and 2: rollups before the cutoff stay as they were.
	cut := base + 90*minute
	frozenQ := "SELECT hour, agent, model, project_id, origin, kind, requests, cost_usd, input_tokens FROM rollup_hourly WHERE hour < ? ORDER BY 1, 2, 3, 4, 5, 6"
	frozen := queryText(t, s, frozenQ, cut)
	if frozen == "" {
		t.Fatal("nothing before the cutoff")
	}
	if err := s.Prune(ctx, cut); err != nil {
		t.Fatal(err)
	}
	checkRollups(t, s, "prune")
	if n := countRows(t, s, "SELECT COUNT(*) FROM requests WHERE ts < ?", cut); n != 0 {
		t.Fatalf("%d requests before the cutoff survived", n)
	}
	sum, err := s.Summary(ctx, Filter{From: base, To: base + 2*hourMS})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Current.Requests == 0 {
		t.Fatal("pruned history lost from rollup-backed summary")
	}
	// Re-ingesting old data, resetting it, and rebuilding must not touch
	// hours before the cutoff.
	applyOK(t, s, b)
	checkRollups(t, s, "re-apply after prune")
	if err := s.ResetFile(ctx, pFile); err != nil {
		t.Fatal(err)
	}
	checkRollups(t, s, "reset after prune")
	if err := s.RebuildRollups(ctx); err != nil {
		t.Fatal(err)
	}
	checkRollups(t, s, "rebuild after prune")
	if err := s.Reprice(ctx); err != nil {
		t.Fatal(err)
	}
	checkRollups(t, s, "reprice after prune")
	if got := queryText(t, s, frozenQ, cut); got != frozen {
		t.Fatalf("rollups before the cutoff changed:\n%s\nwant\n%s", got, frozen)
	}
	// The cutoff never moves back.
	if err := s.Prune(ctx, base); err != nil {
		t.Fatal(err)
	}
	if ov, _ := s.Overview(ctx); ov.RetentionCutoff != cut {
		t.Fatalf("cutoff = %d, want %d", ov.RetentionCutoff, cut)
	}
}

func queryText(t *testing.T, s *Store, q string, args ...any) string {
	t.Helper()
	rows, err := s.r.Query(q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := ""
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for _, v := range vals {
			out += " " + toText(v)
		}
		out += "\n"
	}
	return out
}

func toText(v any) string {
	if v == nil {
		return "NULL"
	}
	return fmt.Sprint(v)
}

// TestPruneKeepsDerivedRows: a session that spans the cutoff loses early
// requests to pruning; touching it again must not re-derive its rows.
func TestPruneKeepsDerivedRows(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	s.SetPricer(testPricer)
	const sid = "claude-code:span"
	ss := sess(sid, "", "", "/span.jsonl", base, base+3*hourMS)
	late := rq("cc:late", sid, base+3*hourMS, "opus", 10, 10, 10, 0)
	b := Batch{
		Sessions: []model.Session{ss},
		Requests: []model.Request{rq("cc:early", sid, base+10*minute, "opus", 500, 500, 500, 0), late},
		Reported: []model.ReportedCost{{SessionID: sid, TS: base + 4*hourMS, Model: "opus", InputTokens: 600, OutputTokens: 600, CacheReadTokens: 600}},
	}
	applyOK(t, s, b)
	derivedQ := "SELECT " + requestCols + " FROM requests WHERE kind = 'unrecorded' ORDER BY id"
	rollupQ := "SELECT * FROM rollup_hourly ORDER BY 1, 2, 3, 4, 5, 6"
	// The difference is spread over both requests' hours; the early slice
	// goes with the early request, its hour kept in the rollups.
	if n := countRows(t, s, "SELECT COUNT(*) FROM requests WHERE kind = 'unrecorded'"); n != 2 {
		t.Fatalf("%d derived rows before prune, want 2", n)
	}
	if err := s.Prune(ctx, base+2*hourMS); err != nil {
		t.Fatal(err)
	}
	derived := queryText(t, s, derivedQ)
	if n := countRows(t, s, "SELECT COUNT(*) FROM requests WHERE kind = 'unrecorded'"); n != 1 {
		t.Fatalf("%d derived rows after prune, want 1", n)
	}
	rollups := queryText(t, s, rollupQ)

	ss.LastAt = base + 5*hourMS
	applyOK(t, s, Batch{Sessions: []model.Session{ss}, Requests: []model.Request{late}, Reported: b.Reported})
	if got := queryText(t, s, derivedQ); got != derived {
		t.Fatalf("derived rows changed after prune:\n%s\nwant\n%s", got, derived)
	}
	if got := queryText(t, s, rollupQ); got != rollups {
		t.Fatalf("rollups changed after prune:\n%s\nwant\n%s", got, rollups)
	}
	checkRollups(t, s, "touch after prune")
}

// ownershipBatches models a fork: file B (session b, started later) and file
// AA (session aa, same start as a) copy records of file A under their own
// session IDs, with different content.
func ownershipBatches() []Batch {
	const a, aa, bb = "claude-code:a", "claude-code:aa", "claude-code:b"
	mk := func(sid, cwd, file string, start int64, origin model.Origin, scale int64) Batch {
		b := Batch{
			File:     FileState{Path: file, Agent: "claude-code", SessionID: sid, ParserVersion: 1},
			Projects: sampleProjects,
			Sessions: []model.Session{sess(sid, "", cwd, file, start, start+4*hourMS)},
		}
		for i, ts := range []int64{base + 10*minute, base + 70*minute} {
			r := rq(fmt.Sprintf("cc:shared%d", i), sid, ts, "opus", 100*scale, 10*scale, 1000*scale, 50*scale)
			r.Origin, r.TurnID = origin, "cc:t:shared"
			r.CostUSD = testPricer(r)
			b.Requests = append(b.Requests, r)
		}
		b.Turns = []model.Turn{{ID: "cc:t:shared", SessionID: sid, Agent: "claude-code", StartedAt: base + 9*minute,
			DurationMS: i64(1000 * scale), Model: "opus", Origin: origin, Ended: model.TurnCompleted, PromptFlags: int(scale)}}
		b.Requests[0].TTFTMS, b.Requests[0].ThinkingMS = i64(100*scale), i64(10*scale)
		b.ToolCalls = []model.ToolCall{{ID: "cc:tool:shared", SessionID: sid, TurnID: "cc:t:shared", TS: base + 11*minute,
			Name: "Bash", Kind: model.ToolExec, Model: "opus", Origin: origin, OK: bptr(scale == 1), Verify: scale == 1,
			LinesAdded: intp(int(scale)), LinesRemoved: intp(int(2 * scale)), GitCommit: scale == 1, PRCreate: scale != 1}}
		b.Events = []model.SessionEvent{{ID: "cc:ev:shared", SessionID: sid, TS: base + 12*minute, Kind: model.EventInterrupt, Data: fmt.Sprint(scale)}}
		b.Reported = []model.ReportedCost{{SessionID: sid, TS: base + 5*hourMS, Model: "opus", InputTokens: 1000, OutputTokens: 1000}}
		return b
	}
	A := mk(a, "/w/a", "/f/a.jsonl", base, model.OriginHuman, 1)
	B := mk(bb, "/w/b/sub", "/f/b.jsonl", base+2*hourMS, model.OriginAutomation, 2)
	B.Requests = append(B.Requests, rq("cc:own-b", bb, base+3*hourMS, "haiku", 1, 2, 3, 4))
	AA := mk(aa, "/w/b/sub", "/f/aa.jsonl", base, model.OriginAutomation, 3)
	return []Batch{A, B, AA}
}

func TestOwnershipAcrossFiles(t *testing.T) {
	ctx := context.Background()
	bs := ownershipBatches()
	var dumps []map[string]string
	var first *Store
	for _, order := range [][]int{{0, 1, 2}, {2, 1, 0}, {1, 0, 2}, {1, 2, 0}} {
		s := openTest(t)
		s.SetPricer(testPricer)
		for _, i := range order {
			applyOK(t, s, bs[i])
			checkRollups(t, s, fmt.Sprint("order ", order))
		}
		dumps = append(dumps, dump(t, s))
		if first == nil {
			first = s
		}
	}
	for i := 1; i < len(dumps); i++ {
		sameDump(t, fmt.Sprint("order ", i), dumps[0], dumps[i])
	}

	// Session a owns every shared record: earliest start, and smaller ID
	// than aa on the tie. Its content is A's.
	for _, q := range []string{
		"SELECT COUNT(*) FROM requests WHERE id LIKE 'cc:shared%' AND session_id = 'claude-code:a' AND input_tokens = 100",
		"SELECT COUNT(*) FROM requests WHERE id = 'cc:shared0' AND session_id = 'claude-code:a' AND ttft_ms = 100 AND thinking_ms = 10",
		"SELECT COUNT(*) FROM turns WHERE id = 'cc:t:shared' AND session_id = 'claude-code:a' AND duration_ms = 1000 AND prompt_flags = 1",
		"SELECT COUNT(*) FROM tool_calls WHERE id = 'cc:tool:shared' AND session_id = 'claude-code:a' AND ok = 1 AND verify = 1",
		`SELECT COUNT(*) FROM tool_calls WHERE id = 'cc:tool:shared' AND session_id = 'claude-code:a'
			AND lines_added = 1 AND lines_removed = 2 AND git_commit = 1 AND pr_create = 0`,
		"SELECT COUNT(*) FROM session_events WHERE id = 'cc:ev:shared' AND session_id = 'claude-code:a' AND data = '1'",
	} {
		if n := countRows(t, first, q); n == 0 {
			t.Fatalf("not owned by a: %s", q)
		}
	}
	if n := countRows(t, first, "SELECT COUNT(*) FROM requests WHERE session_id = 'claude-code:b' AND kind != 'unrecorded'"); n != 1 {
		t.Fatalf("b holds %d requests, want its own one", n)
	}

	// Resetting the owner and re-reading its file restores the same state.
	if err := first.ResetFile(ctx, "/f/a.jsonl"); err != nil {
		t.Fatal(err)
	}
	checkRollups(t, first, "reset owner")
	applyOK(t, first, bs[0])
	checkRollups(t, first, "re-apply owner")
	sameDump(t, "reset and re-apply owner", dumps[0], dump(t, first))
}

// TestRenameFile moves a session file that its agent compressed: the session
// and its records stay, under the new name, and can be replaced from there.
func TestRenameFile(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	b := Batch{File: FileState{Path: "/c/a.jsonl", Agent: "codex", SessionID: "codex:a"},
		Sessions: []model.Session{{ID: "codex:a", Agent: "codex", StartedAt: base, LastAt: base, FilePath: "/c/a.jsonl"}},
		Requests: []model.Request{rq("cx:1", "codex:a", base, "m", 10, 10, 0, 0)}}
	applyOK(t, s, b)
	if err := s.MarkMissing(ctx, "/c/a.jsonl", base+1); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameFile(ctx, "/c/a.jsonl", "/c/a.jsonl.zst"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.File(ctx, "/c/a.jsonl"); ok {
		t.Error("the old name is still there")
	}
	f, ok, err := s.File(ctx, "/c/a.jsonl.zst")
	if err != nil || !ok || f.MissingSince != 0 || f.SessionID != "codex:a" {
		t.Errorf("renamed file = %+v, %v, %v", f, ok, err)
	}
	if countRows(t, s, "SELECT COUNT(*) FROM requests") != 1 {
		t.Error("renaming lost the request")
	}
	if err := s.ResetFile(ctx, "/c/a.jsonl.zst"); err != nil {
		t.Fatal(err)
	}
	if countRows(t, s, "SELECT COUNT(*) FROM requests") != 0 {
		t.Error("the session does not belong to the renamed file")
	}
}
