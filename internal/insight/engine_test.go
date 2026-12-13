package insight

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

func TestNotEnabled(t *testing.T) {
	f := newFixture(t)
	f.eligible("claude-code:a", model.AgentClaudeCode, 0, day(18, 10, 0))
	r := newFakeRunner()
	e := newEngine(t, f, r, nil)
	for _, v := range []string{"", "false", "no"} {
		if v == "" {
			delete(f.store.settings, settingEnabled)
		} else {
			f.store.set(settingEnabled, v)
		}
		if _, err := e.Start(context.Background(), "UTC", "en"); !errors.Is(err, ErrNotEnabled) {
			t.Fatalf("enabled=%q: Start err = %v, want ErrNotEnabled", v, err)
		}
		st, err := e.Status(context.Background(), "UTC")
		if err != nil || st.Enabled || st.Run != nil || st.Estimate.Sampled != 1 || len(st.CLIs) != 2 {
			t.Fatalf("Status = %+v, %v", st, err)
		}
		p, err := e.Preview(context.Background(), "UTC", "")
		if err != nil || p.SessionID != "claude-code:a" || p.Recipient != "codex" || !strings.Contains(p.Digest, "first prompt of claude-code:a") {
			t.Fatalf("Preview = %+v, %v", p, err)
		}
	}
	if n := len(r.callsCopy()); n != 0 {
		t.Fatalf("runner called %d times", n)
	}
}

func TestStartBadRequest(t *testing.T) {
	f := newFixture(t)
	e := newEngine(t, f, newFakeRunner(), nil)
	if _, err := e.Start(context.Background(), "Mars/Base", "en"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("bad tz: %v", err)
	}
	if _, err := e.Start(context.Background(), "UTC", "fr"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("bad language: %v", err)
	}
	if _, err := e.Preview(context.Background(), "UTC", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty preview: %v", err)
	}
	if _, err := e.Report(context.Background(), "latest"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no report: %v", err)
	}
}

