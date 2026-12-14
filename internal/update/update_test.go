package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testUA = "TokenDot/test (+https://github.com/710leo/tokendot)"

// release is a GitHub reply for the latest release, trimmed to a few fields.
func release(tag string) string {
	return fmt.Sprintf(`{"tag_name":%q,"html_url":"https://github.com/710leo/tokendot/releases/tag/%s","draft":false,"prerelease":false,"body":"notes"}`, tag, tag)
}

// upstream is a fake GitHub API whose reply the test sets.
type upstream struct {
	*httptest.Server
	hits  atomic.Int32
	mu    sync.Mutex
	reply func(w http.ResponseWriter)
}

func newUpstream(t *testing.T, reply func(w http.ResponseWriter)) *upstream {
	u := &upstream{reply: reply}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits.Add(1)
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodGet || r.URL.RawQuery != "" || len(body) > 0 || r.Header.Get("User-Agent") != testUA ||
			r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("unexpected request: %s %s, body %q, headers %v", r.Method, r.URL, body, r.Header)
		}
		u.mu.Lock()
		reply := u.reply
		u.mu.Unlock()
		reply(w)
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *upstream) set(reply func(w http.ResponseWriter)) {
	u.mu.Lock()
	u.reply = reply
	u.mu.Unlock()
}

func ok(body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { io.WriteString(w, body) }
}

func status(code int) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { w.WriteHeader(code) }
}

// clock is a settable time source.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

func newClock() *clock { return &clock{t: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)} }

// unavailable is a server that answers every request with 503.
func unavailable(t *testing.T) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	t.Cleanup(s.Close)
	return s
}

// downPage stands for GitHub's release page while it is down.
var downPage string

func TestMain(m *testing.M) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	downPage = s.URL
	code := m.Run()
	s.Close()
	os.Exit(code)
}

// client asks only the fake GitHub API at endpoint: the feed is skipped, as
// with DO_NOT_TRACK set, and GitHub's release page is down.
func client(endpoint, current, cachePath string, clk *clock) *Client {
	return New(Options{
		Current: current, Endpoint: endpoint, Page: downPage, NoFeed: true, CachePath: cachePath, UserAgent: testUA,
		Now: clk.now, Logger: slog.New(slog.DiscardHandler),
	})
}

func TestStates(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name, current string
		reply         func(http.ResponseWriter)
		want          Status
	}{
		{"newer release", "0.1.0", ok(release("v0.1.1")),
			Status{State: StateAvailable, Latest: "0.1.1", URL: ReleasesURL + "tag/v0.1.1"}},
		{"same release", "v0.1.1", ok(release("v0.1.1")),
			Status{State: StateCurrent, Latest: "0.1.1", URL: ReleasesURL + "tag/v0.1.1"}},
		{"build after the latest tag", "v0.1.1-3-gabc1234-dirty", ok(release("v0.1.1")),
			Status{State: StateCurrent, Latest: "0.1.1", URL: ReleasesURL + "tag/v0.1.1"}},
		{"build after an older tag", "v0.1.0-3-gabc1234", ok(release("v0.1.1")),
			Status{State: StateAvailable, Latest: "0.1.1", URL: ReleasesURL + "tag/v0.1.1"}},
		{"pre-release ahead of the stable release", "0.2.0-beta.1", ok(release("v0.1.9")),
			Status{State: StateCurrent, Latest: "0.1.9", URL: ReleasesURL + "tag/v0.1.9"}},
		{"pre-release of the stable release", "v0.2.0-beta-2-g1234567", ok(release("v0.2.0")),
			Status{State: StateAvailable, Latest: "0.2.0", URL: ReleasesURL + "tag/v0.2.0"}},
		{"older release", "0.3.0", ok(release("0.2.0")),
			Status{State: StateCurrent, Latest: "0.2.0", URL: ReleasesURL + "tag/0.2.0"}},
		{"build metadata is not shown", "0.1.0", ok(release("v0.1.1+build.5")),
			Status{State: StateAvailable, Latest: "0.1.1", URL: ReleasesURL + "tag/v0.1.1+build.5"}},
		{"build metadata takes no part in comparing", "0.1.1", ok(release("v0.1.1+build.5")),
			Status{State: StateCurrent, Latest: "0.1.1", URL: ReleasesURL + "tag/v0.1.1+build.5"}},
		{"no published release", "0.1.0", status(http.StatusNotFound), Status{State: StateCurrent}},
		{"server error", "0.1.0", status(http.StatusBadGateway), Status{State: StateUnknown}},
		{"rate limited", "0.1.0", status(http.StatusForbidden), Status{State: StateUnknown}},
		{"malformed reply", "0.1.0", ok(`{"tag_name":`), Status{State: StateUnknown}},
		{"tag that is not a version", "0.1.0", ok(release("nightly")), Status{State: StateUnknown}},
	} {
		t.Run(c.name, func(t *testing.T) {
			clk := newClock()
			up := newUpstream(t, c.reply)
			got := client(up.URL, c.current, "", clk).Get(ctx)
			want := c.want
			want.Current = c.current
			if want.State == StateCurrent || want.State == StateAvailable {
				want.CheckedAt = clk.now().UnixMilli()
			}
			if got != want || up.hits.Load() != 1 {
				t.Fatalf("got %+v after %d requests, want %+v after 1", got, up.hits.Load(), want)
			}
		})
	}
}

