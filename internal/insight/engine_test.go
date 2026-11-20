package insight

import (
	"context"
	"encoding/json"
	"errors"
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
		p, err := e.Preview(context.Background(), "UTC")
		if err != nil || p.SessionID != "claude-code:a" || p.Recipient != "claude" || !strings.Contains(p.Digest, "first prompt of claude-code:a") {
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
	if _, err := e.Preview(context.Background(), "UTC"); !errors.Is(err, ErrNotFound) {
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

	t.Run("both found", func(t *testing.T) {
		r := newFakeRunner()
		e := newEngine(t, f, r, nil)
		f.store.set(settingModelCodex, "gpt-mini")
		defer delete(f.store.settings, settingModelCodex)
		if run := runToEnd(t, e, "en"); run.State != RunDone {
			t.Fatalf("run = %+v", run)
		}
		got := map[string]fakeCall{}
		for _, c := range r.reviewCalls() {
			switch {
			case strings.Contains(c.prompt, "first prompt of claude-code:a"):
				got["a"] = c
			case strings.Contains(c.prompt, "first prompt of codex:b"):
				got["b"] = c
			}
		}
		if got["a"].agent != model.AgentClaudeCode || got["a"].model != "haiku" {
			t.Errorf("claude session went to %s/%s", got["a"].agent, got["a"].model)
		}
		if got["b"].agent != model.AgentCodex || got["b"].model != "gpt-mini" {
			t.Errorf("codex session went to %s/%s", got["b"].agent, got["b"].model)
		}
		calls := r.callsCopy()
		last := calls[len(calls)-1]
		if last.isReview() || last.agent != model.AgentClaudeCode || last.model != "" {
			t.Errorf("synthesis went to %s/%q", last.agent, last.model)
		}
	})

	t.Run("claude model setting and default codex model", func(t *testing.T) {
		f.store.reviews = map[string]ReviewRow{}
		r := newFakeRunner()
		e := newEngine(t, f, r, nil)
		f.store.set(settingModelClaude, "sonnet")
		defer delete(f.store.settings, settingModelClaude)
		runToEnd(t, e, "en")
		for _, c := range r.reviewCalls() {
			want := map[string]string{model.AgentClaudeCode: "sonnet", model.AgentCodex: ""}[c.agent]
			if c.model != want {
				t.Errorf("%s review model = %q, want %q", c.agent, c.model, want)
			}
		}
	})

	t.Run("codex missing", func(t *testing.T) {
		f.store.reviews = map[string]ReviewRow{}
		r := newFakeRunner()
		r.found[model.AgentCodex] = false
		e := newEngine(t, f, r, nil)
		runToEnd(t, e, "en")
		for _, c := range r.callsCopy() {
			if c.agent == model.AgentCodex || strings.Contains(c.prompt, "first prompt of codex:b") {
				t.Fatalf("codex session read: %+v", c.agent)
			}
		}
		rep, _ := e.Report(context.Background(), "latest")
		if rep.Eligible != 1 || rep.Sampled != 1 {
			t.Fatalf("eligible %d sampled %d", rep.Eligible, rep.Sampled)
		}
	})

	t.Run("claude missing: synthesis goes to codex", func(t *testing.T) {
		f.store.reviews = map[string]ReviewRow{}
		r := newFakeRunner()
		r.found[model.AgentClaudeCode] = false
		e := newEngine(t, f, r, nil)
		runToEnd(t, e, "en")
		calls := r.callsCopy()
		for _, c := range calls {
			if c.agent != model.AgentCodex {
				t.Fatalf("call to %s", c.agent)
			}
		}
		if calls[len(calls)-1].isReview() {
			t.Fatal("no synthesis call")
		}
	})

	t.Run("none found", func(t *testing.T) {
		r := newFakeRunner()
		r.found = map[string]bool{}
		e := newEngine(t, f, r, nil)
		run := runToEnd(t, e, "en")
		if run.State != RunFailed || !strings.Contains(run.Error, "command line") || len(r.callsCopy()) != 0 {
			t.Fatalf("run = %+v", run)
		}
		// The preview still shows what would be sent.
		if p, err := e.Preview(context.Background(), "UTC"); err != nil || p.Digest == "" {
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

func TestCrossVendor(t *testing.T) {
	f := newFixture(t)
	f.eligible("claude-code:a", model.AgentClaudeCode, 0, day(18, 10, 0))
	f.eligible("codex:b", model.AgentCodex, 0, day(18, 11, 0))
	respond := func(_ context.Context, c fakeCall) (json.RawMessage, CallUsage, error) {
		if !c.isReview() {
			return synthJSON(), usageOf(0), nil
		}
		who := "a"
		if c.agent == model.AgentCodex {
			who = "b"
		}
		return reviewJSON("first_try", map[string]BehaviorMark{
			BehaviorStatesGoal: {Mark: MarkDone, Quote: "first prompt of " + map[string]string{"a": "claude-code:a", "b": "codex:b"}[who]},
		}), usageOf(0), nil
	}
	for _, cross := range []bool{false, true} {
		f.store.reviews = map[string]ReviewRow{}
		if cross {
			f.store.set(settingCrossVendor, "true")
		}
		r := newFakeRunner()
		r.respond = respond
		e := newEngine(t, f, r, nil)
		runToEnd(t, e, "en")
		calls := r.callsCopy()
		in := synthInputOf(t, calls[len(calls)-1].prompt)
		for _, s := range in.Sessions {
			hasText := s.Task != "" && s.Behaviors[BehaviorStatesGoal].Quote != ""
			wantText := s.Agent == model.AgentClaudeCode || cross
			if hasText != wantText {
				t.Errorf("cross=%v %s: text present %v, want %v (%+v)", cross, s.Agent, hasText, wantText, s)
			}
			if s.Behaviors[BehaviorStatesGoal].Mark != MarkDone || s.Outcome != "first_try" {
				t.Errorf("enumerations lost: %+v", s)
			}
		}
		if strings.Contains(calls[len(calls)-1].prompt, "first prompt of codex:b") != cross {
			t.Errorf("cross=%v: codex quote in the synthesis prompt", cross)
		}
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
	f.store.set(settingModelClaude, "sonnet")
	if n := reviews(); n != 2 {
		t.Fatalf("changed model: %d reviews", n)
	}
	// A different prompt version gives a different fingerprint.
	s := &sessionRow{lastAt: 5, agent: model.AgentClaudeCode}
	fp := fingerprint(s, "sonnet")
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
	p, _ := e.plan(context.Background(), time.UTC, config{sample: 12, reviewModel: map[string]string{}}, e.clis(context.Background()))
	var prompts int64
	for _, it := range p.items {
		prompts += estimateTokens(reviewPrompt(it.d.text))
	}
	synth := estimateTokens(synthesisPromptText) + 2000 + 2*350
	// Two reviews (one per command line) and a synthesis by claude.
	want := prompts + synth + callOverheadClaude + callOverheadCodex + callOverheadClaude
	if st.Estimate.Calls != 3 || st.Estimate.InputTokens != want {
		t.Fatalf("estimate %+v, want %d input tokens", st.Estimate, want)
	}
	// Without claude, codex writes the report.
	r.mu.Lock()
	r.found[model.AgentClaudeCode] = false
	r.mu.Unlock()
	st, _ = e.Status(context.Background(), "UTC")
	p, _ = e.plan(context.Background(), time.UTC, config{sample: 12, reviewModel: map[string]string{}}, e.clis(context.Background()))
	prompts = 0
	for _, it := range p.items {
		prompts += estimateTokens(reviewPrompt(it.d.text))
	}
	want = prompts + estimateTokens(synthesisPromptText) + 2000 + 350 + 2*callOverheadCodex
	if st.Estimate.Calls != 2 || st.Estimate.InputTokens != want {
		t.Fatalf("codex only: %+v, want %d", st.Estimate, want)
	}
}