func TestRouting(t *testing.T) {
	f := newFixture(t)
	f.eligible("claude-code:a", model.AgentClaudeCode, 0, day(18, 10, 0))
	f.eligible("codex:b", model.AgentCodex, 0, day(18, 11, 0))
	// allTo checks that one command line read both sessions with the review
	// model and wrote the report with its default model.
	allTo := func(t *testing.T, r *fakeRunner, agent, reviewModel string) {
		t.Helper()
		read := map[string]bool{}
		for _, c := range r.reviewCalls() {
			if c.agent != agent || c.model != reviewModel {
				t.Errorf("review went to %s/%q, want %s/%q", c.agent, c.model, agent, reviewModel)
			}
			for _, id := range []string{"claude-code:a", "codex:b"} {
				if strings.Contains(c.prompt, "first prompt of "+id) {
					read[id] = true
				}
			}
		}
		if !read["claude-code:a"] || !read["codex:b"] {
			t.Errorf("sessions read: %v", read)
		}
		calls := r.callsCopy()
		if last := calls[len(calls)-1]; last.isReview() || last.agent != agent || last.model != "" {
			t.Errorf("synthesis went to %s/%q", last.agent, last.model)
		}
	}
	reset := func() {
		f.store.reviews = map[string]ReviewRow{}
		delete(f.store.settings, settingProvider)
		delete(f.store.settings, settingModel)
	}

	t.Run("default: codex reads every agent's sessions", func(t *testing.T) {
		reset()
		r := newFakeRunner()
		e := newEngine(t, f, r, nil)
		if run := runToEnd(t, e, "en"); run.State != RunDone {
			t.Fatalf("run = %+v", run)
		}
		allTo(t, r, model.AgentCodex, "")
	})

	t.Run("model setting", func(t *testing.T) {
		reset()
		f.store.set(settingModel, "gpt-mini")
		r := newFakeRunner()
		runToEnd(t, newEngine(t, f, r, nil), "en")
		allTo(t, r, model.AgentCodex, "gpt-mini")
	})

	t.Run("effort setting, only where the command line accepts it", func(t *testing.T) {
		reset()
		defer delete(f.store.settings, settingEffort)
		f.store.set(settingEffort, "high")
		r := newFakeRunner()
		runToEnd(t, newEngine(t, f, r, nil), "en")
		calls := r.callsCopy()
		for _, c := range calls {
			if want := map[bool]string{true: "high", false: ""}[c.isReview()]; c.effort != want {
				t.Errorf("effort %q, want %q (review %v)", c.effort, want, c.isReview())
			}
		}
		// max is claude's only: codex gets its own setting.
		f.store.reviews = map[string]ReviewRow{}
		f.store.set(settingEffort, "max")
		r = newFakeRunner()
		runToEnd(t, newEngine(t, f, r, nil), "en")
		for _, c := range r.callsCopy() {
			if c.effort != "" {
				t.Errorf("codex got effort %q", c.effort)
			}
		}
	})

	t.Run("claude chosen: haiku unless set", func(t *testing.T) {
		reset()
		f.store.set(settingProvider, "claude")
		r := newFakeRunner()
		runToEnd(t, newEngine(t, f, r, nil), "en")
		allTo(t, r, model.AgentClaudeCode, "haiku")
	})

	t.Run("codex missing: claude reads them all", func(t *testing.T) {
		reset()
		r := newFakeRunner()
		r.found[model.AgentCodex] = false
		e := newEngine(t, f, r, nil)
		runToEnd(t, e, "en")
		allTo(t, r, model.AgentClaudeCode, "haiku")
		rep, _ := e.Report(context.Background(), "latest")
		if rep.Eligible != 2 || rep.Sampled != 2 {
			t.Fatalf("eligible %d sampled %d", rep.Eligible, rep.Sampled)
		}
	})

	t.Run("the chosen one missing", func(t *testing.T) {
		reset()
		f.store.set(settingProvider, "codex")
		r := newFakeRunner()
		r.found[model.AgentCodex] = false
		run := runToEnd(t, newEngine(t, f, r, nil), "en")
		if run.State != RunFailed || !strings.Contains(run.Error, "codex command line") || len(r.callsCopy()) != 0 {
			t.Fatalf("run = %+v", run)
		}
	})

	t.Run("none found", func(t *testing.T) {
		reset()
		r := newFakeRunner()
		r.found = map[string]bool{}
		e := newEngine(t, f, r, nil)
		run := runToEnd(t, e, "en")
		if run.State != RunFailed || !strings.Contains(run.Error, "command line") || len(r.callsCopy()) != 0 {
			t.Fatalf("run = %+v", run)
		}
		// The preview still shows what would be sent.
		if p, err := e.Preview(context.Background(), "UTC", ""); err != nil || p.Digest == "" {
			t.Fatalf("preview: %+v %v", p, err)
		}
	})
}

// synthInputOf extracts the JSON input from a synthesis prompt.
func synthInputOf(t *testing.T, prompt string) synthInput {
	t.Helper()
	_, rest, _ := strings.Cut(prompt, "<<<INPUT\n")
	body, _, _ := strings.Cut(rest, "\nINPUT>>>")
	var in synthInput
	if err := json.Unmarshal([]byte(body), &in); err != nil {
		t.Fatalf("synthesis input: %v", err)
	}
	return in
}

// One command line reads every session, so the synthesis gets each reading
// whole, whichever agent ran the session.
func TestSynthesisKeepsText(t *testing.T) {
	f := newFixture(t)
	f.eligible("claude-code:a", model.AgentClaudeCode, 0, day(18, 10, 0))
	f.eligible("codex:b", model.AgentCodex, 0, day(18, 11, 0))
	r := newFakeRunner()
	r.respond = func(_ context.Context, c fakeCall) (json.RawMessage, CallUsage, error) {
		if !c.isReview() {
			return synthJSON(), usageOf(0), nil
		}
		id := "claude-code:a"
		if strings.Contains(c.prompt, "first prompt of codex:b") {
			id = "codex:b"
		}
		return reviewJSON("first_try", map[string]BehaviorMark{BehaviorStatesGoal: {Mark: MarkDone, Quote: "first prompt of " + id}}), usageOf(0), nil
	}
	runToEnd(t, newEngine(t, f, r, nil), "en")
	calls := r.callsCopy()
	in := synthInputOf(t, calls[len(calls)-1].prompt)
	if len(in.Sessions) != 2 {
		t.Fatalf("sessions in the synthesis: %d", len(in.Sessions))
	}
	for _, s := range in.Sessions {
		if s.Task == "" || s.Behaviors[BehaviorStatesGoal].Quote == "" || s.Behaviors[BehaviorStatesGoal].Mark != MarkDone || s.Outcome != "first_try" {
			t.Errorf("%s: reading not whole: %+v", s.Agent, s)
		}
	}
}