func TestUnparsableVersionMakesNoRequest(t *testing.T) {
	up := newUpstream(t, ok(release("v0.1.1")))
	for _, current := range []string{"dev", "e88f67b", "e88f67b-dirty", ""} {
		if got := client(up.URL, current, "", newClock()).Get(context.Background()); got != Unknown(current) {
			t.Errorf("%q: %+v", current, got)
		}
	}
	if n := up.hits.Load(); n != 0 {
		t.Fatalf("%d requests", n)
	}
}

func TestChecksAtMostOnceADay(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	up := newUpstream(t, ok(release("v0.1.0")))
	c := client(up.URL, "0.1.0", "", clk)
	first := c.Get(ctx)
	if first.State != StateCurrent || up.hits.Load() != 1 {
		t.Fatalf("first: %+v, %d requests", first, up.hits.Load())
	}
	up.set(ok(release("v0.1.1")))
	clk.add(23*time.Hour + 59*time.Minute)
	if got := c.Get(ctx); got != first || up.hits.Load() != 1 {
		t.Fatalf("within a day: %+v, %d requests", got, up.hits.Load())
	}
	clk.add(time.Minute)
	if got := c.Get(ctx); got.State != StateAvailable || got.Latest != "0.1.1" || got.CheckedAt != clk.now().UnixMilli() || up.hits.Load() != 2 {
		t.Fatalf("a day later: %+v, %d requests", got, up.hits.Load())
	}
}

func TestFailureWaitsAnHourAndKeepsTheLastAnswer(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	up := newUpstream(t, ok(release("v0.1.1")))
	c := client(up.URL, "0.1.0", "", clk)
	answer := c.Get(ctx)
	if answer.State != StateAvailable {
		t.Fatalf("first: %+v", answer)
	}
	up.set(status(http.StatusInternalServerError))
	clk.add(24 * time.Hour)
	if got := c.Get(ctx); got != answer || up.hits.Load() != 2 {
		t.Fatalf("failed check: %+v after %d requests, want the stale %+v", got, up.hits.Load(), answer)
	}
	clk.add(59 * time.Minute)
	if got := c.Get(ctx); got != answer || up.hits.Load() != 2 {
		t.Fatalf("within the hour: %+v after %d requests", got, up.hits.Load())
	}
	up.set(ok(release("v0.1.2")))
	clk.add(time.Minute)
	if got := c.Get(ctx); got.Latest != "0.1.2" || up.hits.Load() != 3 {
		t.Fatalf("an hour later: %+v after %d requests", got, up.hits.Load())
	}
}

func TestRateLimitWaitsUntilItsReset(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	reset := clk.now().Add(3 * time.Hour)
	up := newUpstream(t, func(w http.ResponseWriter) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
		w.WriteHeader(http.StatusForbidden)
	})
	c := client(up.URL, "0.1.0", "", clk)
	if got := c.Get(ctx); got.State != StateUnknown {
		t.Fatalf("rate limited: %+v", got)
	}
	up.set(ok(release("v0.1.1")))
	clk.add(2 * time.Hour)
	c.Get(ctx)
	if n := up.hits.Load(); n != 1 {
		t.Fatalf("asked again before the reset: %d requests", n)
	}
	clk.add(time.Hour)
	if got := c.Get(ctx); got.State != StateAvailable || up.hits.Load() != 2 {
		t.Fatalf("after the reset: %+v, %d requests", got, up.hits.Load())
	}
}

