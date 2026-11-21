package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/710leo/tokendot/internal/adapter/claudecode"
	"github.com/710leo/tokendot/internal/ingest"
	"github.com/710leo/tokendot/internal/pricing"
	"github.com/710leo/tokendot/internal/store"
)

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func TestNewRequiresToken(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("New with an empty token did not panic")
		}
	}()
	d := testDeps(newFakeStore())
	d.Token = ""
	New(d)
}

// ---------------------------------------------------------------- auth

func TestAuth(t *testing.T) {
	d := testDeps(newFakeStore())
	d.Static = fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}}
	h := New(d)

	t.Run("bearer", func(t *testing.T) {
		if w := get(h, "/api/v1/projects"); w.Code != http.StatusOK {
			t.Fatalf("status = %d", w.Code)
		}
	})

	t.Run("cookie", func(t *testing.T) {
		r := request(http.MethodGet, "/api/v1/projects", nil)
		r.Header.Del("Authorization")
		r.AddCookie(&http.Cookie{Name: tokenCookie, Value: testToken})
		if w := serve(h, r); w.Code != http.StatusOK {
			t.Fatalf("status = %d", w.Code)
		}
	})

	for name, mod := range map[string]func(r *http.Request){
		"no credentials": func(r *http.Request) { r.Header.Del("Authorization") },
		"wrong bearer":   func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") },
		"bearer prefix":  func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+testToken[:4]) },
		"wrong scheme":   func(r *http.Request) { r.Header.Set("Authorization", "Basic "+testToken) },
		"wrong cookie": func(r *http.Request) {
			r.Header.Del("Authorization")
			r.AddCookie(&http.Cookie{Name: tokenCookie, Value: "nope"})
		},
		"empty cookie": func(r *http.Request) {
			r.Header.Del("Authorization")
			r.AddCookie(&http.Cookie{Name: tokenCookie, Value: ""})
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, path := range []string{"/api/v1/projects", "/", "/index.html", "/some/route"} {
				r := request(http.MethodGet, path, nil)
				mod(r)
				w := serve(h, r)
				wantError(t, w, http.StatusUnauthorized, codeUnauthorized)
				if strings.Contains(w.Body.String(), "app") {
					t.Errorf("%s leaked the static file", path)
				}
			}
		})
	}

	t.Run("query handshake", func(t *testing.T) {
		r := request(http.MethodGet, "/some/path?b=2&token="+testToken+"&a=1", nil)
		r.Header.Del("Authorization")
		w := serve(h, r)
		if w.Code != http.StatusFound {
			t.Fatalf("status = %d", w.Code)
		}
		loc, err := url.Parse(w.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		if loc.Path != "/some/path" || loc.Host != "" {
			t.Errorf("Location = %q", loc)
		}
		if got, want := loc.Query(), (url.Values{"a": {"1"}, "b": {"2"}}); !reflect.DeepEqual(got, want) {
			t.Errorf("Location query = %v, want %v", got, want)
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("cookies = %v", cookies)
		}
		c := cookies[0]
		if c.Name != tokenCookie || c.Value != testToken || c.Path != "/" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
			t.Errorf("cookie = %+v", c)
		}

		// The cookie it set is enough for the next request.
		r = request(http.MethodGet, loc.String(), nil)
		r.Header.Del("Authorization")
		r.AddCookie(c)
		if w := serve(h, r); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "app") {
			t.Errorf("after handshake: %d %s", w.Code, w.Body)
		}
	})

	t.Run("query handshake at root", func(t *testing.T) {
		r := request(http.MethodGet, "/?token="+testToken, nil)
		r.Header.Del("Authorization")
		w := serve(h, r)
		if w.Code != http.StatusFound || w.Header().Get("Location") != "/" {
			t.Errorf("got %d Location %q", w.Code, w.Header().Get("Location"))
		}
	})

	t.Run("query handshake does not redirect off site", func(t *testing.T) {
		r := request(http.MethodGet, "/?token="+testToken, nil)
		r.URL.Path, r.URL.RawPath = "//evil.example/x", ""
		r.Header.Del("Authorization")
		w := serve(h, r)
		if loc := w.Header().Get("Location"); strings.HasPrefix(loc, "//") {
			t.Errorf("Location = %q", loc)
		}
	})

	t.Run("wrong query token", func(t *testing.T) {
		r := request(http.MethodGet, "/?token=nope", nil)
		r.Header.Del("Authorization")
		w := serve(h, r)
		wantError(t, w, http.StatusUnauthorized, codeUnauthorized)
		if len(w.Result().Cookies()) != 0 {
			t.Error("a wrong token set a cookie")
		}
	})

	t.Run("query token only on GET", func(t *testing.T) {
		r := request(http.MethodPut, "/api/v1/settings?token="+testToken, strings.NewReader(`{}`))
		r.Header.Del("Authorization")
		wantError(t, serve(h, r), http.StatusUnauthorized, codeUnauthorized)
	})
}