func TestStatusChoices(t *testing.T) {
	f := newFixture(t)
	hour := testNow.Add(-24 * time.Hour).Truncate(time.Hour).UnixMilli()
	old := testNow.Add(-100 * 24 * time.Hour).Truncate(time.Hour).UnixMilli()
	for _, r := range []struct {
		hour         int64
		agent, model string
		origin, kind string
		n            int
	}{
		{hour, "codex", "gpt-a", "human", "message", 5},
		{hour, "codex", "gpt-b", "human", "message", 9},
		{hour, "codex", "gpt-c", "tokendot", "message", 99}, // TokenDot's own analysis
		{hour, "codex", "unknown", "human", "message", 50},
		{old, "codex", "gpt-old", "human", "message", 99}, // older than 90 days
		{hour, "claude-code", "claude-opus-5-5", "human", "message", 3},
	} {
		f.exec(`INSERT INTO rollup_hourly(hour, agent, model, project_id, origin, kind, requests, errors, input_tokens, output_tokens,
			cache_read_tokens, cache_write_tokens, reasoning_tokens, cost_usd, unpriced_requests) VALUES(?, ?, ?, 0, ?, ?, ?, 0, 0, 0, 0, 0, 0, 0, 0)`,
			r.hour, r.agent, r.model, r.origin, r.kind, r.n)
	}
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("model = \"gpt-b\"\nmodel_reasoning_effort = \"xhigh\"\n[profiles.x]\nmodel = \"no\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := newEngine(t, f, newFakeRunner(), nil).Status(context.Background(), "UTC")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]AgentCLI{}
	for _, c := range st.CLIs {
		got[c.Agent] = c
	}
	cc, cx := got[model.AgentClaudeCode], got[model.AgentCodex]
	if strings.Join(cc.Models, ",") != "haiku,sonnet,opus,fable,claude-opus-5-5" || cc.DefaultModel != "haiku" || len(cc.Efforts) != 5 || cc.DefaultEffort != "" {
		t.Errorf("claude choices %+v", cc)
	}
	if strings.Join(cx.Models, ",") != "gpt-b,gpt-a" || cx.DefaultModel != "gpt-b" || cx.DefaultEffort != "xhigh" || strings.Join(cx.Efforts, ",") != "low,medium,high,xhigh" {
		t.Errorf("codex choices %+v", cx)
	}
}

func TestCaching(t *testing.T) {
	f := newFixture(t)
	f.eligible("claude-code:a", model.AgentClaudeCode, 0, day(18, 10, 0))
	f.eligible("claude-code:b", model.AgentClaudeCode, 0, day(18, 11, 0))
	r := newFakeRunner()
	e := newEngine(t, f, r, nil)
	runToEnd(t, e, "en")
	if n := len(r.reviewCalls()); n != 2 {
		t.Fatalf("first run: %d reviews", n)
	}
	st, _ := e.Status(context.Background(), "UTC")
	if st.Estimate.Cached != 2 || st.Estimate.Calls != 1 {
		t.Fatalf("estimate after first run = %+v", st.Estimate)
	}

	reviews := func() int {
		r.calls = nil
		runToEnd(t, e, "en")
		return len(r.reviewCalls())
	}
	if n := reviews(); n != 0 {
		t.Fatalf("unchanged: %d reviews", n)
	}
	f.exec(`UPDATE sessions SET last_at = last_at + 1 WHERE id = 'claude-code:a'`)
	if n := reviews(); n != 1 {
		t.Fatalf("changed last_at: %d reviews", n)
	}
	f.store.set(settingModel, "gpt-mini")
	if n := reviews(); n != 2 {
		t.Fatalf("changed model: %d reviews", n)
	}
	// A different prompt version gives a different fingerprint.
	s := &sessionRow{lastAt: 5, agent: model.AgentClaudeCode}
	fp := fingerprint(s, model.AgentCodex, "gpt-mini", "")
	if !strings.Contains(fp, "|"+promptVersion+"|") {
		t.Fatalf("fingerprint %q lacks the prompt version", fp)
	}
	f.store.mu.Lock()
	for id, row := range f.store.reviews {
		row.Fingerprint = strings.Replace(row.Fingerprint, "|"+promptVersion+"|", "|old|", 1)
		f.store.reviews[id] = row
	}
	f.store.mu.Unlock()
	if n := reviews(); n != 2 {
		t.Fatalf("changed prompt version: %d reviews", n)
	}
}

func TestReviewFailures(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"a", "b", "c", "d"} {
		f.eligible("claude-code:"+id, model.AgentClaudeCode, 0, day(18, 10, 0)+int64(len(id)))
	}
	failFor := func(ids ...string) func(context.Context, fakeCall) (json.RawMessage, CallUsage, error) {
		return func(_ context.Context, c fakeCall) (json.RawMessage, CallUsage, error) {
			for _, id := range ids {
				if c.isReview() && strings.Contains(c.prompt, "first prompt of claude-code:"+id+"\n") {
					return nil, usageOf(0.002), errors.New("exit status 1")
				}
			}
			return defaultResponse(c)
		}
	}

	t.Run("one fails", func(t *testing.T) {
		f.store.reviews = map[string]ReviewRow{}
		r := newFakeRunner()
		r.respond = failFor("b")
		e := newEngine(t, f, r, nil)
		run := runToEnd(t, e, "en")
		if run.State != RunDone || run.Done != 4 || run.Total != 4 {
			t.Fatalf("run = %+v", run)
		}
		rep, _ := e.Report(context.Background(), run.ReportID)
		if rep.Sampled != 3 || rep.Eligible != 4 || rep.FailedReviews != 1 {
			t.Fatalf("sampled %d eligible %d failed %d", rep.Sampled, rep.Eligible, rep.FailedReviews)
		}
		// The failed call's usage is recorded too.
		if rep.Usage.Calls != 5 {
			t.Fatalf("calls = %d", rep.Usage.Calls)
		}
	})

	t.Run("half fail is still a report", func(t *testing.T) {
		f.store.reviews = map[string]ReviewRow{}
		r := newFakeRunner()
		r.respond = failFor("a", "b")
		if run := runToEnd(t, newEngine(t, f, r, nil), "en"); run.State != RunDone {
			t.Fatalf("run = %+v", run)
		}
	})

	t.Run("more than half fail", func(t *testing.T) {
		f.store.reviews = map[string]ReviewRow{}
		f.store.reports = map[string]ReportRow{}
		r := newFakeRunner()
		r.respond = failFor("a", "b", "c")
		e := newEngine(t, f, r, nil)
		run := runToEnd(t, e, "en")
		if run.State != RunFailed || !strings.Contains(run.Error, "3 of 4") {
			t.Fatalf("run = %+v", run)
		}
		for _, c := range r.callsCopy() {
			if !c.isReview() {
				t.Fatal("synthesis called after the run failed")
			}
		}
		if len(f.store.reports) != 0 {
			t.Fatal("report saved")
		}
	})

	t.Run("timeout", func(t *testing.T) {
		f.store.reviews = map[string]ReviewRow{}
		r := newFakeRunner()
		r.respond = func(ctx context.Context, c fakeCall) (json.RawMessage, CallUsage, error) {
			if c.isReview() && strings.Contains(c.prompt, "claude-code:a\n") {
				<-ctx.Done()
				return nil, CallUsage{}, ctx.Err()
			}
			return defaultResponse(c)
		}
		e := newEngine(t, f, r, nil)
		e.reviewTimeout = 20 * time.Millisecond
		run := runToEnd(t, e, "en")
		if run.State != RunDone {
			t.Fatalf("run = %+v", run)
		}
		rep, _ := e.Report(context.Background(), run.ReportID)
		if rep.Sampled != 3 {
			t.Fatalf("sampled = %d", rep.Sampled)
		}
	})

	t.Run("synthesis fails", func(t *testing.T) {
		f.store.reviews = map[string]ReviewRow{}
		r := newFakeRunner()
		r.respond = func(_ context.Context, c fakeCall) (json.RawMessage, CallUsage, error) {
			if !c.isReview() {
				return json.RawMessage(`{"highlights": "not a list"}`), usageOf(0), nil
			}
			return defaultResponse(c)
		}
		run := runToEnd(t, newEngine(t, f, r, nil), "en")
		if run.State != RunFailed || !strings.Contains(run.Error, "writing the report") {
			t.Fatalf("run = %+v", run)
		}
	})
}