func TestRetryAfter(t *testing.T) {
	now := newClock().now()
	reset := strconv.FormatInt(now.Add(3*time.Hour).Unix(), 10)
	for _, c := range []struct {
		name    string
		headers map[string]string
		want    time.Duration
	}{
		{"seconds", map[string]string{"Retry-After": "120"}, 2 * time.Minute},
		{"date", map[string]string{"Retry-After": now.Add(2 * time.Hour).Format(http.TimeFormat)}, 2 * time.Hour},
		{"zero", map[string]string{"Retry-After": "0", "X-RateLimit-Remaining": "0", "X-RateLimit-Reset": reset}, 0},
		{"Retry-After wins", map[string]string{"Retry-After": "120", "X-RateLimit-Remaining": "0", "X-RateLimit-Reset": reset}, 2 * time.Minute},
		{"rate limit reset", map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": reset}, 3 * time.Hour},
		{"unreadable Retry-After falls back to the reset", map[string]string{"Retry-After": "soon", "X-RateLimit-Remaining": "0", "X-RateLimit-Reset": reset}, 3 * time.Hour},
		{"negative Retry-After falls back to the reset", map[string]string{"Retry-After": "-5", "X-RateLimit-Remaining": "0", "X-RateLimit-Reset": reset}, 3 * time.Hour},
		{"unreadable Retry-After without a limit", map[string]string{"Retry-After": "soon"}, 0},
		{"limit not exhausted", map[string]string{"X-RateLimit-Remaining": "5", "X-RateLimit-Reset": reset}, 0},
		{"capped at a day", map[string]string{"Retry-After": "604800"}, checkInterval},
	} {
		h := http.Header{}
		for k, v := range c.headers {
			h.Set(k, v)
		}
		if got := retryAfter(h, now); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestNetworkErrorIsUnknown(t *testing.T) {
	up := newUpstream(t, ok(release("v0.1.1")))
	endpoint := up.URL
	up.Close()
	c := client(endpoint, "0.1.0", "", newClock())
	if got := c.Get(context.Background()); got != Unknown("0.1.0") {
		t.Fatalf("%+v", got)
	}
}

func TestRestartUsesTheSavedAnswer(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	path := filepath.Join(t.TempDir(), CacheFilename)
	up := newUpstream(t, ok(release("v0.1.1")))
	answer := client(up.URL, "0.1.0", path, clk).Get(ctx)
	if answer.State != StateAvailable || up.hits.Load() != 1 {
		t.Fatalf("first: %+v", answer)
	}

	clk.add(time.Hour)
	if got := client(up.URL, "0.1.0", path, clk).Get(ctx); got != answer || up.hits.Load() != 1 {
		t.Fatalf("after a restart: %+v after %d requests, want %+v", got, up.hits.Load(), answer)
	}
	// After updating to that release the same answer reads as current.
	if got := client(up.URL, "0.1.1", path, clk).Get(ctx); got.State != StateCurrent || up.hits.Load() != 1 {
		t.Fatalf("after updating: %+v after %d requests", got, up.hits.Load())
	}

	// A failure is remembered too: a restart within the hour does not ask again.
	up.set(status(http.StatusServiceUnavailable))
	clk.add(23 * time.Hour)
	if got := client(up.URL, "0.1.0", path, clk).Get(ctx); got != answer || up.hits.Load() != 2 {
		t.Fatalf("failed check: %+v after %d requests", got, up.hits.Load())
	}
	clk.add(30 * time.Minute)
	if got := client(up.URL, "0.1.0", path, clk).Get(ctx); got != answer || up.hits.Load() != 2 {
		t.Fatalf("restart after a failure: %+v after %d requests", got, up.hits.Load())
	}
}

func TestBrokenCacheFileIsIgnored(t *testing.T) {
	clk := newClock()
	path := filepath.Join(t.TempDir(), CacheFilename)
	up := newUpstream(t, ok(release("v0.1.1")))
	future := clk.now().Add(time.Hour).UnixMilli()
	for _, body := range []string{
		`not json`,
		fmt.Sprintf(`{"checked_at":1,"latest":"nightly","next_at":%d}`, future),
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		before := up.hits.Load()
		if got := client(up.URL, "0.1.0", path, clk).Get(context.Background()); got.State != StateAvailable || up.hits.Load() != before+1 {
			t.Fatalf("%s: %+v", body, got)
		}
	}
}

func TestSavedBuildMetadataIsNotShown(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	path := filepath.Join(t.TempDir(), CacheFilename)
	up := newUpstream(t, ok(release("v0.1.1+build.5")))
	if got := client(up.URL, "0.1.0", path, clk).Get(ctx); got.Latest != "0.1.1" {
		t.Fatalf("first: %+v", got)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rec record
	if err := json.Unmarshal(body, &rec); err != nil || rec.Latest != "0.1.1" || rec.URL != ReleasesURL+"tag/v0.1.1+build.5" {
		t.Fatalf("saved %s (%v)", body, err)
	}

	// A file written while the suffix was still kept loses it on reading.
	body = fmt.Appendf(nil, `{"checked_at":%d,"latest":"0.1.1+build.5","url":%q,"next_at":%d}`,
		clk.now().UnixMilli(), ReleasesURL+"tag/v0.1.1+build.5", clk.now().Add(time.Hour).UnixMilli())
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	got := client(up.URL, "0.1.0", path, clk).Get(ctx)
	if got.State != StateAvailable || got.Latest != "0.1.1" || got.URL != ReleasesURL+"tag/v0.1.1+build.5" || up.hits.Load() != 1 {
		t.Fatalf("old file: %+v after %d requests", got, up.hits.Load())
	}
}

func TestSavedURLOutsideTheReleasesIsReplaced(t *testing.T) {
	clk := newClock()
	path := filepath.Join(t.TempDir(), CacheFilename)
	up := newUpstream(t, status(http.StatusInternalServerError))
	// The tag of a saved answer is not kept and may lack the "v" ("0.2.0"),
	// so a link rebuilt from the version alone could name a tag that does
	// not exist.
	for _, latest := range []string{"0.1.1", "0.2.0"} {
		for _, link := range []string{"https://evil.example/", ReleasesURL + "../../evil", ReleasesURL + "tag/v" + latest + "?x=1", ""} {
			body := fmt.Sprintf(`{"checked_at":%d,"latest":%q,"url":%q,"next_at":%d}`,
				clk.now().UnixMilli(), latest, link, clk.now().Add(time.Hour).UnixMilli())
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			got := client(up.URL, "0.1.0", path, clk).Get(context.Background())
			if got.State != StateAvailable || got.Latest != latest || got.URL != ReleasesURL+"latest" || up.hits.Load() != 0 {
				t.Fatalf("%s: %+v after %d requests", body, got, up.hits.Load())
			}
		}
	}
}

func TestClockTurnedBackChecksAgain(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	up := newUpstream(t, ok(release("v0.1.0")))
	c := client(up.URL, "0.1.0", "", clk)
	c.Get(ctx)
	clk.add(-48 * time.Hour)
	c.Get(ctx)
	if n := up.hits.Load(); n != 2 {
		t.Fatalf("%d requests", n)
	}
}

func TestReleaseURL(t *testing.T) {
	for _, c := range []struct{ tag, html, want string }{
		{"v0.1.1", ReleasesURL + "tag/v0.1.1", ReleasesURL + "tag/v0.1.1"},
		{"v0.1.1", "https://github.com/710leo/tokendot-evil/releases/tag/v0.1.1", ReleasesURL + "tag/v0.1.1"},
		{"v0.1.1", "https://github.com/evil/tokendot/releases/tag/v0.1.1", ReleasesURL + "tag/v0.1.1"},
		{"v0.1.1", "http://github.com/710leo/tokendot/releases/tag/v0.1.1", ReleasesURL + "tag/v0.1.1"},
		{"v0.1.1", ReleasesURL + "../../evil/releases", ReleasesURL + "tag/v0.1.1"},
		{"v0.1.1", ReleasesURL + "%2e%2e/%2e%2e/evil", ReleasesURL + "tag/v0.1.1"},
		{"v0.1.1", ReleasesURL + "tag/v0.1.1?x=1", ReleasesURL + "tag/v0.1.1"},
		{"v0.1.1", ReleasesURL + "tag/v0.1.1#x", ReleasesURL + "tag/v0.1.1"},
		{"v0.1.1", "", ReleasesURL + "tag/v0.1.1"},
		{"v0.1.1-rc.1", "", ReleasesURL + "tag/v0.1.1-rc.1"},
	} {
		if got := releaseURL(c.tag, c.html); got != c.want {
			t.Errorf("releaseURL(%q, %q) = %q, want %q", c.tag, c.html, got, c.want)
		}
	}
}

func TestCallersShareOneCheck(t *testing.T) {
	release1 := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once
	up := newUpstream(t, func(w http.ResponseWriter) {
		once.Do(func() { close(started) })
		<-release1
		io.WriteString(w, release("v0.1.1"))
	})
	c := client(up.URL, "0.1.0", "", newClock())

	// A caller that gives up does not cancel the check the others wait for.
	ctx, cancel := context.WithCancel(context.Background())
	gaveUp := make(chan Status, 1)
	go func() { gaveUp <- c.Get(ctx) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the check did not start")
	}
	cancel()
	select {
	case got := <-gaveUp:
		if got.State != StateUnknown {
			t.Fatalf("canceled caller: %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled caller is still waiting")
	}

	results := make(chan Status, 3)
	for range 3 {
		go func() { results <- c.Get(context.Background()) }()
	}
	time.Sleep(20 * time.Millisecond)
	close(release1)
	for range 3 {
		if got := <-results; got.State != StateAvailable {
			t.Fatalf("waiting caller: %+v", got)
		}
	}
	if n := up.hits.Load(); n != 1 {
		t.Fatalf("%d requests", n)
	}
}

// feedServer is a fake update feed that checks each request the way the
// feed sees it: a plain GET with the system and architecture in the
// User-Agent, and nothing that could identify the install.
func feedServer(t *testing.T, current string, reply func(w http.ResponseWriter)) *upstream {
	f := &upstream{reply: reply}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		want := fmt.Sprintf("TokenDot/%s (%s; %s; +https://github.com/710leo/tokendot)", current, runtime.GOOS, runtime.GOARCH)
		if r.Method != http.MethodGet || r.URL.Path != "/v1/latest" || r.URL.RawQuery != "" || r.Header.Get("User-Agent") != want ||
			r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("unexpected feed request: %s %s, headers %v", r.Method, r.URL, r.Header)
		}
		f.mu.Lock()
		reply := f.reply
		f.mu.Unlock()
		reply(w)
	}))
	t.Cleanup(f.Close)
	return f
}

func feedRelease(tag string) string {
	if tag == "" {
		return `{"version":"","tag":"","url":""}`
	}
	return fmt.Sprintf(`{"version":%q,"tag":%q,"url":"https://github.com/710leo/tokendot/releases/tag/%s"}`, displayVersion(tag), tag, tag)
}

// redirect is GitHub's latest release page, redirecting to target.
func redirect(target string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Location", target)
		w.WriteHeader(http.StatusFound)
	}
}

