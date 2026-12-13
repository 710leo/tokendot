package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/710leo/tokendot/internal/ingest"
	"github.com/710leo/tokendot/internal/insight"
	"github.com/710leo/tokendot/internal/store"
)

// fakeInsight records its arguments and returns canned results.
type fakeInsight struct {
	mu  sync.Mutex
	err error

	status  insight.Status
	preview insight.Preview
	run     insight.Run
	reports []store.ReportMeta
	report  insight.Report

	calls       []string
	gotTZ       string
	gotLanguage string
	gotID       string

	ch           chan insight.Run
	unsubscribed chan struct{}
}

func newFakeInsight() *fakeInsight {
	return &fakeInsight{ch: make(chan insight.Run, 4), unsubscribed: make(chan struct{})}
}

func (f *fakeInsight) record(call string) func() {
	f.mu.Lock()
	f.calls = append(f.calls, call)
	return f.mu.Unlock
}

func (f *fakeInsight) Status(_ context.Context, tz string) (insight.Status, error) {
	defer f.record("Status")()
	f.gotTZ = tz
	return f.status, f.err
}

func (f *fakeInsight) Preview(_ context.Context, tz, session string) (insight.Preview, error) {
	defer f.record("Preview")()
	f.gotTZ, f.gotID = tz, session
	return f.preview, f.err
}

func (f *fakeInsight) Confirm(_ context.Context, recipient, scope string) error {
	defer f.record("Confirm " + recipient + " " + scope)()
	return f.err
}

func (f *fakeInsight) DeleteData(context.Context) error {
	defer f.record("DeleteData")()
	return f.err
}

func (f *fakeInsight) Start(_ context.Context, tz, language string) (insight.Run, error) {
	defer f.record("Start")()
	f.gotTZ, f.gotLanguage = tz, language
	return f.run, f.err
}

func (f *fakeInsight) Cancel() { f.record("Cancel")() }

func (f *fakeInsight) Reports(context.Context) ([]store.ReportMeta, error) {
	defer f.record("Reports")()
	return f.reports, f.err
}

func (f *fakeInsight) Report(_ context.Context, id string) (insight.Report, error) {
	defer f.record("Report")()
	f.gotID = id
	return f.report, f.err
}

func (f *fakeInsight) Subscribe() (<-chan insight.Run, func()) {
	var once sync.Once
	return f.ch, func() { once.Do(func() { close(f.unsubscribed) }) }
}

func (f *fakeInsight) callList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func newInsightHandler(fi *fakeInsight) http.Handler {
	d := testDeps(newFakeStore())
	if fi != nil {
		d.Insight = fi
	}
	return New(d)
}

func post(h http.Handler, target, body string) *httptest.ResponseRecorder {
	return serve(h, request(http.MethodPost, target, strings.NewReader(body)))
}

func TestInsightStatus(t *testing.T) {
	fi := newFakeInsight()
	fi.status = insight.Status{
		Enabled:  true,
		CLIs:     []insight.AgentCLI{{Agent: "claude-code", Found: true, Path: "/bin/claude", Version: "2.1"}},
		Run:      &insight.Run{ID: "r1", State: insight.RunRunning, Step: "reviewing", Done: 3, Total: 12},
		Estimate: insight.Estimate{Eligible: 40, Sampled: 12, Cached: 5, Calls: 8, InputTokens: 90000},
	}
	h := newInsightHandler(fi)

	w := get(h, "/api/v1/insight/status?tz=Asia/Shanghai")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if fi.gotTZ != "Asia/Shanghai" {
		t.Errorf("tz = %q", fi.gotTZ)
	}
	if got := decode[insight.Status](t, w); !reflect.DeepEqual(got, fi.status) {
		t.Errorf("body = %+v", got)
	}

	fi.status = insight.Status{}
	w = get(h, "/api/v1/insight/status")
	if fi.gotTZ != "" || !strings.Contains(w.Body.String(), `"clis":[]`) || !strings.Contains(w.Body.String(), `"run":null`) {
		t.Errorf("tz %q, body %s", fi.gotTZ, w.Body)
	}
}