func TestInvalidReviewOutputs(t *testing.T) {
	cases := map[string]string{
		"not json":          `nope`,
		"not an object":     `[1, 2]`,
		"wrong type":        `{"outcome": "first_try", "behaviors": ["states_goal"]}`,
		"missing outcome":   `{"task": "x", "behaviors": {}}`,
		"missing behaviors": `{"task": "x", "outcome": "rework"}`,
	}
	for name, raw := range cases {
		if _, err := parseReview(json.RawMessage(raw), nil); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestCancel(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"a", "b", "c"} {
		f.eligible("claude-code:"+id, model.AgentClaudeCode, 0, day(18, 10, 0)+int64(len(id)))
	}
	base := runtime.NumGoroutine()
	r := newFakeRunner()
	started := make(chan struct{}, 10)
	r.respond = func(ctx context.Context, c fakeCall) (json.RawMessage, CallUsage, error) {
		started <- struct{}{}
		<-ctx.Done()
		return nil, CallUsage{}, ctx.Err()
	}
	e := newEngine(t, f, r, nil)
	e.workers = 2
	consent(t, e)
	if _, err := e.Start(context.Background(), "UTC", "en"); err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := e.Start(context.Background(), "UTC", "en"); !errors.Is(err, ErrBusy) {
		t.Fatalf("second Start: %v", err)
	}
	e.Cancel()
	e.Wait()
	st, _ := e.Status(context.Background(), "UTC")
	if st.Run == nil || st.Run.State != RunCancelled || st.Run.Error != "" {
		t.Fatalf("run = %+v", st.Run)
	}
	if len(f.store.reports) != 0 {
		t.Fatal("report saved after cancel")
	}
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > base {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			t.Fatalf("goroutines %d > %d\n%s", runtime.NumGoroutine(), base, buf[:runtime.Stack(buf, true)])
		}
		time.Sleep(5 * time.Millisecond)
	}
	// A new run can start after the cancelled one.
	r.respond = nil
	if run := runToEnd(t, e, "en"); run.State != RunDone {
		t.Fatalf("next run = %+v", run)
	}
}

