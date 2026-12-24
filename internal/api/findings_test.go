package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/detect"
)

// fakeFindings records its arguments and returns a canned result.
type fakeFindings struct {
	err    error
	result detect.Result
	habits detect.Habits
	scan   detect.Scan

	calls     int
	gotQuery  detect.Query
	gotHabits detect.HabitQuery
	gotScan   detect.ScanQuery
	gotID     string
	gotState  string
	gotReason string
}

func (f *fakeFindings) Findings(_ context.Context, q detect.Query) (detect.Result, error) {
	f.calls++
	f.gotQuery = q
	return f.result, f.err
}

func (f *fakeFindings) SetState(_ context.Context, id, state, reason string, q detect.Query) (detect.Result, error) {
	f.calls++
	f.gotID, f.gotState, f.gotReason, f.gotQuery = id, state, reason, q
	return f.result, f.err
}

func (f *fakeFindings) Habits(_ context.Context, q detect.HabitQuery) (detect.Habits, error) {
	f.calls++
	f.gotHabits = q
	return f.habits, f.err
}

func (f *fakeFindings) Scan(_ context.Context, q detect.ScanQuery) (detect.Scan, error) {
	f.calls++
	f.gotScan = q
	return f.scan, f.err
}

func (f *fakeFindings) Adopt(_ context.Context, id string, q detect.Query) (detect.Result, error) {
	f.calls++
	f.gotID, f.gotQuery = id, q
	return f.result, f.err
}

func newFindingsHandler(ff *fakeFindings) http.Handler {
	d := testDeps(newFakeStore())
	if ff != nil {
		d.Findings = ff
	}
	return New(d)
}

func postState(h http.Handler, target, body string) *httptest.ResponseRecorder {
	return serve(h, request(http.MethodPost, target, strings.NewReader(body)))
}

func TestFindingsGet(t *testing.T) {
	v := 3.0
	base := 1.5
	ff := &fakeFindings{result: detect.Result{
		From: 10, To: 20,
		Findings: []detect.Finding{{
			ID: detect.CacheRebuild, Category: detect.CategoryCost, State: detect.StateAdopted, Hit: true,
			Metric:   detect.Metric{Unit: "count", Values: []*float64{nil, &v}},
			Impact:   detect.Impact{Kind: detect.ImpactConfirmed, USD: 4.2},
			Params:   map[string]float64{"n": 3},
			Labels:   map[string]string{"model": "m"},
			Evidence: []detect.Evidence{{SessionID: "cc:a/b", Turn: 2, Value: 1}},
			Baseline: &base, AdoptedAt: 5,
		}},
		Good: []detect.Good{{ID: detect.GoodVerifiedEdits, Params: map[string]float64{"share": 0.9}}},
	}}
	h := newFindingsHandler(ff)

	w := get(h, "/api/v1/findings?tz=Asia/Shanghai")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if want := (detect.Query{Now: fixedNow.UnixMilli(), TZ: "Asia/Shanghai"}); ff.gotQuery != want {
		t.Errorf("query = %+v, want %+v", ff.gotQuery, want)
	}
	if got := decode[detect.Result](t, w); !reflect.DeepEqual(got, ff.result) {
		t.Errorf("body = %+v, want %+v", got, ff.result)
	}

	get(h, "/api/v1/findings")
	if ff.gotQuery.TZ != "" {
		t.Errorf("tz = %q, want empty", ff.gotQuery.TZ)
	}
}