// --------------------------------------------------------- host and origin

func TestHostAndOrigin(t *testing.T) {
	h := New(testDeps(newFakeStore()))

	for host, want := range map[string]int{
		"127.0.0.1:4567":    http.StatusOK,
		"localhost:80":      http.StatusOK,
		"LOCALHOST:80":      http.StatusOK,
		"127.0.0.1":         http.StatusForbidden,
		"localhost":         http.StatusForbidden,
		"evil.example:4567": http.StatusForbidden,
		"evil.example":      http.StatusForbidden,
		"127.0.0.2:4567":    http.StatusForbidden,
		"[::1]:4567":        http.StatusForbidden,
		"127.0.0.1:":        http.StatusForbidden,
		"127.0.0.1:+80":     http.StatusForbidden,
		"localhost.evil:80": http.StatusForbidden,
	} {
		r := request(http.MethodGet, "/api/v1/projects", nil)
		r.Host = host
		w := serve(h, r)
		if w.Code != want {
			t.Errorf("Host %q: status %d, want %d", host, w.Code, want)
		}
		if want == http.StatusForbidden {
			wantError(t, w, http.StatusForbidden, codeForbidden)
		}
	}

	// A rebinding page has no token, but still gets 403 rather than 401.
	r := request(http.MethodGet, "/", nil)
	r.Host = "evil.example"
	r.Header.Del("Authorization")
	wantError(t, serve(h, r), http.StatusForbidden, codeForbidden)

	for origin, want := range map[string]int{
		"":                       http.StatusOK,
		"http://127.0.0.1:4567":  http.StatusOK,
		"http://localhost:5173":  http.StatusOK,
		"http://evil.example":    http.StatusForbidden,
		"http://localhost":       http.StatusForbidden,
		"https://127.0.0.1:4567": http.StatusForbidden,
		"null":                   http.StatusForbidden,
		"http://127.0.0.1:1/x":   http.StatusForbidden,
		"http://u@localhost:1":   http.StatusForbidden,
	} {
		r := request(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"theme":"dark"}`))
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if w := serve(h, r); w.Code != want {
			t.Errorf("PUT with Origin %q: status %d, want %d", origin, w.Code, want)
		}
	}

	// Reads are not subject to the Origin check, and never get CORS headers.
	r = request(http.MethodGet, "/api/v1/projects", nil)
	r.Header.Set("Origin", "http://evil.example")
	w := serve(h, r)
	if w.Code != http.StatusOK {
		t.Errorf("GET with foreign Origin: %d", w.Code)
	}
	for k := range w.Header() {
		if strings.HasPrefix(k, "Access-Control-") {
			t.Errorf("CORS header sent: %s", k)
		}
	}
}

// ------------------------------------------------------------ endpoints

func TestStatus(t *testing.T) {
	st := newFakeStore()
	st.overview = store.Overview{
		Agents:          []store.AgentOverview{{Agent: "codex", Files: 2}},
		RetentionCutoff: 7,
	}
	d := testDeps(st)
	ing := newFakeIngest()
	d.Ingest = ing
	w := get(New(d), "/api/v1/status")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	got := decode[status](t, w)
	want := status{Version: "1.2.3", DBPath: "/tmp/tokendot.db", Ingest: ing.progress, Overview: st.overview}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if strings.Contains(w.Body.String(), "claude_statusline") {
		t.Errorf("claude_statusline present without Deps.Statusline: %s", w.Body)
	}

	sl := claudecode.StatuslineState{Path: "/tmp/sl.json", Found: true, UpdatedAt: 5, Limits: 2}
	d.Statusline = func(context.Context) claudecode.StatuslineState { return sl }
	got = decode[status](t, get(New(d), "/api/v1/status"))
	if got.Statusline == nil || *got.Statusline != sl {
		t.Errorf("claude_statusline = %+v, want %+v", got.Statusline, sl)
	}
}

func TestStatusWithoutIngest(t *testing.T) {
	w := get(New(testDeps(newFakeStore())), "/api/v1/status")
	got := decode[status](t, w)
	if got.Ingest != (ingest.Progress{State: ingest.StateIdle}) {
		t.Errorf("ingest = %+v", got.Ingest)
	}
	if !strings.Contains(w.Body.String(), `"agents":[]`) {
		t.Errorf("agents not encoded as []: %s", w.Body)
	}
}

func TestToday(t *testing.T) {
	st := newFakeStore()
	cost := 1.5
	st.todayRes = store.Today{DayStart: 1, Now: 2, BaselineCostUSD: &cost}
	h := New(testDeps(st))

	w := get(h, "/api/v1/today?tz=Asia/Shanghai")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if want := (store.TodayQuery{Now: fixedNow.UnixMilli(), TZ: "Asia/Shanghai"}); st.gotToday != want {
		t.Errorf("query = %+v, want %+v", st.gotToday, want)
	}
	body := w.Body.String()
	for _, s := range []string{`"by_model":[]`, `"rate_limits":[]`, `"baseline_cost_usd":1.5`} {
		if !strings.Contains(body, s) {
			t.Errorf("body lacks %s: %s", s, body)
		}
	}

	get(h, "/api/v1/today")
	if st.gotToday.TZ != "" {
		t.Errorf("tz = %q, want empty", st.gotToday.TZ)
	}
	wantError(t, get(h, "/api/v1/today?tz=Mars/Base"), http.StatusBadRequest, codeBadRequest, "tz")
}

func TestSummary(t *testing.T) {
	st := newFakeStore()
	st.summary = store.Summary{From: 100, To: 200, Current: store.Totals{CostUSD: 3, Requests: 4}}
	h := New(testDeps(st))
	w := get(h, "/api/v1/usage/summary?from=100&to=200&agent=claude-code&origin=human&model=claude-opus-4-5&project_id=9&ignored=1")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	want := store.Filter{From: 100, To: 200, Agent: "claude-code", Origin: "human", Model: "claude-opus-4-5", ProjectID: 9}
	if st.gotFilter != want {
		t.Errorf("filter = %+v, want %+v", st.gotFilter, want)
	}
	if got := decode[store.Summary](t, w); !reflect.DeepEqual(got, st.summary) {
		t.Errorf("body = %+v", got)
	}
	// Only the range is required.
	get(h, "/api/v1/usage/summary?from=5&to=6")
	if want := (store.Filter{From: 5, To: 6}); st.gotFilter != want {
		t.Errorf("filter = %+v, want %+v", st.gotFilter, want)
	}
}

func TestSeries(t *testing.T) {
	st := newFakeStore()
	h := New(testDeps(st))
	w := get(h, "/api/v1/usage/series?from=1&to=2&agent=codex&measure=tokens&group=model&bucket=day&token_type=cache_read&tz=Europe/Berlin")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	want := store.SeriesQuery{
		Filter:  store.Filter{From: 1, To: 2, Agent: "codex"},
		Measure: "tokens", Group: "model", Bucket: "day", TokenType: "cache_read", TZ: "Europe/Berlin",
	}
	if st.gotSeries != want {
		t.Errorf("query = %+v, want %+v", st.gotSeries, want)
	}
	if body := w.Body.String(); !strings.Contains(body, `"buckets":[]`) || !strings.Contains(body, `"series":[]`) {
		t.Errorf("empty lists not encoded as []: %s", body)
	}

	v := 2.5
	st.series = store.Series{Buckets: []int64{1}, Unit: "usd", Series: []store.SeriesItem{{Key: "a", Name: "A", Values: []*float64{&v}}}}
	w = get(h, "/api/v1/usage/series?from=1&to=2&measure=cost&group=agent&bucket=hour")
	if got := decode[store.Series](t, w); !reflect.DeepEqual(got, st.series) {
		t.Errorf("body = %+v", got)
	}
}

func TestSpans(t *testing.T) {
	st := newFakeStore()
	h := New(testDeps(st))
	w := get(h, "/api/v1/usage/spans?from=1&to=2&by=type&agent=codex")
	if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, `"spans":[]`) {
		t.Fatalf("got %d %s", w.Code, body)
	}
	if want := (store.SpanQuery{Filter: store.Filter{From: 1, To: 2, Agent: "codex"}, By: "type"}); st.gotSpans != want {
		t.Errorf("query = %+v, want %+v", st.gotSpans, want)
	}
	p50 := int64(1200)
	st.spanStats = store.SpanStats{
		Turn:  store.SpanRow{Key: "turn", Type: "turn", Count: 2, Timed: 2, P50MS: &p50, TotalMS: 2400},
		Spans: []store.SpanRow{{Key: "tool:exec", Type: "tool", Kind: "exec", Count: 3, Timed: 1, Failures: 1, P50MS: &p50, TotalMS: 1200}},
	}
	if got := decode[store.SpanStats](t, get(h, "/api/v1/usage/spans?from=1&to=2&by=name")); !reflect.DeepEqual(got, st.spanStats) {
		t.Errorf("body = %+v", got)
	}

	w = get(h, "/api/v1/usage/spans/series?from=1&to=2&by=name&stat=p90&bucket=5m&tz=Asia/Singapore&origin=human")
	if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, `"series":[]`) {
		t.Fatalf("got %d %s", w.Code, body)
	}
	want := store.SpanSeriesQuery{
		Filter: store.Filter{From: 1, To: 2, Origin: "human"}, By: "name", Stat: "p90", Bucket: "5m", TZ: "Asia/Singapore",
	}
	if st.gotSpanSeries != want {
		t.Errorf("query = %+v, want %+v", st.gotSpanSeries, want)
	}

	w = get(h, "/api/v1/spans?turn=cc%3At%3Aa%2Fb")
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	if st.gotTurn != "cc:t:a/b" {
		t.Errorf("turn = %q", st.gotTurn)
	}
	ok := false
	st.turnSpans = []store.Span{{ID: "c1", Type: "tool", Kind: "exec", Name: "Bash", StartedAt: 5, DurationMS: &p50, OK: &ok}}
	if got := decode[[]store.Span](t, get(h, "/api/v1/spans?turn=t1")); !reflect.DeepEqual(got, st.turnSpans) {
		t.Errorf("body = %+v", got)
	}
}

func TestTable(t *testing.T) {
	st := newFakeStore()
	h := New(testDeps(st))
	w := get(h, "/api/v1/usage/table?from=1&to=2&group=project&origin=subagent")
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	want := store.TableQuery{Filter: store.Filter{From: 1, To: 2, Origin: "subagent"}, Group: "project"}
	if st.gotTable != want {
		t.Errorf("query = %+v, want %+v", st.gotTable, want)
	}
	st.table = []store.TableRow{{Key: "1", Name: "p", Totals: store.Totals{CostUSD: 2}}}
	if got := decode[[]store.TableRow](t, get(h, "/api/v1/usage/table?from=1&to=2&group=project")); !reflect.DeepEqual(got, st.table) {
		t.Errorf("body = %+v", got)
	}
}

func TestSessions(t *testing.T) {
	st := newFakeStore()
	h := New(testDeps(st))

	w := get(h, "/api/v1/sessions?from=1&to=2&model=gpt-5&limit=200&cursor=abc%3D%3D")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	want := store.SessionQuery{Filter: store.Filter{From: 1, To: 2, Model: "gpt-5"}, Limit: 200, Cursor: "abc=="}
	if st.gotSessions != want {
		t.Errorf("query = %+v, want %+v", st.gotSessions, want)
	}
	if !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Errorf("items not []: %s", w.Body)
	}

	get(h, "/api/v1/sessions?from=1&to=2")
	if st.gotSessions.Limit != defaultLimit || st.gotSessions.Cursor != "" {
		t.Errorf("defaults: %+v", st.gotSessions)
	}

	st.page = store.SessionPage{Items: []store.SessionRow{{ID: "cc:x", Turns: 3}}, NextCursor: "n"}
	if got := decode[store.SessionPage](t, get(h, "/api/v1/sessions?from=1&to=2")); !reflect.DeepEqual(got, st.page) {
		t.Errorf("body = %+v", got)
	}
}

func TestSessionDetail(t *testing.T) {
	st := newFakeStore()
	st.detail = store.SessionDetail{SessionRow: store.SessionRow{ID: "cc:abc/sub:1"}, Cwd: "/w"}
	h := New(testDeps(st))

	for _, path := range []string{
		"/api/v1/sessions/cc:abc/sub:1",
		"/api/v1/sessions/cc%3Aabc%2Fsub%3A1",
		"/api/v1/sessions/cc:abc%2Fsub:1",
	} {
		w := get(h, path)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status %d %s", path, w.Code, w.Body)
		}
		if st.gotSessionID != "cc:abc/sub:1" {
			t.Errorf("%s: id = %q", path, st.gotSessionID)
		}
		body := w.Body.String()
		for _, f := range []string{"models", "turns", "tools", "events", "reported"} {
			if !strings.Contains(body, `"`+f+`":[]`) {
				t.Errorf("%s is not []: %s", f, body)
			}
		}
	}

	useStoreErrors(t)
	st.err = errNotFound
	wantError(t, get(h, "/api/v1/sessions/cc:missing"), http.StatusNotFound, codeNotFound)
}

func TestListEndpoints(t *testing.T) {
	st := newFakeStore()
	h := New(testDeps(st))
	for _, path := range []string{"/api/v1/projects", "/api/v1/models", "/api/v1/reconcile", "/api/v1/pricing"} {
		w := get(h, path)
		if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != "[]" {
			t.Errorf("%s: %d %q", path, w.Code, w.Body)
		}
	}

	st.projects = []store.Project{{ID: 1, Root: "/r", Name: "r", Kind: "repo"}}
	st.models = []string{"a", "b"}
	st.reconcile = []store.ReconcileRow{{Model: "a", Sessions: 2}}
	if got := decode[[]store.Project](t, get(h, "/api/v1/projects")); !reflect.DeepEqual(got, st.projects) {
		t.Errorf("projects = %+v", got)
	}
	if got := decode[[]string](t, get(h, "/api/v1/models")); !reflect.DeepEqual(got, st.models) {
		t.Errorf("models = %+v", got)
	}
	if got := decode[[]store.ReconcileRow](t, get(h, "/api/v1/reconcile")); !reflect.DeepEqual(got, st.reconcile) {
		t.Errorf("reconcile = %+v", got)
	}
}

func TestReconcileRange(t *testing.T) {
	st := newFakeStore()
	h := New(testDeps(st))
	get(h, "/api/v1/reconcile")
	if st.gotReconcile != (store.Filter{}) {
		t.Errorf("default filter = %+v, want all time", st.gotReconcile)
	}
	get(h, "/api/v1/reconcile?from=10&to=20&agent=claude-code")
	if want := (store.Filter{From: 10, To: 20, Agent: "claude-code"}); st.gotReconcile != want {
		t.Errorf("filter = %+v, want %+v", st.gotReconcile, want)
	}
	wantError(t, get(h, "/api/v1/reconcile?from=20&to=10"), http.StatusBadRequest, codeBadRequest, "from")
}

func TestValidation(t *testing.T) {
	st := newFakeStore()
	h := New(testDeps(st))
	const r = "from=1&to=2"
	for path, param := range map[string]string{
		"/api/v1/usage/summary":                                                                "from",
		"/api/v1/usage/summary?from=1":                                                         "to",
		"/api/v1/usage/summary?to=2":                                                           "from",
		"/api/v1/usage/summary?from=x&to=2":                                                    "from",
		"/api/v1/usage/summary?from=1&to=2.5":                                                  "to",
		"/api/v1/usage/summary?from=2&to=2":                                                    "from",
		"/api/v1/usage/summary?from=-5&to=2":                                                   "from",
		"/api/v1/usage/summary?" + r + "&agent=gemini":                                         "agent",
		"/api/v1/usage/summary?" + r + "&origin=robot":                                         "origin",
		"/api/v1/usage/summary?" + r + "&project_id=p":                                         "project_id",
		"/api/v1/usage/summary?" + r + "&project_id=-1":                                        "project_id",
		"/api/v1/usage/series?group=model&bucket=day":                                          "from",
		"/api/v1/usage/series?" + r + "&group=model&bucket=day":                                "measure",
		"/api/v1/usage/series?" + r + "&measure=money&group=model&bucket=day":                  "measure",
		"/api/v1/usage/series?" + r + "&measure=cost&bucket=day":                               "group",
		"/api/v1/usage/series?" + r + "&measure=cost&group=color&bucket=day":                   "group",
		"/api/v1/usage/series?" + r + "&measure=cost&group=model":                              "bucket",
		"/api/v1/usage/series?" + r + "&measure=cost&group=model&bucket=month":                 "bucket",
		"/api/v1/usage/series?" + r + "&measure=tokens&group=model&bucket=day&token_type=all":  "token_type",
		"/api/v1/usage/series?" + r + "&measure=tokens&group=model&bucket=day&tz=Nowhere/City": "tz",
		"/api/v1/usage/table?" + r:                                                             "group",
		"/api/v1/usage/spans?" + r:                                                             "by",
		"/api/v1/usage/spans?" + r + "&by=color":                                               "by",
		"/api/v1/usage/spans?by=type":                                                          "from",
		"/api/v1/usage/spans/series?" + r + "&stat=p50&bucket=hour":                            "by",
		"/api/v1/usage/spans/series?" + r + "&by=type&bucket=hour":                             "stat",
		"/api/v1/usage/spans/series?" + r + "&by=type&stat=avg&bucket=hour":                    "stat",
		"/api/v1/usage/spans/series?" + r + "&by=type&stat=p50":                                "bucket",
		"/api/v1/usage/spans/series?" + r + "&by=type&stat=p50&bucket=1m":                      "bucket",
		"/api/v1/spans":                         "turn",
		"/api/v1/usage/table?" + r + "&group=x": "group",
		"/api/v1/usage/table?to=2&group=model":  "from",
		"/api/v1/sessions?from=1":               "to",
		"/api/v1/sessions?" + r + "&limit=0":    "limit",
		"/api/v1/sessions?" + r + "&limit=201":  "limit",
		"/api/v1/sessions?" + r + "&limit=ten":  "limit",
		"/api/v1/reconcile?from=abc":            "from",
	} {
		t.Run(path, func(t *testing.T) {
			wantError(t, get(h, path), http.StatusBadRequest, codeBadRequest, param)
		})
	}
}

func TestStoreErrors(t *testing.T) {
	st := newFakeStore()
	var logs bytes.Buffer
	d := testDeps(st)
	d.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	h := New(d)
	const path = "/api/v1/usage/summary?from=1&to=2"

	// Before the classifiers are wired up, everything is internal.
	st.err = errBadQuery
	wantError(t, get(h, path), http.StatusInternalServerError, codeInternal)

	useStoreErrors(t)
	st.err = errors.Join(errors.New("group kind with turn_p50"), errBadQuery)
	wantError(t, get(h, path), http.StatusBadRequest, codeBadRequest, "group kind")

	st.err = errNotFound
	wantError(t, get(h, path), http.StatusNotFound, codeNotFound)

	logs.Reset()
	st.err = errors.New("sqlite: disk I/O error at /secret/path")
	w := get(h, path)
	wantError(t, w, http.StatusInternalServerError, codeInternal)
	if strings.Contains(w.Body.String(), "secret") {
		t.Errorf("internal error leaked: %s", w.Body)
	}
	if !strings.Contains(logs.String(), "/secret/path") {
		t.Errorf("internal error not logged: %s", logs.String())
	}
}

func TestUnknownAPIPath(t *testing.T) {
	h := New(testDeps(newFakeStore()))
	wantError(t, get(h, "/api/v1/nope"), http.StatusNotFound, codeNotFound)
	wantError(t, get(h, "/api/v2/status"), http.StatusNotFound, codeNotFound)
	// A known path with the wrong method lands in the /api/ catch-all too.
	wantError(t, serve(h, request(http.MethodPost, "/api/v1/status", nil)), http.StatusNotFound, codeNotFound)
}

func TestPanicRecovery(t *testing.T) {
	st := newFakeStore()
	st.panicOnProjects = true
	var logs bytes.Buffer
	d := testDeps(st)
	d.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	w := get(New(d), "/api/v1/projects")
	wantError(t, w, http.StatusInternalServerError, codeInternal)
	if !strings.Contains(logs.String(), "boom") {
		t.Errorf("panic not logged: %s", logs.String())
	}
}

// ------------------------------------------------------------ settings

func TestSettings(t *testing.T) {
	st := newFakeStore()
	st.settings["retention_cutoff"] = "123" // core-owned, never exposed
	st.settings["theme"] = "dark"
	h := New(testDeps(st))

	w := get(h, "/api/v1/settings")
	if got := decode[map[string]string](t, w); !reflect.DeepEqual(got, map[string]string{"theme": "dark"}) {
		t.Errorf("GET = %v", got)
	}

	w = serve(h, request(http.MethodPut, "/api/v1/settings",
		strings.NewReader(`{"language":"zh","theme":"light","retention_months":"12","codex_human_originators":"a,b"}`)))
	want := map[string]string{"language": "zh", "theme": "light", "retention_months": "12", "codex_human_originators": "a,b"}
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status %d %s", w.Code, w.Body)
	}
	if got := decode[map[string]string](t, w); !reflect.DeepEqual(got, want) {
		t.Errorf("PUT response = %v", got)
	}
	if st.settings["language"] != "zh" || st.settings["retention_cutoff"] != "123" {
		t.Errorf("stored = %v", st.settings)
	}

	for body, words := range map[string][]string{
		`{"theme":"dark","retention_cutoff":"0"}`: {"retention_cutoff"},
		`{"Theme":"dark"}`:                        {"Theme"},
		`{"theme":3}`:                             {"JSON"},
		`["theme"]`:                               {"JSON"},
		``:                                        {"empty"},
		`{"theme":"a"} {}`:                        {"trailing"},
		`{"claude_statusline_file":"sl.json"}`:    {"claude_statusline_file", "absolute"},
	} {
		w := serve(h, request(http.MethodPut, "/api/v1/settings", strings.NewReader(body)))
		wantError(t, w, http.StatusBadRequest, codeBadRequest, words...)
	}
	// A rejected request writes nothing, not even its valid keys.
	if st.settings["theme"] != "light" {
		t.Errorf("theme changed by a rejected request: %q", st.settings["theme"])
	}

	for _, v := range []string{"", "/var/tmp/sl.json", "~/sl.json"} {
		w := serve(h, request(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"claude_statusline_file":"`+v+`"}`)))
		if w.Code != http.StatusOK || st.settings["claude_statusline_file"] != v {
			t.Errorf("claude_statusline_file %q: status %d, stored %q", v, w.Code, st.settings["claude_statusline_file"])
		}
	}
}