func TestProgress(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"a", "b", "c"} {
		f.eligible("claude-code:"+id, model.AgentClaudeCode, 0, day(18, 10, 0)+int64(len(id)))
	}
	e := newEngine(t, f, newFakeRunner(), nil)

	fast, stopFast := e.Subscribe()
	defer stopFast()
	slow, stopSlow := e.Subscribe() // never read during the run
	defer stopSlow()

	var events []Run
	done := make(chan struct{})
	go func() {
		defer close(done)
		for r := range fast {
			events = append(events, r)
			if r.State != RunRunning {
				return
			}
		}
	}()
	runDone := make(chan Run)
	go func() { runDone <- runToEnd(t, e, "en") }()
	select {
	case <-runDone:
	case <-time.After(5 * time.Second):
		t.Fatal("run blocked by a slow subscriber")
	}
	<-done
	if events[0].State != RunRunning || events[0].Step != "sampling" {
		t.Fatalf("first event %+v", events[0])
	}
	steps := map[string]bool{}
	maxDone := 0
	for _, ev := range events {
		steps[ev.Step] = true
		maxDone = max(maxDone, ev.Done)
	}
	last := events[len(events)-1]
	if !steps["reviewing"] || !steps["writing"] || maxDone != 3 || last.State != RunDone || last.ReportID == "" || last.Total != 3 {
		t.Fatalf("events %+v", events)
	}
	// The slow subscriber ends up with the final state as its newest event.
	var lastSlow Run
	n := len(slow)
	if n == 0 || n > subBuffer {
		t.Fatalf("slow subscriber holds %d events", n)
	}
	for range n {
		lastSlow = <-slow
	}
	if lastSlow.State != RunDone {
		t.Fatalf("slow subscriber's last event %+v", lastSlow)
	}
	stopSlow()
	if _, ok := <-slow; ok {
		t.Fatal("channel open after unsubscribe")
	}
}

