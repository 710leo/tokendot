package api

import (
	"bufio"
	"context"
	"encoding/json"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/710leo/tokendot/internal/ingest"
	"github.com/710leo/tokendot/internal/webui"
)

// ------------------------------------------------------------------ SSE

type sseClient struct {
	resp  *http.Response
	lines chan string
}

// startSSE serves h on a real listener, whose base context is cancelled by
// the returned stop function to simulate server shutdown, and connects.
func startSSE(t *testing.T, h http.Handler, clientCtx context.Context) (*sseClient, context.CancelFunc) {
	t.Helper()
	baseCtx, stop := context.WithCancel(context.Background())
	ts := httptest.NewUnstartedServer(h)
	ts.Config.BaseContext = func(net.Listener) context.Context { return baseCtx }
	ts.Start()
	// Close waits for every handler to return, so a stuck stream fails the
	// test by timing out instead of leaking.
	t.Cleanup(func() { stop(); ts.Close() })

	req, err := http.NewRequestWithContext(clientCtx, http.MethodGet, ts.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q", ct)
	}
	c := &sseClient{resp: resp, lines: make(chan string)}
	go func() {
		defer close(c.lines)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			c.lines <- sc.Text()
		}
	}()
	return c, stop
}

func (c *sseClient) next(t *testing.T) (string, bool) {
	t.Helper()
	select {
	case l, ok := <-c.lines:
		return l, ok
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the stream")
		return "", false
	}
}

// event reads one "event:/data:" block as an ingest event.
func (c *sseClient) event(t *testing.T) (string, ingest.Event) {
	t.Helper()
	kind, data := c.rawEvent(t)
	var ev ingest.Event
	if err := json.Unmarshal([]byte(data), &ev); err != nil {
		t.Fatal(err)
	}
	return kind, ev
}

// rawEvent reads one "event:/data:" block, skipping comment lines.
func (c *sseClient) rawEvent(t *testing.T) (kind, data string) {
	t.Helper()
	for {
		l, ok := c.next(t)
		if !ok {
			t.Fatal("stream ended before an event")
		}
		switch {
		case strings.HasPrefix(l, "event: "):
			kind = strings.TrimPrefix(l, "event: ")
		case strings.HasPrefix(l, "data: "):
			data = strings.TrimPrefix(l, "data: ")
		case l == "" && kind != "":
			return kind, data
		}
	}
}

func (c *sseClient) waitEnd(t *testing.T) {
	t.Helper()
	for {
		if _, ok := c.next(t); !ok {
			return
		}
	}
}

func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("%s did not happen", what)
	}
}

func TestEvents(t *testing.T) {
	ing := newFakeIngest()
	d := testDeps(newFakeStore())
	d.Ingest = ing
	d.keepAlive = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	c, _ := startSSE(t, New(d), ctx)

	kind, ev := c.event(t)
	if kind != ingest.EventProgress || ev != (ingest.Event{Kind: ingest.EventProgress, Progress: ing.progress}) {
		t.Errorf("initial event %q %+v", kind, ev)
	}

	sent := ingest.Event{Kind: ingest.EventChanged, Progress: ingest.Progress{State: ingest.StateIdle, LastSyncAt: 42}}
	ing.ch <- sent
	if kind, ev := c.event(t); kind != ingest.EventChanged || ev != sent {
		t.Errorf("passed-through event %q %+v", kind, ev)
	}

	for {
		if l, _ := c.next(t); l == ": keep-alive" {
			break
		}
	}

	// The client leaves: the handler must unsubscribe and return.
	cancel()
	waitClosed(t, ing.unsubscribed, "unsubscribe after client disconnect")
}

func TestEventsEndOnShutdown(t *testing.T) {
	ing := newFakeIngest()
	d := testDeps(newFakeStore())
	d.Ingest = ing
	c, stop := startSSE(t, New(d), context.Background())
	c.event(t)
	stop()
	c.waitEnd(t)
	waitClosed(t, ing.unsubscribed, "unsubscribe after shutdown")
}

func TestEventsEndWhenIngestCloses(t *testing.T) {
	ing := newFakeIngest()
	d := testDeps(newFakeStore())
	d.Ingest = ing
	c, _ := startSSE(t, New(d), context.Background())
	c.event(t)
	close(ing.ch)
	c.waitEnd(t)
	waitClosed(t, ing.unsubscribed, "unsubscribe after the channel closed")
}