// chain is a client that asks the fake feed, API and page in turn.
func chain(feed, api, page, current string, clk *clock) *Client {
	return New(Options{
		Current: current, Feed: feed + "/v1/latest", Endpoint: api, Page: page, UserAgent: testUA,
		Now: clk.now, Logger: slog.New(slog.DiscardHandler),
	})
}

func TestFeedIsAskedFirst(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name, current, tag string
		want               Status
	}{
		{"newer release", "0.1.0", "v0.1.1", Status{State: StateAvailable, Latest: "0.1.1", URL: ReleasesURL + "tag/v0.1.1"}},
		{"same release", "0.1.1", "v0.1.1", Status{State: StateCurrent, Latest: "0.1.1", URL: ReleasesURL + "tag/v0.1.1"}},
		{"no published release", "0.1.0", "", Status{State: StateCurrent}},
	} {
		t.Run(c.name, func(t *testing.T) {
			clk := newClock()
			feed := feedServer(t, c.current, ok(feedRelease(c.tag)))
			api := newUpstream(t, ok(release("v9.9.9")))
			page := newUpstream(t, redirect(ReleasesURL+"tag/v9.9.9"))
			got := chain(feed.URL, api.URL, page.URL, c.current, clk).Get(ctx)
			want := c.want
			want.Current, want.CheckedAt = c.current, clk.now().UnixMilli()
			if got != want || feed.hits.Load() != 1 || api.hits.Load() != 0 || page.hits.Load() != 0 {
				t.Fatalf("got %+v after %d/%d/%d requests to the feed, API and page, want %+v after 1/0/0",
					got, feed.hits.Load(), api.hits.Load(), page.hits.Load(), want)
			}
		})
	}
}