func TestIDsUniqueAndSortable(t *testing.T) {
	f := newFixture(t)
	f.eligible("claude-code:a", model.AgentClaudeCode, 0, day(18, 10, 0))
	e := newEngine(t, f, newFakeRunner(), nil)
	r1 := runToEnd(t, e, "en")
	r2 := runToEnd(t, e, "zh")
	if r1.ReportID == r2.ReportID || !(r1.ReportID < r2.ReportID) || !strings.HasPrefix(r1.ReportID, "r-") {
		t.Fatalf("ids %q %q", r1.ReportID, r2.ReportID)
	}
	list, _ := e.Reports(context.Background())
	if len(list) != 2 {
		t.Fatalf("reports %+v", list)
	}
	latest, err := e.Report(context.Background(), "latest")
	if err != nil || latest.Language != "zh" {
		t.Fatalf("latest = %+v %v", latest.ID, err)
	}
}

func TestEstimateOverhead(t *testing.T) {
	f := newFixture(t)
	f.eligible("claude-code:a", model.AgentClaudeCode, 0, day(18, 10, 0))
	f.eligible("codex:b", model.AgentCodex, 0, day(18, 11, 0))
	r := newFakeRunner()
	e := newEngine(t, f, r, nil)
	st, err := e.Status(context.Background(), "UTC")
	if err != nil {
		t.Fatal(err)
	}
	p, _ := e.plan(context.Background(), time.UTC, config{sample: 12}, e.clis(context.Background()))
	var prompts int64
	for _, it := range p.items {
		prompts += estimateTokens(reviewPrompt(it.d.text))
	}
	synth := estimateTokens(synthesisPromptText) + 2000 + 2*350
	// Two reviews and a synthesis, all by codex.
	want := prompts + synth + 3*callOverheadCodex
	if st.Estimate.Calls != 3 || st.Estimate.InputTokens != want {
		t.Fatalf("estimate %+v, want %d input tokens", st.Estimate, want)
	}
	// Without codex, claude does all three.
	r.mu.Lock()
	r.found[model.AgentCodex] = false
	r.mu.Unlock()
	st, _ = e.Status(context.Background(), "UTC")
	p, _ = e.plan(context.Background(), time.UTC, config{sample: 12}, e.clis(context.Background()))
	prompts = 0
	for _, it := range p.items {
		prompts += estimateTokens(reviewPrompt(it.d.text))
	}
	want = prompts + synth + 3*callOverheadClaude
	if st.Estimate.Calls != 3 || st.Estimate.InputTokens != want {
		t.Fatalf("claude only: %+v, want %d", st.Estimate, want)
	}
}

func TestConsent(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.eligible("claude-code:a", model.AgentClaudeCode, 0, day(18, 10, 0))
	r := newFakeRunner()
	r.found = map[string]bool{model.AgentClaudeCode: true} // codex not installed yet
	e := newEngine(t, f, r, nil)
	consentOf := func() Consent {
		t.Helper()
		st, err := e.Status(ctx, "UTC")
		if err != nil {
			t.Fatal(err)
		}
		return st.Consent
	}

	if c := consentOf(); c.OK || c.Recipient != "claude" || c.Scope != ScopeAll {
		t.Fatalf("before confirming: %+v", c)
	}
	if _, err := e.Start(ctx, "UTC", "en"); !errors.Is(err, ErrConsent) {
		t.Fatalf("Start without consent: %v", err)
	}
	for _, bad := range [][2]string{{"codex", ScopeAll}, {"claude", ScopeSample}} {
		if err := e.Confirm(ctx, bad[0], bad[1]); !errors.Is(err, ErrStale) {
			t.Errorf("Confirm(%v) = %v, want ErrStale", bad, err)
		}
	}
	if err := e.Confirm(ctx, "claude", ScopeAll); err != nil {
		t.Fatal(err)
	}
	if c := consentOf(); !c.OK {
		t.Fatalf("after confirming: %+v", c)
	}

	// Narrowing to a sample keeps the consent; widening back needs a new one.
	f.store.set(settingSample, "8")
	if c := consentOf(); !c.OK || c.Scope != ScopeSample {
		t.Fatalf("narrowed to a sample: %+v", c)
	}
	if err := e.Confirm(ctx, "claude", ScopeSample); err != nil {
		t.Fatal(err)
	}
	f.store.set(settingSample, "all")
	if c := consentOf(); c.OK {
		t.Fatalf("widened after consenting to a sample: %+v", c)
	}
	if err := e.Confirm(ctx, "claude", ScopeAll); err != nil {
		t.Fatal(err)
	}

	// Installing codex moves "default" to it: another company would receive
	// the sessions, so the consent no longer holds.
	r.mu.Lock()
	r.found[model.AgentCodex] = true
	r.mu.Unlock()
	if c := consentOf(); c.OK || c.Recipient != "codex" {
		t.Fatalf("after codex appeared: %+v", c)
	}
	if _, err := e.Start(ctx, "UTC", "en"); !errors.Is(err, ErrConsent) {
		t.Fatalf("Start after the recipient changed: %v", err)
	}
	if n := len(r.callsCopy()); n != 0 {
		t.Fatalf("runner called %d times without consent", n)
	}
}

