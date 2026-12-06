package update

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func client(endpoint, current, cachePath string, clk *clock) *Client {
	return New(Options{
		Current: current, Endpoint: endpoint, CachePath: cachePath, UserAgent: testUA,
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

func TestSavedURLOutsideTheReleasesIsReplaced(t *testing.T) {
	clk := newClock()
	path := filepath.Join(t.TempDir(), CacheFilename)
	body := fmt.Sprintf(`{"checked_at":%d,"latest":"0.1.1","url":"https://evil.example/","next_at":%d}`,
		clk.now().UnixMilli(), clk.now().Add(time.Hour).UnixMilli())
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	up := newUpstream(t, status(http.StatusInternalServerError))
	got := client(up.URL, "0.1.0", path, clk).Get(context.Background())
	if got.State != StateAvailable || got.URL != ReleasesURL+"tag/v0.1.1" || up.hits.Load() != 0 {
		t.Fatalf("%+v after %d requests", got, up.hits.Load())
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