func TestFeedPageOutsideTheReleasesIsReplaced(t *testing.T) {
	feed := feedServer(t, "0.1.0", ok(`{"version":"0.1.1","tag":"v0.1.1","url":"https://evil.example/"}`))
	got := chain(feed.URL, downPage, downPage, "0.1.0", newClock()).Get(context.Background())
	if got.State != StateAvailable || got.URL != ReleasesURL+"tag/v0.1.1" {
		t.Fatalf("%+v", got)
	}
}

func TestFallsBackToGitHubWhenTheFeedFails(t *testing.T) {
	for name, reply := range map[string]func(http.ResponseWriter){
		"server error":           status(http.StatusBadGateway),
		"malformed reply":        ok(`{"tag":`),
		"tag that is no version": ok(`{"version":"x","tag":"nightly","url":""}`),
	} {
		t.Run(name, func(t *testing.T) {
			feed := feedServer(t, "0.1.0", reply)
			api := newUpstream(t, ok(release("v0.1.1")))
			got := chain(feed.URL, api.URL, downPage, "0.1.0", newClock()).Get(context.Background())
			if got.State != StateAvailable || got.Latest != "0.1.1" || feed.hits.Load() != 1 || api.hits.Load() != 1 {
				t.Fatalf("got %+v after %d feed and %d API requests", got, feed.hits.Load(), api.hits.Load())
			}
		})
	}
}