func TestInsightPreview(t *testing.T) {
	fi := newFakeInsight()
	fi.preview = insight.Preview{SessionID: "cc:a", Title: "t", Agent: "claude-code", Recipient: "claude", Digest: "USER: hi", Redacted: 2,
		Scope: insight.ScopeAll, Sessions: []insight.PreviewSession{{SessionID: "cc:a", Title: "t", Agent: "claude-code", Project: "p", Chars: 8}}}
	h := newInsightHandler(fi)
	w := get(h, "/api/v1/insight/preview?tz=Europe/Berlin&session=cc:a")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if fi.gotTZ != "Europe/Berlin" || fi.gotID != "cc:a" {
		t.Errorf("tz = %q, session = %q", fi.gotTZ, fi.gotID)
	}
	if got := decode[insight.Preview](t, w); !reflect.DeepEqual(got, fi.preview) {
		t.Errorf("body = %+v", got)
	}

	fi.preview = insight.Preview{}
	w = get(h, "/api/v1/insight/preview")
	if fi.gotID != "" || !strings.Contains(w.Body.String(), `"sessions":[]`) {
		t.Errorf("session %q, body %s", fi.gotID, w.Body)
	}
}

func TestInsightConsent(t *testing.T) {
	fi := newFakeInsight()
	fi.status = insight.Status{Consent: insight.Consent{OK: true, Recipient: "codex", Scope: insight.ScopeAll}}
	h := newInsightHandler(fi)
	w := post(h, "/api/v1/insight/consent", `{"tz":"UTC","recipient":"codex","scope":"all"}`)
	if w.Code != http.StatusOK || !reflect.DeepEqual(decode[insight.Status](t, w).Consent, fi.status.Consent) {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if calls := fi.callList(); len(calls) != 2 || calls[0] != "Confirm codex all" || calls[1] != "Status" {
		t.Errorf("calls = %v", calls)
	}
	for _, body := range []string{`{"recipient":"gemini","scope":"all"}`, `{"recipient":"codex","scope":"most"}`, `{"recipient":"codex"}`, `{"scope":"all"}`, `{"recipient":"codex","scope":"all","tz":"Mars/Base"}`} {
		wantError(t, post(h, "/api/v1/insight/consent", body), http.StatusBadRequest, codeBadRequest)
	}

	fi.err = fmt.Errorf("%w: moved on", insight.ErrStale)
	wantError(t, post(h, "/api/v1/insight/consent", `{"recipient":"codex","scope":"all"}`), http.StatusConflict, codeStale)
}

func TestStartReportNeedsConsent(t *testing.T) {
	fi := newFakeInsight()
	fi.err = insight.ErrConsent
	wantError(t, post(newInsightHandler(fi), "/api/v1/reports", `{"tz":"UTC","language":"en"}`), http.StatusConflict, codeConsentRequired)
}

func TestDeleteInsightData(t *testing.T) {
	fi := newFakeInsight()
	fi.status = insight.Status{Stored: insight.Stored{}}
	h := newInsightHandler(fi)
	w := serve(h, request(http.MethodDelete, "/api/v1/insight/data?tz=UTC", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if calls := fi.callList(); len(calls) != 2 || calls[0] != "DeleteData" || calls[1] != "Status" {
		t.Errorf("calls = %v", calls)
	}
}

func TestStartReport(t *testing.T) {
	fi := newFakeInsight()
	fi.run = insight.Run{ID: "r2", State: insight.RunRunning, Step: "sampling", Total: 12}
	h := newInsightHandler(fi)

	w := post(h, "/api/v1/reports", `{"tz":"Asia/Shanghai","language":"zh"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if fi.gotTZ != "Asia/Shanghai" || fi.gotLanguage != "zh" {
		t.Errorf("tz %q language %q", fi.gotTZ, fi.gotLanguage)
	}
	if got := decode[insight.Run](t, w); got != fi.run {
		t.Errorf("body = %+v", got)
	}

	// tz is optional.
	if w := post(h, "/api/v1/reports", `{"language":"en"}`); w.Code != http.StatusOK || fi.gotTZ != "" || fi.gotLanguage != "en" {
		t.Errorf("status %d tz %q language %q", w.Code, fi.gotTZ, fi.gotLanguage)
	}
	// Every interface language can be asked for.
	for _, lang := range []string{"zh-Hant", "ja", "ko"} {
		if w := post(h, "/api/v1/reports", `{"language":"`+lang+`"}`); w.Code != http.StatusOK || fi.gotLanguage != lang {
			t.Errorf("%s: status %d language %q", lang, w.Code, fi.gotLanguage)
		}
	}
}

func TestInsightCancel(t *testing.T) {
	fi := newFakeInsight()
	fi.status = insight.Status{Enabled: true, Run: &insight.Run{ID: "r3", State: insight.RunCancelled}}
	h := newInsightHandler(fi)
	w := post(h, "/api/v1/insight/cancel?tz=Asia/Tokyo", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if got := fi.callList(); !reflect.DeepEqual(got, []string{"Cancel", "Status"}) {
		t.Errorf("calls = %v, want Cancel then Status", got)
	}
	if fi.gotTZ != "Asia/Tokyo" {
		t.Errorf("tz = %q", fi.gotTZ)
	}
	if got := decode[insight.Status](t, w); got.Run == nil || got.Run.State != insight.RunCancelled {
		t.Errorf("body = %s", w.Body)
	}
}

func TestReports(t *testing.T) {
	fi := newFakeInsight()
	h := newInsightHandler(fi)

	w := get(h, "/api/v1/reports")
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Errorf("empty list: %d %s", w.Code, w.Body)
	}
	fi.reports = []store.ReportMeta{{ID: "b", From: 3, To: 4, CreatedAt: 5}, {ID: "a", From: 1, To: 2, CreatedAt: 3}}
	if got := decode[[]store.ReportMeta](t, get(h, "/api/v1/reports")); !reflect.DeepEqual(got, fi.reports) {
		t.Errorf("list = %+v", got)
	}

	cur, prev, done, appl := 0.4, 0.3, 2, 5
	fi.report = insight.Report{
		ID: "b", From: 3, To: 4, CreatedAt: 5, Language: "en", Eligible: 30, Sampled: 12, Reviewer: "claude-code/opus",
		Highlights: []string{"one", "two", "three"},
		Autonomy:   insight.Autonomy{Level: 3, Metrics: []insight.RuleMetric{{ID: "m", Unit: "percent", Current: &cur, Previous: &prev}}},
		Dimensions: []insight.Dimension{{
			ID: insight.DimPrompting, Verdict: insight.VerdictWeak, Reason: "r",
			Metrics: []insight.RuleMetric{{ID: "x", Unit: "count"}},
			Behaviors: []insight.BehaviorStat{{
				ID: insight.BehaviorStatesGoal, Done: 2, Applicable: 5, PrevDone: &done, PrevApplicable: &appl,
				Marks: []insight.SessionMark{{SessionID: "cc:a/b", Title: "t", Mark: insight.MarkDone, Quote: "q"}},
			}},
		}},
		Suggestions: []insight.Suggestion{{Text: "s", Dimension: insight.DimPrompting, Metric: "x"}},
		Outcomes:    map[string]int{"first_try": 4},
		Usage:       insight.RunUsage{Calls: 9, InputTokens: 100, OutputTokens: 10, CostUSD: 0.5},
	}
	for _, id := range []string{"latest", "b"} {
		w := get(h, "/api/v1/reports/"+id)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status %d %s", id, w.Code, w.Body)
		}
		if fi.gotID != id {
			t.Errorf("id = %q, want %q", fi.gotID, id)
		}
		if got := decode[insight.Report](t, w); !reflect.DeepEqual(got, fi.report) {
			t.Errorf("%s: body = %+v", id, got)
		}
	}
}

func TestReportNormalization(t *testing.T) {
	fi := newFakeInsight()
	h := newInsightHandler(fi)

	body := get(h, "/api/v1/reports/latest").Body.String()
	for _, s := range []string{`"highlights":[]`, `"dimensions":[]`, `"suggestions":[]`, `"outcomes":{}`, `"autonomy":{"level":0,"metrics":[]}`} {
		if !strings.Contains(body, s) {
			t.Errorf("empty report lacks %s: %s", s, body)
		}
	}

	fi.report = insight.Report{Dimensions: []insight.Dimension{{ID: insight.DimContext, Behaviors: []insight.BehaviorStat{{ID: insight.BehaviorIterates}}}}}
	var got struct {
		Dimensions []map[string]json.RawMessage `json:"dimensions"`
	}
	if err := json.Unmarshal(get(h, "/api/v1/reports/x").Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	d := got.Dimensions[0]
	if string(d["metrics"]) != "[]" || !strings.Contains(string(d["behaviors"]), `"marks":[]`) {
		t.Errorf("dimension = metrics %s behaviors %s", d["metrics"], d["behaviors"])
	}
	// The engine's own report is left untouched.
	if fi.report.Dimensions[0].Metrics != nil || fi.report.Dimensions[0].Behaviors[0].Marks != nil {
		t.Error("normalization wrote into the engine's report")
	}
}

func TestInsightValidation(t *testing.T) {
	fi := newFakeInsight()
	h := newInsightHandler(fi)

	wantError(t, get(h, "/api/v1/insight/status?tz=Mars/Base"), http.StatusBadRequest, codeBadRequest, "tz")
	wantError(t, get(h, "/api/v1/insight/preview?tz=Mars/Base"), http.StatusBadRequest, codeBadRequest, "tz")
	wantError(t, post(h, "/api/v1/insight/cancel?tz=Mars/Base", ""), http.StatusBadRequest, codeBadRequest, "tz")
	for body, word := range map[string]string{
		`{"tz":"UTC"}`:                     "language",
		`{"language":""}`:                  "language",
		`{"language":"fr"}`:                "language",
		`{"language":"ZH"}`:                "language",
		`{"language":"zh-TW"}`:             "language",
		`{"language":"zh","tz":"Nowhere"}`: "tz",
		`{"language":1}`:                   "JSON",
		``:                                 "empty",
	} {
		wantError(t, post(h, "/api/v1/reports", body), http.StatusBadRequest, codeBadRequest, word)
	}
	if calls := fi.callList(); len(calls) != 0 {
		t.Errorf("engine called for invalid requests: %v", calls)
	}
	// The Origin rule covers the new POSTs too.
	r := request(http.MethodPost, "/api/v1/reports", strings.NewReader(`{"language":"zh"}`))
	r.Header.Set("Origin", "http://evil.example")
	wantError(t, serve(h, r), http.StatusForbidden, codeForbidden)
}

func TestInsightUnavailable(t *testing.T) {
	h := newInsightHandler(nil)
	for _, r := range []*http.Request{
		request(http.MethodGet, "/api/v1/insight/status", nil),
		request(http.MethodGet, "/api/v1/insight/preview", nil),
		request(http.MethodPost, "/api/v1/insight/cancel", nil),
		request(http.MethodPost, "/api/v1/reports", strings.NewReader(`{"language":"zh"}`)),
		request(http.MethodGet, "/api/v1/reports", nil),
		request(http.MethodGet, "/api/v1/reports/latest", nil),
	} {
		w := serve(h, r)
		if w.Code != http.StatusNotImplemented {
			t.Errorf("%s %s: status %d", r.Method, r.URL.Path, w.Code)
			continue
		}
		wantError(t, w, http.StatusNotImplemented, codeNotImplemented)
	}
}

func TestInsightErrors(t *testing.T) {
	errNotEnabled := errors.New("model analysis is turned off")
	errBusy := errors.New("a run is already in progress")
	errBadReq := errors.New("no sessions to sample")

	fi := newFakeInsight()
	h := newInsightHandler(fi)

	// Not wired: internal.
	fi.err = errNotEnabled
	wantError(t, post(h, "/api/v1/reports", `{"language":"zh"}`), http.StatusInternalServerError, codeInternal)

	oldNE, oldBusy, oldBR := IsNotEnabled, IsBusy, IsBadRequest
	IsNotEnabled = func(err error) bool { return errors.Is(err, errNotEnabled) }
	IsBusy = func(err error) bool { return errors.Is(err, errBusy) }
	IsBadRequest = func(err error) bool { return errors.Is(err, errBadReq) }
	t.Cleanup(func() { IsNotEnabled, IsBusy, IsBadRequest = oldNE, oldBusy, oldBR })
	useStoreErrors(t)

	fi.err = errNotEnabled
	wantError(t, post(h, "/api/v1/reports", `{"language":"zh"}`), http.StatusConflict, codeNotEnabled, "turned off")
	fi.err = errBusy
	wantError(t, post(h, "/api/v1/reports", `{"language":"zh"}`), http.StatusConflict, codeBusy, "in progress")
	fi.err = errBadReq
	wantError(t, post(h, "/api/v1/reports", `{"language":"zh"}`), http.StatusBadRequest, codeBadRequest, "no sessions")
	fi.err = errNotFound
	wantError(t, get(h, "/api/v1/reports/latest"), http.StatusNotFound, codeNotFound)
	fi.err = errors.New("exec: claude: permission denied at /secret")
	w := get(h, "/api/v1/insight/preview")
	wantError(t, w, http.StatusInternalServerError, codeInternal)
	if strings.Contains(w.Body.String(), "secret") {
		t.Errorf("internal error leaked: %s", w.Body)
	}
}

func TestEventsCarryInsight(t *testing.T) {
	ing := newFakeIngest()
	fi := newFakeInsight()
	d := testDeps(newFakeStore())
	d.Ingest = ing
	d.Insight = fi
	ctx, cancel := context.WithCancel(context.Background())
	c, _ := startSSE(t, New(d), ctx)

	if kind, _ := c.event(t); kind != "ingest" {
		t.Fatalf("first event %q", kind)
	}
	run := insight.Run{ID: "r9", State: insight.RunRunning, Step: "writing", Done: 12, Total: 12}
	fi.ch <- run
	kind, data := c.rawEvent(t)
	var got insight.Run
	if err := json.Unmarshal([]byte(data), &got); err != nil {
		t.Fatal(err)
	}
	if kind != "insight" || got != run {
		t.Errorf("event %q %+v", kind, got)
	}

	// Ingest events still flow alongside.
	ing.ch <- ingest.Event{Kind: ingest.EventChanged}
	if kind, _ := c.event(t); kind != "changed" {
		t.Errorf("ingest event %q", kind)
	}

	cancel()
	waitClosed(t, ing.unsubscribed, "ingest unsubscribe")
	waitClosed(t, fi.unsubscribed, "insight unsubscribe")
}

func TestEventsEndWhenInsightCloses(t *testing.T) {
	ing := newFakeIngest()
	fi := newFakeInsight()
	d := testDeps(newFakeStore())
	d.Ingest = ing
	d.Insight = fi
	c, _ := startSSE(t, New(d), context.Background())
	c.event(t)
	close(fi.ch)
	c.waitEnd(t)
	waitClosed(t, ing.unsubscribed, "ingest unsubscribe")
	waitClosed(t, fi.unsubscribed, "insight unsubscribe")
}

func TestInsightSettings(t *testing.T) {
	st := newFakeStore()
	h := New(testDeps(st))

	valid := `{"insight_enabled":"true","insight_sample":"30","insight_provider":"claude",` +
		`"insight_review_model":"haiku","retention_months":"120","language":"","theme":"dark"}`
	w := serve(h, request(http.MethodPut, "/api/v1/settings", strings.NewReader(valid)))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	want := map[string]string{
		"insight_enabled": "true", "insight_sample": "30", "insight_provider": "claude",
		"insight_review_model": "haiku", "retention_months": "120", "language": "", "theme": "dark",
	}
	if got := decode[map[string]string](t, w); !reflect.DeepEqual(got, want) {
		t.Errorf("response = %v", got)
	}
	for _, body := range []string{`{"insight_sample":"4","retention_months":"1","language":"en","theme":"light","insight_enabled":"false"}`, `{"insight_sample":"all"}`} {
		if w := serve(h, request(http.MethodPut, "/api/v1/settings", strings.NewReader(body))); w.Code != http.StatusOK {
			t.Errorf("%s: status %d %s", body, w.Code, w.Body)
		}
	}

	before := map[string]string{}
	for k, v := range st.settings {
		before[k] = v
	}
	for body, key := range map[string]string{
		`{"insight_enabled":"yes"}`:                "insight_enabled",
		`{"insight_enabled":""}`:                   "insight_enabled",
		`{"insight_review_effort":"turbo"}`:        "insight_review_effort",
		`{"insight_provider":"gemini"}`:            "insight_provider",
		`{"insight_sample":"3"}`:                   "insight_sample",
		`{"insight_sample":"31"}`:                  "insight_sample",
		`{"insight_sample":"12.5"}`:                "insight_sample",
		`{"retention_months":"0"}`:                 "retention_months",
		`{"retention_months":"121"}`:               "retention_months",
		`{"retention_months":""}`:                  "retention_months",
		`{"language":"fr"}`:                        "language",
		`{"theme":"auto"}`:                         "theme",
		`{"theme":"dark","insight_sample":"99"}`:   "insight_sample",
		`{"insight_review_model":"x","bogus":"1"}`: "bogus",
	} {
		w := serve(h, request(http.MethodPut, "/api/v1/settings", strings.NewReader(body)))
		wantError(t, w, http.StatusBadRequest, codeBadRequest, key)
	}
	if !reflect.DeepEqual(st.settings, before) {
		t.Errorf("rejected requests changed settings: %v, want %v", st.settings, before)
	}
}
