package insight

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/detect"
	"github.com/710leo/tokendot/internal/model"
)

func f64(v float64) *float64 { return &v }

func show(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func metricByID(t *testing.T, list []RuleMetric, id string) RuleMetric {
	t.Helper()
	for _, m := range list {
		if m.ID == id {
			return m
		}
	}
	t.Fatalf("metric %s missing from %+v", id, list)
	return RuleMetric{}
}

func eqPtr(p *float64, want *float64) bool {
	if p == nil || want == nil {
		return p == nil && want == nil
	}
	return math.Abs(*p-*want) < 1e-9
}

// reportFixture builds two current human sessions, one previous one, and an
// automation session running alongside the first.
func reportFixture(t *testing.T) *fixture {
	f := newFixture(t)
	a, b := "claude-code:a", "claude-code:b"
	f.eligible(a, model.AgentClaudeCode, 1, day(18, 10, 0))
	f.eligible(b, model.AgentClaudeCode, 2, day(19, 10, 0))
	f.turn("cc:t:a3", a, day(18, 10, 20), 10_000, "human", "interrupted")
	f.event("ia", a, day(18, 10, 20)+10_000, "interrupt")
	f.session(b+"/agent-1", model.AgentClaudeCode, b, 2, day(19, 10, 1), day(19, 10, 2), "/x")

	c := "claude-code:c"
	f.session(c, model.AgentClaudeCode, "", 0, day(18, 9, 59), day(18, 10, 30), "/c")
	f.turn("cc:t:c1", c, day(18, 9, 59), 26*60_000, "automation", "completed")
	f.exec(`INSERT INTO requests(id, session_id, agent, ts, model, origin, kind, input_tokens, output_tokens, cache_read_tokens,
		cache_write_tokens, cost_usd, src_off) VALUES('c-r', ?, 'claude-code', ?, 'm2', 'automation', 'message', 10, 5, 80, 5, 0.4, 0)`, c, day(18, 10, 0))
	// TokenDot's own usage is left out of the metrics.
	f.session("claude-code:tokendot-insight-r-1", model.AgentClaudeCode, "", 0, day(18, 12, 0), day(18, 12, 0), "")
	f.exec(`INSERT INTO requests(id, session_id, agent, ts, model, origin, kind, input_tokens, output_tokens, cost_usd, src_off)
		VALUES('own', 'claude-code:tokendot-insight-r-1', 'claude-code', ?, 'm3', 'tokendot', 'message', 99999, 9, 5.0, 0)`, day(18, 12, 0))

	f.eligible("claude-code:p", model.AgentClaudeCode, 1, day(10, 10, 0))
	return f
}

func TestReportAssembly(t *testing.T) {
	f := reportFixture(t)
	// A report of an earlier period and one of the same period; only the
	// first counts as previous.
	cur, _ := windows(testNow, testNow.Location())
	prevRep := Report{ID: "r-1", To: cur.to - 86400_000, Dimensions: []Dimension{{ID: DimPrompting, Behaviors: []BehaviorStat{{ID: BehaviorStatesGoal, Done: 4, Applicable: 6}}}}}
	sameRep := Report{ID: "r-2", To: cur.to, Dimensions: []Dimension{{ID: DimPrompting, Behaviors: []BehaviorStat{{ID: BehaviorStatesGoal, Done: 9, Applicable: 9}}}}}
	for i, r := range []Report{prevRep, sameRep} {
		b, _ := json.Marshal(r)
		f.store.reports[r.ID] = ReportRow{ReportMeta: ReportMeta{ID: r.ID, To: r.To, CreatedAt: int64(i + 1)}, Body: string(b)}
	}

	ff := &fakeFindings{res: detect.Result{Findings: []detect.Finding{{
		ID: detect.ToolFailureLoop, Hit: true, State: detect.StateNew,
		Metric: detect.Metric{Unit: "count", Values: []*float64{nil, nil, f64(2), f64(3)}},
	}}}}
	var synthPrompt string
	r := newFakeRunner()
	r.respond = func(_ context.Context, c fakeCall) (json.RawMessage, CallUsage, error) {
		if c.isReview() {
			if strings.Contains(c.prompt, "claude-code:a\n") {
				return reviewJSON("first_try", map[string]BehaviorMark{
					BehaviorStatesGoal: {Mark: MarkDone, Quote: "  “first prompt of claude-code:a”  "},
				}), usageOf(0.01), nil
			}
			return reviewJSON("rework", map[string]BehaviorMark{
				BehaviorStatesGoal: {Mark: MarkNot, Quote: "should be dropped"},
				BehaviorIterates:   {Mark: MarkPartial, Quote: "words the user never wrote"},
			}), usageOf(0.01), nil
		}
		synthPrompt = c.prompt
		raw := `{
			"highlights": ["h1", "  ", "h2", "h3", "h4"],
			"autonomy_level": 9,
			"dimensions": [
				{"id": "speed", "verdict": "ok", "reason": "x"},
				{"id": "prompting", "verdict": "weak", "reason": "openers lack anchors"},
				{"id": "prompting", "verdict": "ok", "reason": "duplicate"},
				{"id": "context", "verdict": "great", "reason": "bad verdict"},
				{"id": "tooling", "verdict": "costly", "reason": "r"}, {"id": "iteration", "verdict": "ok", "reason": "r"},
				{"id": "workflow", "verdict": "ok", "reason": "r"}, {"id": "quality", "verdict": "one_habit", "reason": "r"},
				{"id": "autonomy", "verdict": "ok", "reason": "r"}
			],
			"suggestions": [
				{"text": "s1", "dimension": "prompting", "metric": "opener_without_anchor"},
				{"text": "s2", "dimension": "nowhere", "metric": "states_goal"},
				{"text": "s3", "dimension": "quality", "metric": "made_up_metric"},
				{"text": "", "dimension": "quality", "metric": "states_goal"},
				{"text": "s4", "dimension": "context", "metric": "cache_rebuild"},
				{"text": "s5", "dimension": "tooling", "metric": "cache_read_share"},
				{"text": "s6", "dimension": "workflow", "metric": "closes_loop"},
				{"text": "s7", "dimension": "workflow", "metric": "closes_loop"}
			]
		}`
		return json.RawMessage(raw), usageOf(0.05), nil
	}
	// claude reads and writes here, so the recorded usage is on claude-code sessions.
	f.store.set(settingProvider, "claude")
	e := newEngine(t, f, r, ff)
	run := runToEnd(t, e, "zh")
	if run.State != RunDone {
		t.Fatalf("run %+v", run)
	}
	rep, err := e.Report(context.Background(), "latest")
	if err != nil {
		t.Fatal(err)
	}

	if rep.From != cur.from || rep.To != cur.to || rep.Language != "zh" || rep.Eligible != 2 || rep.Sampled != 2 || rep.Reviewer != "claude-code/fake-model" {
		t.Fatalf("header %+v", rep)
	}
	if !strings.Contains(synthPrompt, "Simplified Chinese") {
		t.Error("synthesis prompt does not ask for Chinese")
	}

	// Dimensions: eight, in order, with the program's numbers.
	if len(rep.Dimensions) != 8 {
		t.Fatalf("%d dimensions", len(rep.Dimensions))
	}
	for i, d := range rep.Dimensions {
		if d.ID != dimensionIDs[i] || len(d.Metrics) != len(dimensionMetrics[d.ID]) || len(d.Behaviors) != len(dimensionBehaviors[d.ID]) {
			t.Fatalf("dimension %d: %+v", i, d)
		}
	}
	want := map[string][2]string{
		DimPrompting: {VerdictWeak, "openers lack anchors"}, DimContext: {"", "bad verdict"}, DimTooling: {VerdictCostly, "r"},
		DimKnowledge: {"", ""}, DimQuality: {VerdictOneHabit, "r"},
	}
	for _, d := range rep.Dimensions {
		if w, ok := want[d.ID]; ok && (d.Verdict != w[0] || d.Reason != w[1]) {
			t.Errorf("%s: %q %q, want %q", d.ID, d.Verdict, d.Reason, w)
		}
	}
	if rep.Autonomy.Level != 5 || strings.Join(rep.Highlights, ",") != "h1,h2,h3" {
		t.Errorf("level %d highlights %q", rep.Autonomy.Level, rep.Highlights)
	}
	var sugg []string
	for _, s := range rep.Suggestions {
		sugg = append(sugg, s.Text+":"+s.Metric)
	}
	if strings.Join(sugg, ",") != "s1:opener_without_anchor,s3:,s4:cache_rebuild,s5:cache_read_share,s6:closes_loop" {
		t.Errorf("suggestions %v", sugg)
	}

	// Rule metrics, current and previous.
	all := map[string]RuleMetric{}
	for _, d := range rep.Dimensions {
		for _, m := range d.Metrics {
			all[m.ID] = m
		}
	}
	checks := []struct {
		id        string
		unit      string
		cur, prev *float64
	}{
		{detect.ToolFailureLoop, "count", f64(3), f64(2)}, // from Findings
		{detect.ContextPressure, "count", f64(0), f64(0)}, // from the fallback engine
		{detect.CacheRebuild, "count", f64(0), f64(0)},
		{detect.OpenerWithoutAnchor, "percent", nil, nil},
		{MetricTopModelShare, "percent", f64(60), f64(100)},
		{MetricCacheReadShare, "percent", f64(80), f64(80)},
		{MetricSubagentSessions, "percent", f64(50), f64(0)},
		{MetricInterruptedTurns, "percent", f64(20), f64(0)},
		{MetricConcurrentMedian, "count", f64(1), f64(0)},
	}
	for _, c := range checks {
		m := all[c.id]
		if m.ID != c.id || m.Unit != c.unit || !eqPtr(m.Current, c.cur) || !eqPtr(m.Previous, c.prev) {
			t.Errorf("%s = %s cur %v prev %v; want %s %v %v", c.id, m.Unit, show(m.Current), show(m.Previous), c.unit, show(c.cur), show(c.prev))
		}
	}
	auto := rep.Autonomy.Metrics
	for _, c := range []struct {
		id        string
		cur, prev float64
	}{
		{MetricInterruptRate, 20, 0}, {MetricTurnP50, 30_000, 45_000}, {MetricTurnP99, 60_000, 60_000}, {MetricHumanTurnsPerSess, 2.5, 2},
	} {
		m := metricByID(t, auto, c.id)
		if !eqPtr(m.Current, &c.cur) || !eqPtr(m.Previous, &c.prev) {
			t.Errorf("%s cur %v prev %v; want %v %v", c.id, show(m.Current), show(m.Previous), c.cur, c.prev)
		}
	}

	// Behaviors, in sampling order (a has a signal, so it comes first).
	var goal, iter BehaviorStat
	for _, d := range rep.Dimensions {
		for _, b := range d.Behaviors {
			switch b.ID {
			case BehaviorStatesGoal:
				goal = b
			case BehaviorIterates:
				iter = b
			}
		}
	}
	if len(goal.Marks) != 2 || goal.Marks[0].SessionID != "claude-code:a" || goal.Marks[0].Mark != MarkDone ||
		goal.Marks[0].Quote != "first prompt of claude-code:a" || goal.Marks[0].Title != "title of claude-code:a" ||
		goal.Marks[1].Mark != MarkNot || goal.Marks[1].Quote != "" || goal.Done != 1 || goal.Applicable != 2 {
		t.Errorf("states_goal %+v", goal)
	}
	if goal.PrevDone == nil || *goal.PrevDone != 4 || *goal.PrevApplicable != 6 {
		t.Errorf("previous %v %v", goal.PrevDone, goal.PrevApplicable)
	}
	if iter.Marks[1].Mark != MarkPartial || iter.Marks[1].Quote != "" || iter.Done != 0 || iter.Applicable != 1 {
		t.Errorf("iterates %+v", iter)
	}
	if rep.Outcomes["first_try"] != 1 || rep.Outcomes["rework"] != 1 || rep.Outcomes["abandoned"] != 0 || len(rep.Outcomes) != 5 {
		t.Errorf("outcomes %v", rep.Outcomes)
	}

	// Usage: two reviews and the synthesis.
	if rep.Usage.Calls != 3 || rep.Usage.InputTokens != 318 || rep.Usage.OutputTokens != 60 || math.Abs(rep.Usage.CostUSD-0.07) > 1e-9 {
		t.Errorf("usage %+v", rep.Usage)
	}
	recs := f.store.recordedCopy()
	if len(recs) != 3 {
		t.Fatalf("%d RecordRequests calls", len(recs))
	}
	seen := map[string]bool{}
	for _, rc := range recs {
		if rc.session.ID != "claude-code:tokendot-insight-"+run.ID || rc.session.Agent != model.AgentClaudeCode || len(rc.requests) != 1 {
			t.Fatalf("recorded %+v", rc)
		}
		q := rc.requests[0]
		if q.SessionID != rc.session.ID || q.Origin != model.OriginTokenDot || q.Kind != model.KindMessage || q.TS != testNow.UnixMilli() ||
			q.Model != "fake-model" || q.InputTokens != 100 || q.CacheReadTokens != 5 || q.CacheWriteTokens != 1 || q.CostUSD == nil || seen[q.ID] {
			t.Fatalf("request %+v", q)
		}
		seen[q.ID] = true
	}
	// The second review's stored body has the validated marks.
	row := f.store.reviews["claude-code:b"]
	var stored Review
	json.Unmarshal([]byte(row.Body), &stored)
	if stored.Behaviors[BehaviorIterates].Quote != "" || row.Reviewer != "claude-code/fake-model" || row.CostUSD != 0.01 {
		t.Errorf("stored review %+v", row)
	}
}

func TestParseReviewValidation(t *testing.T) {
	prompts := []string{"Please refactor the parser in internal/adapter; keep the API the same.", strings.Repeat("长", 200)}
	raw := `{
		"task": "  refactor  ",
		"outcome": "great",
		"rework_cause": "aliens",
		"verification": "maybe",
		"behaviors": {
			"states_goal": {"mark": "done", "quote": "Please refactor the parser"},
			"gives_scope": {"mark": "partial", "quote": "keep the API the same"},
			"gives_example": {"mark": "done", "quote": "an example I made up"},
			"iterates": {"mark": "sometimes", "quote": "Please"},
			"aligns_first": {"mark": "not", "quote": "Please refactor"},
			"gives_done_criteria": {"mark": "done", "quote": "` + strings.Repeat("长", 150) + `"},
			"unknown_behavior": {"mark": "done", "quote": "x"}
		}
	}`
	r, err := parseReview(json.RawMessage(raw), prompts)
	if err != nil {
		t.Fatal(err)
	}
	if r.Task != "refactor" || r.Outcome != "unclear" || r.ReworkCause != "none" || r.Verification != "not_applicable" {
		t.Errorf("enums %+v", r)
	}
	if len(r.Behaviors) != len(behaviorIDs) {
		t.Fatalf("%d behaviors", len(r.Behaviors))
	}
	if _, ok := r.Behaviors["unknown_behavior"]; ok {
		t.Error("unknown behavior kept")
	}
	check := func(id, mark, quote string) {
		if b := r.Behaviors[id]; b.Mark != mark || b.Quote != quote {
			t.Errorf("%s = %+v, want %s %q", id, b, mark, quote)
		}
	}
	check(BehaviorStatesGoal, MarkDone, "Please refactor the parser")
	check(BehaviorGivesScope, MarkPartial, "keep the API the same")
	check(BehaviorGivesExample, MarkDone, "") // invented
	check(BehaviorIterates, MarkNA, "")       // bad mark
	check(BehaviorAlignsFirst, MarkNot, "")   // no quote for "not"
	check(BehaviorGivesDoneCrit, MarkDone, strings.Repeat("长", 120))
	check(BehaviorClosesLoop, MarkNA, "") // missing
}

func TestParseSynthesisRequired(t *testing.T) {
	for name, raw := range map[string]string{
		"garbage":           `{{`,
		"no dimensions":     `{"highlights": [], "autonomy_level": 2, "suggestions": []}`,
		"no autonomy level": `{"highlights": [], "dimensions": [], "suggestions": []}`,
		"wrong type":        `{"highlights": [], "autonomy_level": "high", "dimensions": [], "suggestions": []}`,
	} {
		if _, err := parseSynthesis(json.RawMessage(raw), nil); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	s, err := parseSynthesis(json.RawMessage(`{"highlights": [], "autonomy_level": 0, "dimensions": [], "suggestions": []}`), nil)
	if err != nil || s.level != 1 {
		t.Fatalf("level %d %v", s.level, err)
	}
}

func TestRecorderPricesUnreportedCost(t *testing.T) {
	f := newFixture(t)
	e := newEngine(t, f, newFakeRunner(), nil)
	rec := &recorder{e: e, runID: "r-9", started: testNow}
	cost := rec.record(context.Background(), model.AgentCodex, CallUsage{Model: "gpt-5", InputTokens: 1_000_000})
	if cost == nil || *cost <= 0 {
		t.Fatalf("cost %v", cost)
	}
	if rec.record(context.Background(), model.AgentCodex, CallUsage{}) != nil {
		t.Fatal("empty usage priced")
	}
	recs := f.store.recordedCopy()
	if len(recs) != 1 || recs[0].session.ID != "codex:tokendot-insight-r-9" || recs[0].requests[0].ID != "codex:tokendot-insight-r-9:1" {
		t.Fatalf("recorded %+v", recs)
	}
	if u := rec.usage(); u.Calls != 2 || u.InputTokens != 1_000_000 || u.CostUSD != *cost {
		t.Fatalf("usage %+v", u)
	}
}

func TestSynthesisPromptLanguage(t *testing.T) {
	for _, lang := range Languages {
		if languageNames[lang] == "" {
			t.Errorf("%s has no name for the model", lang)
		}
	}
	for lang, want := range map[string]string{"en": "in English.", "zh": "in Simplified Chinese.", "zh-Hant": "in Traditional Chinese as written in Taiwan.", "ja": "in Japanese.", "ko": "in Korean."} {
		if p := synthesisPrompt(lang, []byte("{}")); !strings.Contains(p, "suggestion text "+want) {
			t.Errorf("%s: prompt does not ask for %q", lang, want)
		}
	}
}