func TestEventsWithoutIngest(t *testing.T) {
	d := testDeps(newFakeStore())
	d.keepAlive = 10 * time.Millisecond
	c, _ := startSSE(t, New(d), context.Background())
	if kind, ev := c.event(t); kind != ingest.EventProgress || ev.Progress != (ingest.Progress{State: ingest.StateIdle}) {
		t.Errorf("initial event %q %+v", kind, ev)
	}
	for range 2 {
		for {
			if l, _ := c.next(t); l == ": keep-alive" {
				break
			}
		}
	}
}

// --------------------------------------------------------------- static

func TestStatic(t *testing.T) {
	// Stand in for a Windows registry that other programs have edited: the
	// interface's types must not come from the machine's table.
	for ext, bad := range map[string]string{".js": "application/x-unknown", ".css": "text/plain", ".html": "text/plain"} {
		orig := mime.TypeByExtension(ext)
		if err := mime.AddExtensionType(ext, bad); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { mime.AddExtensionType(ext, orig) })
	}

	d := testDeps(newFakeStore())
	d.Static = fstest.MapFS{
		"index.html":            {Data: []byte("<!doctype html><title>app</title>")},
		"assets/app-1a2b3c.js":  {Data: []byte("console.log(1)")},
		"assets/app-4d5e6f.css": {Data: []byte("body{}")},
		"favicon.svg":           {Data: []byte("<svg/>")},
		"notes.txt":             {Data: []byte("<html>")},
	}
	h := New(d)

	for _, tc := range []struct {
		path, body, cache, ctype string
	}{
		{"/", "<!doctype html><title>app</title>", "no-cache", "text/html; charset=utf-8"},
		{"/index.html", "<!doctype html><title>app</title>", "no-cache", "text/html; charset=utf-8"},
		{"/sessions/cc:abc", "<!doctype html><title>app</title>", "no-cache", "text/html; charset=utf-8"},
		{"/assets/", "<!doctype html><title>app</title>", "no-cache", "text/html; charset=utf-8"},
		{"/assets/app-1a2b3c.js", "console.log(1)", "public, max-age=31536000, immutable", "text/javascript; charset=utf-8"},
		{"/assets/app-4d5e6f.css", "body{}", "public, max-age=31536000, immutable", "text/css; charset=utf-8"},
		{"/favicon.svg", "<svg/>", "", "image/svg+xml"},
		// Neither the machine's table nor sniffing decides a type outside the list.
		{"/notes.txt", "<html>", "", "application/octet-stream"},
	} {
		w := get(h, tc.path)
		if w.Code != http.StatusOK || w.Body.String() != tc.body {
			t.Errorf("%s: %d %q", tc.path, w.Code, w.Body)
		}
		if got := w.Header().Get("Cache-Control"); got != tc.cache {
			t.Errorf("%s: Cache-Control = %q, want %q", tc.path, got, tc.cache)
		}
		if got := w.Header().Get("Content-Type"); got != tc.ctype {
			t.Errorf("%s: Content-Type = %q, want %q", tc.path, got, tc.ctype)
		}
	}

	wantError(t, get(h, "/missing.js"), http.StatusNotFound, codeNotFound)
	wantError(t, get(h, "/assets/gone-123.css"), http.StatusNotFound, codeNotFound)

	if w := serve(h, request(http.MethodHead, "/", nil)); w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Errorf("HEAD /: %d %q", w.Code, w.Body)
	}
	w := serve(h, request(http.MethodPost, "/", nil))
	wantError(t, w, http.StatusMethodNotAllowed, codeMethodNotAllowed)
	if w.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("Allow = %q", w.Header().Get("Allow"))
	}
}

// TestStaticTypesCoverBuild checks that every kind of file in the built
// interface has a fixed Content-Type. It needs `make web` first.
func TestStaticTypesCoverBuild(t *testing.T) {
	dist := webui.FS()
	if dist == nil {
		t.Skip("the interface is not built in; run make web")
	}
	err := fs.WalkDir(dist, ".", func(name string, d fs.DirEntry, err error) error {
		// The placeholder that keeps the directory in git is not the interface's.
		if err == nil && !d.IsDir() && name != ".gitkeep" {
			if _, ok := staticTypes[strings.ToLower(path.Ext(name))]; !ok {
				t.Errorf("%s: no Content-Type in staticTypes", name)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStaticPlaceholder(t *testing.T) {
	h := New(testDeps(newFakeStore()))
	w := get(h, "/")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "TokenDot core is running") {
		t.Errorf("GET /: %d %q", w.Code, w.Body)
	}
	if ct := w.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	wantError(t, get(h, "/app.js"), http.StatusNotFound, codeNotFound)
}