func TestFallsBackToTheRedirectWhenTheAPIIsRateLimited(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	feed := unavailable(t)
	api := newUpstream(t, status(http.StatusForbidden))
	page := newUpstream(t, redirect(ReleasesURL+"tag/v0.1.1"))
	c := chain(feed.URL, api.URL, page.URL, "0.1.0", clk)
	got := c.Get(ctx)
	if got.State != StateAvailable || got.Latest != "0.1.1" || got.URL != ReleasesURL+"tag/v0.1.1" || page.hits.Load() != 1 {
		t.Fatalf("got %+v after %d page requests", got, page.hits.Load())
	}
	// An answer from the redirect counts as a check: none for a day.
	clk.add(23 * time.Hour)
	c.Get(ctx)
	if api.hits.Load() != 1 || page.hits.Load() != 1 {
		t.Fatalf("asked again within a day: %d API and %d page requests", api.hits.Load(), page.hits.Load())
	}
}

func TestRedirect(t *testing.T) {
	for _, c := range []struct {
		name, target string
		want         Status
	}{
		{"release", ReleasesURL + "tag/v0.1.1", Status{State: StateAvailable, Latest: "0.1.1", URL: ReleasesURL + "tag/v0.1.1"}},
		{"no published release", "https://github.com/710leo/tokendot/releases", Status{State: StateCurrent}},
		{"relative target", "/710leo/tokendot/releases/tag/v0.1.1", Status{State: StateUnknown}},
		{"another repository", "https://github.com/evil/tokendot/releases/tag/v0.1.1", Status{State: StateUnknown}},
		{"a path below the tag", ReleasesURL + "tag/v0.1.1/x", Status{State: StateUnknown}},
		{"a query", ReleasesURL + "tag/v0.1.1?x=1", Status{State: StateUnknown}},
		{"tag that is no version", ReleasesURL + "tag/nightly", Status{State: StateUnknown}},
	} {
		t.Run(c.name, func(t *testing.T) {
			clk := newClock()
			page := newUpstream(t, redirect(c.target))
			got := chain(downPage, downPage, page.URL, "0.1.0", clk).Get(context.Background())
			want := c.want
			want.Current = "0.1.0"
			if want.State != StateUnknown {
				want.CheckedAt = clk.now().UnixMilli()
			}
			if got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestPageThatDoesNotRedirectIsAFailure(t *testing.T) {
	page := newUpstream(t, ok("<html></html>"))
	if got := chain(downPage, downPage, page.URL, "0.1.0", newClock()).Get(context.Background()); got.State != StateUnknown {
		t.Fatalf("%+v", got)
	}
}

func TestNoFeedAsksGitHubDirectly(t *testing.T) {
	feed := feedServer(t, "0.1.0", ok(feedRelease("v0.1.1")))
	api := newUpstream(t, ok(release("v0.1.1")))
	c := New(Options{
		Current: "0.1.0", Feed: feed.URL + "/v1/latest", Endpoint: api.URL, Page: downPage, NoFeed: true, UserAgent: testUA,
		Now: newClock().now, Logger: slog.New(slog.DiscardHandler),
	})
	if got := c.Get(context.Background()); got.State != StateAvailable || feed.hits.Load() != 0 || api.hits.Load() != 1 {
		t.Fatalf("got %+v after %d feed and %d API requests", got, feed.hits.Load(), api.hits.Load())
	}
}

func TestDoNotTrack(t *testing.T) {
	for v, want := range map[string]bool{"": false, "0": false, "false": false, " FALSE ": false, "1": true, "true": true, "yes": true} {
		if got := DoNotTrack(v); got != want {
			t.Errorf("DoNotTrack(%q) = %v, want %v", v, got, want)
		}
	}
}