func TestPreviewListsEverySession(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.eligible("claude-code:a", model.AgentClaudeCode, 0, day(18, 10, 0))
	f.eligible("codex:b", model.AgentCodex, 0, day(18, 11, 0))
	e := newEngine(t, f, newFakeRunner(), nil)

	p, err := e.Preview(ctx, "UTC", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Sessions) != 2 || p.Scope != ScopeAll || p.Recipient != "codex" {
		t.Fatalf("preview = %+v", p)
	}
	first := p.Sessions[0]
	if p.SessionID != first.SessionID || first.Chars != len([]rune(p.Digest)) || first.Cached {
		t.Fatalf("shown %s, first %+v, digest %d chars", p.SessionID, first, len([]rune(p.Digest)))
	}
	other := p.Sessions[1]
	q, err := e.Preview(ctx, "UTC", other.SessionID)
	if err != nil || q.SessionID != other.SessionID || !strings.Contains(q.Digest, "first prompt of "+other.SessionID) {
		t.Fatalf("Preview(%s) = %+v, %v", other.SessionID, q, err)
	}
	if _, err := e.Preview(ctx, "UTC", "claude-code:elsewhere"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Preview of a session outside the run: %v", err)
	}

	// After a run both have current reviews: they are listed as not sent
	// again, and the first one is shown.
	runToEnd(t, e, "en")
	p, err = e.Preview(ctx, "UTC", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range p.Sessions {
		if !s.Cached {
			t.Errorf("%s not marked cached after a run", s.SessionID)
		}
	}
	if p.SessionID != p.Sessions[0].SessionID {
		t.Errorf("shown %s, want the first session", p.SessionID)
	}
}

func TestDeleteData(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.eligible("claude-code:a", model.AgentClaudeCode, 0, day(18, 10, 0))
	e := newEngine(t, f, newFakeRunner(), nil)
	if run := runToEnd(t, e, "en"); run.State != RunDone {
		t.Fatalf("run = %+v", run)
	}
	st, _ := e.Status(ctx, "UTC")
	if st.Stored.Reviews != 1 || st.Stored.Reports != 1 || st.Run == nil {
		t.Fatalf("stored after a run = %+v, run %v", st.Stored, st.Run)
	}
	if err := e.DeleteData(ctx); err != nil {
		t.Fatal(err)
	}
	st, _ = e.Status(ctx, "UTC")
	if st.Stored != (Stored{}) || st.Run != nil {
		t.Fatalf("after delete: stored %+v, run %v", st.Stored, st.Run)
	}

	// A run in progress would write new results: deleting waits for it.
	r := newFakeRunner()
	started := make(chan struct{}, 4)
	r.respond = func(ctx context.Context, c fakeCall) (json.RawMessage, CallUsage, error) {
		started <- struct{}{}
		<-ctx.Done()
		return nil, CallUsage{}, ctx.Err()
	}
	e = newEngine(t, f, r, nil)
	consent(t, e)
	if _, err := e.Start(ctx, "UTC", "en"); err != nil {
		t.Fatal(err)
	}
	<-started
	if err := e.DeleteData(ctx); !errors.Is(err, ErrBusy) {
		t.Fatalf("DeleteData during a run: %v", err)
	}
	e.Cancel()
	e.Wait()
}