func TestBodyLimit(t *testing.T) {
	st := newFakeStore()
	h := New(testDeps(st))
	big := `{"theme":"` + strings.Repeat("x", maxBody) + `"}`
	w := serve(h, request(http.MethodPut, "/api/v1/settings", strings.NewReader(big)))
	wantError(t, w, http.StatusBadRequest, codeBadRequest, "64 KB")
	if _, ok := st.settings["theme"]; ok {
		t.Error("oversized body was stored")
	}
}

// ------------------------------------------------------------- pricing

func TestPricingWrites(t *testing.T) {
	st := newFakeStore()
	d := testDeps(st)
	prices := &pricing.Table{}
	d.Prices = prices
	h := New(d)

	body := `{"input":1,"output":2,"cache_read":0.1,"cache_write_5m":1.25,"cache_write_1h":2}`
	w := serve(h, request(http.MethodPut, "/api/v1/pricing/my-model[1m]", strings.NewReader(body)))
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status %d %s", w.Code, w.Body)
	}
	want := pricing.Price{Input: 1, Output: 2, CacheRead: 0.1, CacheWrite5m: 1.25, CacheWrite1h: 2}
	if p, ok := prices.Lookup("my-model[1m]"); !ok || p != want {
		t.Errorf("table lookup = %+v %v", p, ok)
	}
	if o := st.overrides["my-model[1m]"]; o.UpdatedAt != fixedNow.UnixMilli() || o.Input != 1 || o.CacheWrite1h != 2 {
		t.Errorf("stored override = %+v", o)
	}
	if st.reprices != 1 {
		t.Errorf("reprices = %d, want 1", st.reprices)
	}
	entries := decode[[]pricing.Entry](t, w)
	if len(entries) != 1 || entries[0].Model != "my-model[1m]" || entries[0].Source != "user" || entries[0].Price != want {
		t.Errorf("response = %+v", entries)
	}

	// Model names with a slash reach the handler whole.
	w = serve(h, request(http.MethodPut, "/api/v1/pricing/openai%2Fgpt-x", strings.NewReader(body)))
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status %d %s", w.Code, w.Body)
	}
	if _, ok := st.overrides["openai/gpt-x"]; !ok || st.reprices != 2 {
		t.Errorf("overrides %v, reprices %d", st.overrides, st.reprices)
	}

	w = serve(h, request(http.MethodDelete, "/api/v1/pricing/my-model[1m]", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE status %d %s", w.Code, w.Body)
	}
	if _, ok := prices.Lookup("my-model[1m]"); ok {
		t.Error("override still in the table after DELETE")
	}
	if _, ok := prices.Lookup("openai/gpt-x"); !ok {
		t.Error("other override lost after DELETE")
	}
	if st.reprices != 3 {
		t.Errorf("reprices = %d, want 3", st.reprices)
	}

	useStoreErrors(t)
	w = serve(h, request(http.MethodDelete, "/api/v1/pricing/never-set", nil))
	wantError(t, w, http.StatusNotFound, codeNotFound)
	if st.reprices != 3 {
		t.Errorf("a failed delete repriced")
	}
}