func TestFindingsSetState(t *testing.T) {
	ff := &fakeFindings{result: detect.Result{From: 1, To: 2,
		Findings: []detect.Finding{{ID: detect.ToolFailureLoop, State: detect.StateIgnored, Reason: "expected"}}}}
	h := newFindingsHandler(ff)

	for _, state := range []string{detect.StateAdopted, detect.StateIgnored, detect.StateNew} {
		w := postState(h, "/api/v1/findings/tool_failure_loop/state?tz=Europe/Berlin",
			`{"state":"`+state+`","reason":"flaky CI, `+strings.Repeat("é", 480)+`"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status %d %s", state, w.Code, w.Body)
		}
		if ff.gotID != detect.ToolFailureLoop || ff.gotState != state ||
			ff.gotReason != "flaky CI, "+strings.Repeat("é", 480) ||
			ff.gotQuery != (detect.Query{Now: fixedNow.UnixMilli(), TZ: "Europe/Berlin"}) {
			t.Errorf("%s: got id %q state %q reason %q query %+v", state, ff.gotID, ff.gotState, ff.gotReason, ff.gotQuery)
		}
		if got := decode[detect.Result](t, w); got.Findings[0].Reason != "expected" {
			t.Errorf("body = %+v", got)
		}
	}

	// reason is optional, tz too.
	w := postState(h, "/api/v1/findings/advisor_cost/state", `{"state":"adopted"}`)
	if w.Code != http.StatusOK || ff.gotReason != "" || ff.gotQuery.TZ != "" || ff.gotID != "advisor_cost" {
		t.Errorf("minimal body: %d, reason %q tz %q id %q", w.Code, ff.gotReason, ff.gotQuery.TZ, ff.gotID)
	}
}

func TestFindingsValidation(t *testing.T) {
	ff := &fakeFindings{}
	h := newFindingsHandler(ff)

	wantError(t, get(h, "/api/v1/findings?tz=Mars/Base"), http.StatusBadRequest, codeBadRequest, "tz")
	for _, tc := range []struct{ target, body, word string }{
		{"/api/v1/findings/x/state", `{"state":"improved"}`, "state"},
		{"/api/v1/findings/x/state", `{"state":"not_improved"}`, "state"},
		{"/api/v1/findings/x/state", `{"state":"ADOPTED"}`, "state"},
		{"/api/v1/findings/x/state", `{"state":""}`, "state"},
		{"/api/v1/findings/x/state", `{"reason":"r"}`, "state"},
		{"/api/v1/findings/x/state", `{"state":"ignored","reason":"` + strings.Repeat("x", 501) + `"}`, "reason"},
		{"/api/v1/findings/x/state", `{"state":7}`, "JSON"},
		{"/api/v1/findings/x/state", ``, "empty"},
		{"/api/v1/findings/x/state?tz=Nowhere/City", `{"state":"new"}`, "tz"},
	} {
		wantError(t, postState(h, tc.target, tc.body), http.StatusBadRequest, codeBadRequest, tc.word)
	}
	if ff.calls != 0 {
		t.Errorf("engine called %d times for invalid requests", ff.calls)
	}

	// Only POST is routed for the state endpoint.
	wantError(t, get(h, "/api/v1/findings/x/state"), http.StatusNotFound, codeNotFound)
}

func TestFindingsUnavailable(t *testing.T) {
	h := newFindingsHandler(nil)
	wantError(t, get(h, "/api/v1/findings"), http.StatusNotImplemented, codeNotImplemented)
	wantError(t, postState(h, "/api/v1/findings/x/state", `{"state":"new"}`), http.StatusNotImplemented, codeNotImplemented)
}

func TestFindingsErrors(t *testing.T) {
	errEngineBad := errors.New("unknown detector")
	ff := &fakeFindings{}
	h := newFindingsHandler(ff)

	// Not wired: internal.
	ff.err = errEngineBad
	wantError(t, get(h, "/api/v1/findings"), http.StatusInternalServerError, codeInternal)

	old := IsBadRequest
	IsBadRequest = func(err error) bool { return errors.Is(err, errEngineBad) }
	t.Cleanup(func() { IsBadRequest = old })
	useStoreErrors(t)

	ff.err = errEngineBad
	wantError(t, postState(h, "/api/v1/findings/nope/state", `{"state":"new"}`), http.StatusBadRequest, codeBadRequest, "unknown detector")
	wantError(t, get(h, "/api/v1/findings"), http.StatusBadRequest, codeBadRequest, "unknown detector")

	ff.err = errNotFound
	wantError(t, postState(h, "/api/v1/findings/nope/state", `{"state":"new"}`), http.StatusNotFound, codeNotFound)

	ff.err = errors.New("sql: database is closed at /secret")
	w := get(h, "/api/v1/findings")
	wantError(t, w, http.StatusInternalServerError, codeInternal)
	if strings.Contains(w.Body.String(), "secret") {
		t.Errorf("internal error leaked: %s", w.Body)
	}
}

func TestFindingsNormalization(t *testing.T) {
	ff := &fakeFindings{result: detect.Result{
		Findings: []detect.Finding{{ID: detect.LongSessions}},
		Good:     []detect.Good{{ID: detect.GoodNoRebuilds}},
	}}
	h := newFindingsHandler(ff)
	for _, w := range []*httptest.ResponseRecorder{
		get(h, "/api/v1/findings"),
		postState(h, "/api/v1/findings/long_sessions/state", `{"state":"new"}`),
	} {
		body := w.Body.String()
		for _, s := range []string{
			`"evidence":[]`, `"params":{}`, `"labels":{}`, `"values":[]`,
			`"good":[{"id":"no_cache_rebuilds","params":{}}]`,
		} {
			if !strings.Contains(body, s) {
				t.Errorf("body lacks %s: %s", s, body)
			}
		}
	}
	// The engine's own result is left untouched.
	if ff.result.Findings[0].Params != nil || ff.result.Good[0].Params != nil {
		t.Error("normalization wrote into the engine's result")
	}

	ff.result = detect.Result{}
	body := get(h, "/api/v1/findings").Body.String()
	if !strings.Contains(body, `"findings":[]`) || !strings.Contains(body, `"good":[]`) {
		t.Errorf("empty result: %s", body)
	}
}

func TestFindingsPostOriginAndHost(t *testing.T) {
	ff := &fakeFindings{}
	h := newFindingsHandler(ff)
	for origin, want := range map[string]int{
		"":                      http.StatusOK,
		"http://localhost:5173": http.StatusOK,
		"http://127.0.0.1:4567": http.StatusOK,
		"http://evil.example":   http.StatusForbidden,
		"null":                  http.StatusForbidden,
	} {
		r := request(http.MethodPost, "/api/v1/findings/x/state", strings.NewReader(`{"state":"adopted"}`))
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := serve(h, r)
		if w.Code != want {
			t.Errorf("Origin %q: status %d, want %d", origin, w.Code, want)
		}
		if want == http.StatusForbidden {
			wantError(t, w, http.StatusForbidden, codeForbidden)
		}
	}
	r := request(http.MethodPost, "/api/v1/findings/x/state", strings.NewReader(`{"state":"adopted"}`))
	r.Host = "evil.example:4567"
	wantError(t, serve(h, r), http.StatusForbidden, codeForbidden)
	if ff.calls != 3 {
		t.Errorf("engine calls = %d, want 3 (only the allowed origins)", ff.calls)
	}
}

func TestStatsHabits(t *testing.T) {
	share := 40.0
	ff := &fakeFindings{}
	h := newFindingsHandler(ff)

	w := get(h, "/api/v1/stats/habits?from=100&to=200&tz=Asia/Shanghai&agent=codex&project_id=3&model=gpt-5&origin=automation")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	// Model and origin do not apply to the habits.
	if want := (detect.HabitQuery{From: 100, To: 200, TZ: "Asia/Shanghai", Agent: "codex", ProjectID: 3}); ff.gotHabits != want {
		t.Errorf("query = %+v, want %+v", ff.gotHabits, want)
	}
	if body := w.Body.String(); !strings.Contains(body, `"windows":[]`) {
		t.Errorf("empty windows not []: %s", body)
	}
	ff.habits = detect.Habits{Windows: []detect.HabitWindow{
		{From: 100, To: 200, EditSessions: 5, UnverifiedEdits: 2, UnverifiedShare: &share, Openers: 3, Sessions: 9, LongThreshold: 300},
	}}
	w = get(h, "/api/v1/stats/habits?from=100&to=200")
	if got := decode[detect.Habits](t, w); !reflect.DeepEqual(got, ff.habits) {
		t.Errorf("body = %+v, want %+v", got, ff.habits)
	}
	if !strings.Contains(w.Body.String(), `"unanchored_share":null`) {
		t.Errorf("nil share not null: %s", w.Body)
	}

	calls := ff.calls
	for path, param := range map[string]string{
		"/api/v1/stats/habits":                             "from",
		"/api/v1/stats/habits?from=1":                      "to",
		"/api/v1/stats/habits?from=2&to=1":                 "from",
		"/api/v1/stats/habits?from=1&to=2&tz=Nowhere/City": "tz",
		"/api/v1/stats/habits?from=1&to=2&agent=gemini":    "agent",
		"/api/v1/stats/habits?from=1&to=2&project_id=-1":   "project_id",
	} {
		wantError(t, get(h, path), http.StatusBadRequest, codeBadRequest, param)
	}
	if ff.calls != calls {
		t.Errorf("engine called for a bad request")
	}

	old := IsBadRequest
	IsBadRequest = func(err error) bool { return errors.Is(err, detect.ErrBadRequest) }
	t.Cleanup(func() { IsBadRequest = old })
	ff.err = fmt.Errorf("%w: period has more than 520 windows", detect.ErrBadRequest)
	wantError(t, get(h, "/api/v1/stats/habits?from=1&to=2"), http.StatusBadRequest, codeBadRequest, "windows")

	wantError(t, get(newFindingsHandler(nil), "/api/v1/stats/habits?from=1&to=2"), http.StatusNotImplemented, codeNotImplemented)
}
