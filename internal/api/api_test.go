package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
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
	p50, tps := int64(1200), 85.5
	st.spanStats = store.SpanStats{
		Turn: store.SpanRow{Key: "turn", Type: "turn", Count: 2, Timed: 2, P50MS: &p50, TotalMS: 2400},
		Spans: []store.SpanRow{
			{Key: "llm", Type: "llm", Count: 4, Timed: 4, P50MS: &p50, TotalMS: 4800, TTFTTimed: 3, TTFTP50MS: &p50, GenTimed: 2, GenTPS: &tps},
			{Key: "tool:exec", Type: "tool", Kind: "exec", Count: 3, Timed: 1, Failures: 1, P50MS: &p50, TotalMS: 1200},
		},
	}
	w = get(h, "/api/v1/usage/spans?from=1&to=2&by=name")
	if got := decode[store.SpanStats](t, w); !reflect.DeepEqual(got, st.spanStats) {
		t.Errorf("body = %+v", got)
	}
	if body := w.Body.String(); !strings.Contains(body, `"ttft_timed":0,"ttft_p50_ms":null,"gen_timed":0,"gen_tps":null`) {
		t.Errorf("tool row ttft and speed not 0 and null: %s", body)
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
	ok, ttft := false, int64(300)
	st.turnSpans = []store.Span{{ID: "c1", Type: "tool", Kind: "exec", Name: "Bash", StartedAt: 5, DurationMS: &p50, OK: &ok},
		{ID: "r1", Type: "llm", Name: "m", StartedAt: 6, DurationMS: &p50, OK: &ok, TTFTMS: &ttft}}
	w = get(h, "/api/v1/spans?turn=t1")
	if got := decode[[]store.Span](t, w); !reflect.DeepEqual(got, st.turnSpans) {
		t.Errorf("body = %+v", got)
	}
	if body := w.Body.String(); strings.Count(body, `"ttft_ms"`) != 1 {
		t.Errorf("ttft_ms not omitted for the tool span: %s", body)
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

func TestNewGroups(t *testing.T) {
	st := newFakeStore()
	h := New(testDeps(st))
	if w := get(h, "/api/v1/usage/series?from=1&to=2&measure=cost&group=token_type&bucket=day"); w.Code != http.StatusOK {
		t.Fatalf("token_type series: %d %s", w.Code, w.Body)
	}
	if st.gotSeries.Group != store.GroupTokenType {
		t.Errorf("group = %q", st.gotSeries.Group)
	}
	if w := get(h, "/api/v1/usage/table?from=1&to=2&group=effort"); w.Code != http.StatusOK {
		t.Fatalf("effort table: %d %s", w.Code, w.Body)
	}
	if st.gotTable.Group != store.GroupEffort {
		t.Errorf("group = %q", st.gotTable.Group)
	}
	// Which measures a group supports is the store's call.
	useStoreErrors(t)
	st.err = errors.Join(errors.New("measure errors cannot be grouped by token_type"), errBadQuery)
	wantError(t, get(h, "/api/v1/usage/series?from=1&to=2&measure=errors&group=token_type&bucket=day"),
		http.StatusBadRequest, codeBadRequest, "token_type")
}

func TestStats(t *testing.T) {
	st := newFakeStore()
	h := New(testDeps(st))

	w := get(h, "/api/v1/stats/heads?from=100&to=200&agent=codex&origin=automation&model=gpt-5&project_id=3")
	if w.Code != http.StatusOK {
		t.Fatalf("heads: %d %s", w.Code, w.Body)
	}
	if want := (store.Filter{From: 100, To: 200, Agent: "codex", Origin: "automation", Model: "gpt-5", ProjectID: 3}); st.gotFilter != want {
		t.Errorf("heads filter = %+v, want %+v", st.gotFilter, want)
	}
	if body := w.Body.String(); !strings.Contains(body, `"cost_per_turn_usd":null`) || !strings.Contains(body, `"tool_failure_rate":null`) {
		t.Errorf("heads nil rates not encoded as null: %s", body)
	}
	p50, rate := int64(1200), 12.5
	st.headsRes = store.HeadSummary{From: 100, To: 200, Current: store.Heads{CostUSD: 3, Turns: 2, TurnP50MS: &p50, InterruptRate: &rate}}
	if got := decode[store.HeadSummary](t, get(h, "/api/v1/stats/heads?from=100&to=200")); !reflect.DeepEqual(got, st.headsRes) {
		t.Errorf("heads body = %+v", got)
	}

	w = get(h, "/api/v1/stats/cache?from=1&to=2&bucket=hour&tz=Asia/Tokyo&model=m")
	if w.Code != http.StatusOK {
		t.Fatalf("cache: %d %s", w.Code, w.Body)
	}
	want := store.StatsQuery{Filter: store.Filter{From: 1, To: 2, Model: "m"}, Bucket: "hour", TZ: "Asia/Tokyo"}
	if st.gotStats != want {
		t.Errorf("cache query = %+v, want %+v", st.gotStats, want)
	}
	body := w.Body.String()
	for _, f := range []string{"buckets", "hit_rate", "miss", "sessions"} {
		if !strings.Contains(body, `"`+f+`":[]`) {
			t.Errorf("cache %s is not []: %s", f, body)
		}
	}
	st.cacheRes = store.CacheStats{Miss: []store.MissSeries{{Cause: store.MissAppend}}}
	if body := get(h, "/api/v1/stats/cache?from=1&to=2&bucket=day").Body.String(); !strings.Contains(body, `"values":[]`) {
		t.Errorf("miss values not []: %s", body)
	}
	st.cacheRes = store.CacheStats{
		Buckets: []int64{1}, HitRate: []*float64{&rate},
		Miss:     []store.MissSeries{{Cause: store.MissStart, Values: []float64{0.5}, CostUSD: 0.5, Tokens: 9, Requests: 1}},
		Current:  store.CacheTotals{Requests: 4, HitRate: &rate},
		Sessions: []store.RebuildSession{{SessionID: "cc:x", Title: "x", Rebuilds: 2, ExtraUSD: 1}},
	}
	if got := decode[store.CacheStats](t, get(h, "/api/v1/stats/cache?from=1&to=2&bucket=day")); !reflect.DeepEqual(got, st.cacheRes) {
		t.Errorf("cache body = %+v", got)
	}

	w = get(h, "/api/v1/stats/context?from=5&to=9&bucket=week&origin=human")
	if w.Code != http.StatusOK {
		t.Fatalf("context: %d %s", w.Code, w.Body)
	}
	want = store.StatsQuery{Filter: store.Filter{From: 5, To: 9, Origin: "human"}, Bucket: "week"}
	if st.gotStats != want {
		t.Errorf("context query = %+v, want %+v", st.gotStats, want)
	}
	body = w.Body.String()
	for _, f := range []string{"buckets", "p50", "p90", "bands", "start"} {
		if !strings.Contains(body, `"`+f+`":[]`) {
			t.Errorf("context %s is not []: %s", f, body)
		}
	}
	st.contextRes = store.ContextStats{
		Buckets: []int64{5}, P50: []*int64{&p50}, P90: []*int64{nil},
		Bands: []store.ContextBand{{Min: 0, Max: 50_000, Requests: 3, CostUSD: 1}},
		Start: []store.StartContext{{Agent: "codex", Sessions: 2, P50: 7}},
	}
	if got := decode[store.ContextStats](t, get(h, "/api/v1/stats/context?from=5&to=9&bucket=day")); !reflect.DeepEqual(got, st.contextRes) {
		t.Errorf("context body = %+v", got)
	}

	useStoreErrors(t)
	st.err = errBadQuery
	wantError(t, get(h, "/api/v1/stats/context?from=5&to=9&bucket=day"), http.StatusBadRequest, codeBadRequest)
}

func TestStatsPhase2(t *testing.T) {
	st := newFakeStore()
	h := New(testDeps(st))

	for _, path := range []string{"/api/v1/stats/models", "/api/v1/stats/tools"} {
		w := get(h, path+"?from=100&to=200&agent=codex&origin=human&model=gpt-5&project_id=3")
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		if want := (store.Filter{From: 100, To: 200, Agent: "codex", Origin: "human", Model: "gpt-5", ProjectID: 3}); st.gotFilter != want {
			t.Errorf("%s filter = %+v, want %+v", path, st.gotFilter, want)
		}
		if body := strings.TrimSpace(w.Body.String()); body != "[]" {
			t.Errorf("%s empty body = %s", path, body)
		}
	}
	p50, rate := int64(40), 25.0
	st.modelRows = []store.ModelEffortRow{{Agent: "codex", Model: "gpt-5", Effort: "high", Requests: 3, CostUSD: 1.5, InputSideTokens: 9, OutputTokens: 4}}
	if got := decode[[]store.ModelEffortRow](t, get(h, "/api/v1/stats/models?from=1&to=2")); !reflect.DeepEqual(got, st.modelRows) {
		t.Errorf("models body = %+v", got)
	}
	st.toolRows = []store.ToolRow{{Agent: "claude-code", Name: "Bash", Kind: "exec", Calls: 30, Outcomes: 25, Failures: 5,
		FailureRate: &rate, LoopFailures: 3, Timed: 20, P50MS: &p50, ResultChars: 900, LargeResults: 1}}
	w := get(h, "/api/v1/stats/tools?from=1&to=2")
	if got := decode[[]store.ToolRow](t, w); !reflect.DeepEqual(got, st.toolRows) {
		t.Errorf("tools body = %+v", got)
	}
	st.toolRows = []store.ToolRow{{Name: "Read"}}
	if body := get(h, "/api/v1/stats/tools?from=1&to=2").Body.String(); !strings.Contains(body, `"failure_rate":null`) || !strings.Contains(body, `"p50_ms":null`) {
		t.Errorf("tool nil values not null: %s", body)
	}

	w = get(h, "/api/v1/stats/turns?from=1&to=2&bucket=hour&tz=Asia/Tokyo&origin=automation")
	if w.Code != http.StatusOK {
		t.Fatalf("turns: %d %s", w.Code, w.Body)
	}
	want := store.StatsQuery{Filter: store.Filter{From: 1, To: 2, Origin: "automation"}, Bucket: "hour", TZ: "Asia/Tokyo"}
	if st.gotStats != want {
		t.Errorf("turns query = %+v, want %+v", st.gotStats, want)
	}
	body := w.Body.String()
	for _, f := range []string{"buckets", "turns", "timed", "p50", "p90", "interrupted", "interrupt_rate", "time", "by_model"} {
		if !strings.Contains(body, `"`+f+`":[]`) {
			t.Errorf("turns %s is not []: %s", f, body)
		}
	}
	st.turnsRes = store.TurnStats{
		Time:    []store.TimeSeries{{Part: store.TimeModel}},
		ByModel: []store.TurnModelSeries{{Model: "m1"}},
	}
	if body := get(h, "/api/v1/stats/turns?from=1&to=2&bucket=day").Body.String(); !strings.Contains(body, `"values":[]`) ||
		!strings.Contains(body, `"by_model":[{"model":"m1","timed":[],"p50":[],"p90":[]`) {
		t.Errorf("turns nested slices not []: %s", body)
	}
	st.turnsRes = store.TurnStats{
		Buckets: []int64{1}, Turns: []int64{4}, Timed: []int64{3}, P50: []*int64{&p50}, P90: []*int64{nil},
		Interrupted: []int64{1}, InterruptRate: []*float64{nil},
		Time: []store.TimeSeries{{Part: store.TimeWait, Values: []int64{3}, TotalMS: 3},
			{Part: store.TimeModel, Values: []int64{7}, TotalMS: 7}, {Part: store.TimeOther, Values: []int64{2}, TotalMS: 2}},
		ByModel: []store.TurnModelSeries{{
			Model: "m1", Timed: []int64{3}, P50: []*int64{&p50}, P90: []*int64{nil},
			Current:         store.TurnModelTotals{Turns: 4, Timed: 3, P50MS: &p50},
			DayCurrentP50MS: &p50,
		}},
		DayCompare: store.TurnDayCompare{CurrentFrom: 100, CurrentTo: 200, PreviousFrom: 10, PreviousTo: 100},
		Current:    store.TurnTotals{Turns: 4, Timed: 3, P50MS: &p50, Interrupted: 1, WaitMS: 3, ModelMS: 7, OtherMS: 2},
	}
	if got := decode[store.TurnStats](t, get(h, "/api/v1/stats/turns?from=1&to=2&bucket=day")); !reflect.DeepEqual(got, st.turnsRes) {
		t.Errorf("turns body = %+v", got)
	}

	w = get(h, "/api/v1/stats/errors?from=5&to=9&bucket=week&agent=claude-code")
	if w.Code != http.StatusOK {
		t.Fatalf("errors: %d %s", w.Code, w.Body)
	}
	want = store.StatsQuery{Filter: store.Filter{From: 5, To: 9, Agent: "claude-code"}, Bucket: "week"}
	if st.gotStats != want {
		t.Errorf("errors query = %+v, want %+v", st.gotStats, want)
	}
	body = w.Body.String()
	for _, f := range []string{"buckets", "series", "api_error_rate", "tool_failure_rate"} {
		if !strings.Contains(body, `"`+f+`":[]`) {
			t.Errorf("errors %s is not []: %s", f, body)
		}
	}
	if strings.Contains(body, `"other"`) || !strings.Contains(body, `"api_errors":null`) {
		t.Errorf("errors other or null api_errors: %s", body)
	}
	st.errorsRes = store.ErrorStats{Series: []store.ErrorSeries{{Key: "llm:rate_limit"}}}
	if body := get(h, "/api/v1/stats/errors?from=1&to=2&bucket=day").Body.String(); !strings.Contains(body, `"values":[]`) {
		t.Errorf("series values not []: %s", body)
	}
	n := int64(2)
	st.errorsRes = store.ErrorStats{
		Buckets: []int64{5}, APIErrorRate: []*float64{&rate}, ToolFailureRate: []*float64{nil},
		Series: []store.ErrorSeries{
			{Key: "tool:Bash", Type: "tool", Kind: "exec", Name: "Bash", Values: []int64{3}, Total: 3},
			{Key: "other", Name: "other", Values: []int64{1}, Total: 1},
		},
		Other:   []string{"rate_limit"},
		Current: store.ErrorTotals{APIRequests: 8, APIErrors: &n, APIErrorRate: &rate, ToolCalls: 10, ToolFailures: 4},
	}
	if got := decode[store.ErrorStats](t, get(h, "/api/v1/stats/errors?from=1&to=2&bucket=day")); !reflect.DeepEqual(got, st.errorsRes) {
		t.Errorf("errors body = %+v", got)
	}

	useStoreErrors(t)
	st.err = errBadQuery
	for _, path := range []string{"/api/v1/stats/models?from=1&to=2", "/api/v1/stats/tools?from=1&to=2",
		"/api/v1/stats/turns?from=1&to=2&bucket=day", "/api/v1/stats/errors?from=1&to=2&bucket=day"} {
		wantError(t, get(h, path), http.StatusBadRequest, codeBadRequest)
	}
}

func TestStatsLimits(t *testing.T) {
	st := newFakeStore()
	h := New(testDeps(st))

	w := get(h, "/api/v1/stats/limits?from=5&to=9&bucket=hour&agent=codex")
	if w.Code != http.StatusOK {
		t.Fatalf("limits: %d %s", w.Code, w.Body)
	}
	want := store.StatsQuery{Filter: store.Filter{From: 5, To: 9, Agent: "codex"}, Bucket: "hour"}
	if st.gotStats != want {
		t.Errorf("limits query = %+v, want %+v", st.gotStats, want)
	}
	if body := w.Body.String(); body != `{"buckets":[],"series":[]}`+"\n" {
		t.Errorf("limits empty body = %s", body)
	}
	pct := 40.0
	st.limitRes = store.LimitStats{Buckets: []int64{5, 7}, Series: []store.LimitSeries{
		{Agent: "codex", WindowMinutes: 10080, Used: []*float64{nil, &pct}, Total: 40, Max: 40, First: 3},
	}}
	if got := decode[store.LimitStats](t, get(h, "/api/v1/stats/limits?from=5&to=9&bucket=day")); !reflect.DeepEqual(got, st.limitRes) {
		t.Errorf("limits body = %+v", got)
	}

	useStoreErrors(t)
	st.err = errBadQuery
	wantError(t, get(h, "/api/v1/stats/limits?from=5&to=9&bucket=day"), http.StatusBadRequest, codeBadRequest)
}

func TestStatsLimitYield(t *testing.T) {
	st := newFakeStore()
	h := New(testDeps(st))

	w := get(h, "/api/v1/stats/limit-yield?from=5&to=9&agent=codex")
	if w.Code != http.StatusOK {
		t.Fatalf("limit yield: %d %s", w.Code, w.Body)
	}
	if want := (store.Filter{From: 5, To: 9, Agent: "codex"}); st.gotFilter != want {
		t.Errorf("limit yield filter = %+v, want %+v", st.gotFilter, want)
	}
	if body := w.Body.String(); body != `{"windows":[]}`+"\n" {
		t.Errorf("limit yield empty body = %s", body)
	}
	cost := 4.7
	st.yieldRes = store.LimitYield{Windows: []store.LimitYieldWindow{{
		Agent: "codex", WindowMinutes: 10080, Segments: 3, NoLocal: 1,
		Models: []store.LimitYieldRow{{Model: "gpt-a", Segments: 2, Tokens: 3e7, TokensP25: 2e7, TokensP75: 4e7, Uncached: 6e5, Output: 8e4, CostUSD: &cost}},
		Cycles: []store.LimitYieldCycle{{ResetsAt: 20, Start: 10, Models: []store.LimitYieldRow{{Model: "gpt-a", Segments: 2, Tokens: 3e7}}}},
	}}}
	if got := decode[store.LimitYield](t, get(h, "/api/v1/stats/limit-yield?from=5&to=9")); !reflect.DeepEqual(got, st.yieldRes) {
		t.Errorf("limit yield body = %+v", got)
	}

	useStoreErrors(t)
	st.err = errBadQuery
	wantError(t, get(h, "/api/v1/stats/limit-yield?from=5&to=9"), http.StatusBadRequest, codeBadRequest)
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
	if st.gotSessions.Limit != defaultLimit || st.gotSessions.Cursor != "" || st.gotSessions.Active {
		t.Errorf("defaults: %+v", st.gotSessions)
	}
	get(h, "/api/v1/sessions?from=1&to=2&active=1")
	if !st.gotSessions.Active {
		t.Errorf("active=1: %+v", st.gotSessions)
	}
	wantError(t, get(h, "/api/v1/sessions?from=1&to=2&active=yes"), http.StatusBadRequest, codeBadRequest)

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
		"/api/v1/spans":                                                             "turn",
		"/api/v1/usage/table?" + r + "&group=x":                                     "group",
		"/api/v1/usage/table?to=2&group=model":                                      "from",
		"/api/v1/sessions?from=1":                                                   "to",
		"/api/v1/sessions?" + r + "&limit=0":                                        "limit",
		"/api/v1/sessions?" + r + "&limit=201":                                      "limit",
		"/api/v1/sessions?" + r + "&limit=ten":                                      "limit",
		"/api/v1/reconcile?from=abc":                                                "from",
		"/api/v1/stats/heads":                                                       "from",
		"/api/v1/stats/heads?from=1":                                                "to",
		"/api/v1/stats/heads?from=2&to=1":                                           "from",
		"/api/v1/stats/heads?" + r + "&agent=x":                                     "agent",
		"/api/v1/stats/cache?" + r:                                                  "bucket",
		"/api/v1/stats/cache?" + r + "&bucket=month":                                "bucket",
		"/api/v1/stats/cache?" + r + "&bucket=day&tz=Nowhere/City":                  "tz",
		"/api/v1/stats/cache?to=2&bucket=day":                                       "from",
		"/api/v1/stats/context?" + r:                                                "bucket",
		"/api/v1/stats/context?from=1&bucket=day":                                   "to",
		"/api/v1/stats/context?" + r + "&bucket=day&origin=robot":                   "origin",
		"/api/v1/stats/context?" + r + "&bucket=day&tz=Nowhere/City":                "tz",
		"/api/v1/usage/series?" + r + "&measure=cost&group=effort_level&bucket=day": "group",
		"/api/v1/stats/models":                                                      "from",
		"/api/v1/stats/models?from=1":                                               "to",
		"/api/v1/stats/models?" + r + "&project_id=x":                               "project_id",
		"/api/v1/stats/tools?to=2":                                                  "from",
		"/api/v1/stats/tools?" + r + "&origin=robot":                                "origin",
		"/api/v1/stats/turns?" + r:                                                  "bucket",
		"/api/v1/stats/turns?from=2&to=1&bucket=day":                                "from",
		"/api/v1/stats/turns?" + r + "&bucket=day&tz=Nowhere/City":                  "tz",
		"/api/v1/stats/errors?" + r + "&bucket=year":                                "bucket",
		"/api/v1/stats/errors?from=1&bucket=day":                                    "to",
		"/api/v1/stats/errors?" + r + "&bucket=day&agent=gemini":                    "agent",
		"/api/v1/stats/limits?" + r:                                                 "bucket",
		"/api/v1/stats/limits?to=2&bucket=day":                                      "from",
		"/api/v1/stats/limit-yield?from=1":                                          "to",
		"/api/v1/stats/limit-yield?" + r + "&agent=gemini":                          "agent",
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

	// Paths valid on the system the test runs on; claudecode tests the rule
	// for each system.
	for _, v := range []string{"", "~/sl.json", "/tmp/sl.json", filepath.Join(t.TempDir(), "sl.json")} {
		body, _ := json.Marshal(map[string]string{"claude_statusline_file": v})
		w := serve(h, request(http.MethodPut, "/api/v1/settings", bytes.NewReader(body)))
		if w.Code != http.StatusOK || st.settings["claude_statusline_file"] != v {
			t.Errorf("claude_statusline_file %q: status %d, stored %q", v, w.Code, st.settings["claude_statusline_file"])
		}
	}
}

func TestTrayHiddenLimits(t *testing.T) {
	h := New(testDeps(newFakeStore()))
	for _, v := range []string{"kimi-code", "codex,claude-code,agy,kimi-code", ""} {
		body := strings.NewReader(`{"tray_hidden_limits":"` + v + `"}`)
		w := serve(h, request(http.MethodPut, "/api/v1/settings", body))
		if w.Code != http.StatusOK {
			t.Fatalf("PUT %q: %d %s", v, w.Code, w.Body)
		}
		got := decode[map[string]string](t, get(h, "/api/v1/settings"))
		if got["tray_hidden_limits"] != v {
			t.Fatalf("GET after saving %q: %v", v, got)
		}
	}
	for _, v := range []string{"other", "codex,", "agy,agy"} {
		body := strings.NewReader(`{"tray_hidden_limits":"` + v + `"}`)
		wantError(t, serve(h, request(http.MethodPut, "/api/v1/settings", body)), http.StatusBadRequest, codeBadRequest, "tray_hidden_limits")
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
		prices.SetRefreshed(map[string]pricing.Price{"fresh": {Input: 3}}, time.Now())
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
	if e := decode[[]pricing.Entry](t, w); len(e) != 1 || e[0].Model != "fresh" || e[0].Source != pricing.SourceRefreshed {
		t.Errorf("response = %+v", e)
	}
	if v, _, _ := st.Setting(context.Background(), PriceFingerprintSetting); v != prices.Fingerprint() {
		t.Errorf("fingerprint setting = %q, want the table's %q", v, prices.Fingerprint())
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