func TestPricingValidation(t *testing.T) {
	st := newFakeStore()
	h := New(testDeps(st))
	for body, word := range map[string]string{
		`{"input":1,"output":2,"cache_read":0.1,"cache_write_5m":1.25}`:                     "cache_write_1h",
		`{"output":2,"cache_read":0.1,"cache_write_5m":1.25,"cache_write_1h":2}`:            "input",
		`{"input":-1,"output":2,"cache_read":0.1,"cache_write_5m":1.25,"cache_write_1h":2}`: "input",
		`{"input":"1"}`: "JSON",
		`nope`:          "JSON",
	} {
		w := serve(h, request(http.MethodPut, "/api/v1/pricing/m", strings.NewReader(body)))
		wantError(t, w, http.StatusBadRequest, codeBadRequest, word)
	}
	if st.reprices != 0 || len(st.overrides) != 0 {
		t.Errorf("invalid writes changed state: %d %v", st.reprices, st.overrides)
	}
	// An entry sent back whole, with model and source, is accepted.
	w := serve(h, request(http.MethodPut, "/api/v1/pricing/m", strings.NewReader(
		`{"model":"m","source":"builtin","input":1,"output":2,"cache_read":0,"cache_write_5m":0,"cache_write_1h":0}`)))
	if w.Code != http.StatusOK {
		t.Errorf("status %d %s", w.Code, w.Body)
	}
}

func TestPricingWithoutTable(t *testing.T) {
	st := newFakeStore()
	d := testDeps(st)
	d.Prices = nil
	h := New(d)
	if w := get(h, "/api/v1/pricing"); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Errorf("GET: %d %s", w.Code, w.Body)
	}
	wantError(t, serve(h, request(http.MethodPut, "/api/v1/pricing/m", strings.NewReader(`{}`))), http.StatusServiceUnavailable, codeUnavailable)
	wantError(t, serve(h, request(http.MethodDelete, "/api/v1/pricing/m", nil)), http.StatusServiceUnavailable, codeUnavailable)
	wantError(t, serve(h, request(http.MethodPost, "/api/v1/pricing/refresh", nil)), http.StatusNotImplemented, codeNotImplemented)
}

func TestPricingRefresh(t *testing.T) {
	st := newFakeStore()
	d := testDeps(st)
	prices := &pricing.Table{}
	d.Prices = prices
	calls := 0
	d.RefreshPrices = func(ctx context.Context) error {
		calls++
		prices.ReplaceBuiltin(map[string]pricing.Price{"fresh": {Input: 3}})
		return nil
	}
	h := New(d)
	w := serve(h, request(http.MethodPost, "/api/v1/pricing/refresh", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if calls != 1 || st.reprices != 1 {
		t.Errorf("refresh calls %d, reprices %d", calls, st.reprices)
	}
	if e := decode[[]pricing.Entry](t, w); len(e) != 1 || e[0].Model != "fresh" || e[0].Source != "builtin" {
		t.Errorf("response = %+v", e)
	}

	d.RefreshPrices = func(context.Context) error { return errors.New("dial tcp: no route") }
	h = New(d)
	w = serve(h, request(http.MethodPost, "/api/v1/pricing/refresh", nil))
	wantError(t, w, http.StatusServiceUnavailable, codeUnavailable)
	if strings.Contains(w.Body.String(), "dial") || st.reprices != 1 {
		t.Errorf("failed refresh: body %s, reprices %d", w.Body, st.reprices)
	}
}

func TestPricingWritesDoNotOverlap(t *testing.T) {
	st := newFakeStore()
	st.repriceGate = make(chan struct{})
	st.repriceStarted = make(chan struct{})
	d := testDeps(st)
	d.RefreshPrices = func(context.Context) error { return nil }
	h := New(d)

	body := `{"input":1,"output":2,"cache_read":0,"cache_write_5m":0,"cache_write_1h":0}`
	reqs := []*http.Request{
		request(http.MethodPut, "/api/v1/pricing/a", strings.NewReader(body)),
		request(http.MethodPut, "/api/v1/pricing/b", strings.NewReader(body)),
		request(http.MethodDelete, "/api/v1/pricing/a", nil),
		request(http.MethodPost, "/api/v1/pricing/refresh", nil),
	}
	codes := make([]int, len(reqs))
	var wg sync.WaitGroup
	for i, r := range reqs {
		if i == 2 {
			// The delete must see a's override, so let the first two finish.
			for range 2 {
				<-st.repriceStarted
				st.repriceGate <- struct{}{}
			}
			wg.Wait()
		}
		wg.Go(func() { codes[i] = serve(h, r).Code })
	}
	for range 2 {
		<-st.repriceStarted
		// While this reprice is held, no other may start.
		select {
		case <-st.repriceStarted:
			t.Fatal("two reprices ran at once")
		case <-time.After(20 * time.Millisecond):
		}
		st.repriceGate <- struct{}{}
	}
	wg.Wait()
	for i, c := range codes {
		if c != http.StatusOK {
			t.Errorf("request %d: status %d", i, c)
		}
	}
	if st.reprices != 4 || st.repriceMax != 1 {
		t.Errorf("reprices %d, max concurrent %d", st.reprices, st.repriceMax)
	}
}
