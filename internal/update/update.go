// Package update tells whether a newer TokenDot release exists. It asks only
// when the interface asks, at most once a day (an hour after a failure), and
// keeps the answer in a small file in the data directory so a restart does not
// ask again. Release notes are fetched separately, only on demand.
//
// It asks TokenDot's update feed first, which answers with GitHub's latest
// release and counts the checks by version, system and architecture. When the
// feed cannot be reached it asks GitHub's API, and when that is rate limited
// it reads where GitHub's "latest release" page redirects.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// Feed is TokenDot's update feed. It answers with GitHub's latest release.
	Feed = "https://api.tokendot.app/v1/latest"
	// Endpoint answers with the latest published release. GitHub leaves drafts
	// and pre-releases out of it, so users of a pre-release hear of stable
	// releases only.
	Endpoint = "https://api.github.com/repos/710leo/tokendot/releases/latest"
	// Page redirects to the latest published release's page, or to the list of
	// releases when there is none. It is not rate limited like the API.
	Page = "https://github.com/710leo/tokendot/releases/latest"
	// ReleasesURL is the prefix every release page shown to the user has.
	ReleasesURL = "https://github.com/710leo/tokendot/releases/"
	// CacheFilename is kept in the data directory.
	CacheFilename = "update-check.json"

	StateAvailable = "available"
	StateCurrent   = "current"
	StateUnknown   = "unknown"
	StateDisabled  = "disabled"

	// Unauthenticated GitHub API calls are limited to 60 an hour per address.
	checkInterval = 24 * time.Hour
	retryInterval = time.Hour
	// The feed gets less time than GitHub, so a feed that is down delays the
	// answer little.
	feedTimeout = 5 * time.Second

	maxResponseBytes = 1 << 20
	maxCacheBytes    = 64 << 10
)

// Status is the body of GET /api/v1/update.
type Status struct {
	State     string `json:"state"`            // "available" | "current" | "unknown" | "disabled"
	Current   string `json:"current"`          // the running version as built: "0.1.0", "v0.1.0-3-gabc1234", "dev"
	Latest    string `json:"latest,omitempty"` // latest release without a leading "v" or "+build", e.g. "0.1.1"
	URL       string `json:"url,omitempty"`    // that release's page
	CheckedAt int64  `json:"checked_at"`       // unix ms of the last successful check; 0 when never
	// AutoDownload is the update_download setting, which the API adds: the
	// desktop shell then downloads a newer release without being asked.
	AutoDownload bool `json:"auto_download"`
}

// Disabled is the status while the update_check setting is off.
func Disabled(current string) Status { return Status{State: StateDisabled, Current: current} }

// Unknown is the status when nothing usable is known.
func Unknown(current string) Status { return Status{State: StateUnknown, Current: current} }

// Options configures a Client. Zero values pick the production defaults.
type Options struct {
	// Current is the running version as built.
	Current string
	// Manifest overrides the tagged release manifest for local tests.
	Manifest string
	// Feed, Endpoint and Page are asked in this order until one answers.
	Feed     string
	Endpoint string
	Page     string
	// NoFeed skips the feed and asks GitHub directly, as DO_NOT_TRACK asks.
	NoFeed bool
	// CachePath is where the last answer is kept; empty keeps it in memory only.
	CachePath string
	// UserAgent is sent to GitHub. The feed gets FeedUserAgent instead.
	UserAgent  string
	HTTPClient *http.Client
	Timeout    time.Duration
	Now        func() time.Time
	Logger     *slog.Logger
}

// Client answers GET /api/v1/update.
type Client struct {
	o       Options
	current version
	// parsed is false for versions such as "dev" or a bare commit hash, which
	// cannot be compared and never cause a request.
	parsed bool

	mu       sync.Mutex
	rec      record
	inflight chan struct{}
	notes    *notesRequest
}

// record is the cache file.
type record struct {
	// CheckedAt is the unix ms of the last successful check; 0 when never.
	CheckedAt int64 `json:"checked_at"`
	// Latest is the latest release without a leading "v" or build metadata;
	// empty when the repository had no published release.
	Latest string `json:"latest,omitempty"`
	URL    string `json:"url,omitempty"`
	// NextAt is the unix ms before which no request is made.
	NextAt int64 `json:"next_at"`
}

func New(o Options) *Client {
	if o.Feed == "" {
		o.Feed = Feed
	}
	if o.Endpoint == "" {
		o.Endpoint = Endpoint
	}
	if o.Page == "" {
		o.Page = Page
	}
	if o.UserAgent == "" {
		o.UserAgent = "TokenDot/dev (+https://github.com/710leo/tokendot)"
	}
	if o.HTTPClient == nil {
		o.HTTPClient = http.DefaultClient
	}
	if o.Timeout <= 0 {
		o.Timeout = 10 * time.Second
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	c := &Client{o: o}
	c.current, c.parsed = parseVersion(o.Current)
	if rec, ok := c.load(); ok {
		c.rec = rec
	}
	return c
}

// Get returns what is known about the latest release, asking GitHub first
// when a check is due. Callers at the same time share one request, which can
// finish after a caller gave up waiting.
func (c *Client) Get(ctx context.Context) Status {
	if !c.parsed {
		return Unknown(c.o.Current)
	}
	c.mu.Lock()
	done := c.inflight
	if done == nil && ctx.Err() == nil && c.due(c.o.Now()) {
		done = make(chan struct{})
		c.inflight = done
		go c.check(context.WithoutCancel(ctx), done)
	}
	c.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status()
}

// due is called with c.mu held.
func (c *Client) due(now time.Time) bool {
	if c.rec.NextAt == 0 {
		return true
	}
	next := time.UnixMilli(c.rec.NextAt)
	// A next check more than a day ahead means the clock was turned back
	// past the last attempt; waiting for it could take arbitrarily long.
	return !now.Before(next) || next.Sub(now) > checkInterval
}

// status is called with c.mu held.
func (c *Client) status() Status {
	if c.rec.CheckedAt == 0 {
		return Unknown(c.o.Current)
	}
	out := Status{State: StateCurrent, Current: c.o.Current, CheckedAt: c.rec.CheckedAt}
	if c.rec.Latest == "" {
		return out
	}
	latest, ok := parseVersion(c.rec.Latest)
	if !ok {
		return Unknown(c.o.Current)
	}
	out.Latest, out.URL = c.rec.Latest, c.rec.URL
	if latest.compare(c.current) > 0 {
		out.State = StateAvailable
	}
	return out
}

func (c *Client) check(ctx context.Context, done chan struct{}) {
	latest, link, wait, err := c.fetch(ctx)
	now := c.o.Now()
	c.mu.Lock()
	rec := c.rec
	c.mu.Unlock()
	if err != nil {
		// A stale answer stays and is still shown.
		c.o.Logger.Warn("check for updates", "err", err)
		rec.NextAt = now.Add(max(wait, retryInterval)).UnixMilli()
	} else {
		rec = record{CheckedAt: now.UnixMilli(), Latest: latest, URL: link, NextAt: now.Add(checkInterval).UnixMilli()}
	}
	if err := c.save(rec); err != nil {
		c.o.Logger.Debug("save the update check", "err", err)
	}
	c.mu.Lock()
	c.rec = rec
	c.inflight = nil
	c.mu.Unlock()
	close(done)
}

// FeedUserAgent is the User-Agent of requests to the feed: the running version,
// system and architecture, which the feed counts. Requests to GitHub carry
// UserAgent, without the system and architecture.
func FeedUserAgent(current string) string {
	return fmt.Sprintf("TokenDot/%s (%s; %s; +https://github.com/710leo/tokendot)", current, runtime.GOOS, runtime.GOARCH)
}

// DoNotTrack reads the DO_NOT_TRACK environment variable: set to anything but
// "0" or "false", it keeps the check away from the feed.
func DoNotTrack(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v != "" && v != "0" && v != "false"
}

// fetch asks for the latest release: the feed, then GitHub's API, then
// GitHub's redirect, stopping at the first that answers. An empty latest
// means there is no published release. wait is how long GitHub asked to wait
// before the next request, when it said so.
func (c *Client) fetch(ctx context.Context) (latest, link string, wait time.Duration, err error) {
	var errs []error
	if !c.o.NoFeed {
		latest, link, err := c.fromFeed(ctx)
		if err == nil {
			return latest, link, 0, nil
		}
		errs = append(errs, fmt.Errorf("feed: %w", err))
	}
	latest, link, wait, err = c.fromAPI(ctx)
	if err == nil {
		return latest, link, 0, nil
	}
	errs = append(errs, fmt.Errorf("GitHub API: %w", err))
	latest, link, err = c.fromPage(ctx)
	if err == nil {
		return latest, link, 0, nil
	}
	errs = append(errs, fmt.Errorf("GitHub page: %w", err))
	return "", "", wait, errors.Join(errs...)
}

// get sends a GET request and returns the response, whose body the caller closes.
func (c *Client) get(ctx context.Context, client *http.Client, endpoint, userAgent, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", accept)
	return client.Do(req)
}

// readJSON decodes a response body of at most maxResponseBytes.
func readJSON(r io.Reader, v any) error {
	body, err := io.ReadAll(io.LimitReader(r, maxResponseBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxResponseBytes {
		return errors.New("response exceeds size limit")
	}
	return json.Unmarshal(body, v)
}

// latestOf turns a release tag and the page given for it into what Get
// shows; an empty tag means there is no published release.
func latestOf(tag, page string) (latest, link string, err error) {
	if tag == "" {
		return "", "", nil
	}
	if _, ok := parseVersion(tag); !ok {
		return "", "", fmt.Errorf("release tag %q is not a version", tag)
	}
	return displayVersion(tag), releaseURL(tag, page), nil
}

// fromFeed asks TokenDot's feed, which answers {"version","tag","url"} with
// an empty tag when there is no published release.
func (c *Client) fromFeed(ctx context.Context) (latest, link string, err error) {
	ctx, cancel := context.WithTimeout(ctx, min(feedTimeout, c.o.Timeout))
	defer cancel()
	resp, err := c.get(ctx, c.o.HTTPClient, c.o.Feed, FeedUserAgent(c.o.Current), "application/json")
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var rel struct {
		Tag string `json:"tag"`
		URL string `json:"url"`
	}
	if err := readJSON(resp.Body, &rel); err != nil {
		return "", "", fmt.Errorf("decode release: %w", err)
	}
	return latestOf(rel.Tag, rel.URL)
}

// fromAPI asks GitHub's API.
func (c *Client) fromAPI(ctx context.Context) (latest, link string, wait time.Duration, err error) {
	ctx, cancel := context.WithTimeout(ctx, c.o.Timeout)
	defer cancel()
	resp, err := c.get(ctx, c.o.HTTPClient, c.o.Endpoint, c.o.UserAgent, "application/vnd.github+json")
	if err != nil {
		return "", "", 0, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		// No published release yet: nothing is newer.
		return "", "", 0, nil
	case http.StatusForbidden, http.StatusTooManyRequests:
		return "", "", retryAfter(resp.Header, c.o.Now()), fmt.Errorf("HTTP %d", resp.StatusCode)
	default:
		return "", "", 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var rel struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
	}
	if err := readJSON(resp.Body, &rel); err != nil {
		return "", "", 0, fmt.Errorf("decode release: %w", err)
	}
	if rel.TagName == "" {
		return "", "", 0, errors.New("release without a tag")
	}
	latest, link, err = latestOf(rel.TagName, rel.HTMLURL)
	return latest, link, 0, err
}

// fromPage reads where GitHub's latest release page redirects, without
// following it: to the release's page, or to the list of releases when there
// is no published release.
func (c *Client) fromPage(ctx context.Context) (latest, link string, err error) {
	ctx, cancel := context.WithTimeout(ctx, c.o.Timeout)
	defer cancel()
	client := *c.o.HTTPClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.get(ctx, &client, c.o.Page, c.o.UserAgent, "text/html")
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))
	if resp.StatusCode < 300 || resp.StatusCode > 399 {
		return "", "", fmt.Errorf("HTTP %d instead of a redirect", resp.StatusCode)
	}
	loc, err := resp.Location()
	if err != nil {
		return "", "", err
	}
	if loc.RawQuery != "" || loc.Fragment != "" {
		return "", "", fmt.Errorf("unexpected redirect to %s", loc.Redacted())
	}
	target := loc.String()
	if target == strings.TrimSuffix(ReleasesURL, "/") || target == ReleasesURL {
		return "", "", nil
	}
	tag, ok := strings.CutPrefix(target, ReleasesURL+"tag/")
	if !ok || tag == "" || strings.Contains(tag, "/") {
		return "", "", fmt.Errorf("unexpected redirect to %s", loc.Redacted())
	}
	if tag, err = url.PathUnescape(tag); err != nil {
		return "", "", err
	}
	return latestOf(tag, target)
}

// displayVersion is a release tag as the user sees it: without a leading "v"
// and without semver build metadata ("+build.5"), which takes no part in
// comparing versions.
func displayVersion(tag string) string {
	v, _, _ := strings.Cut(strings.TrimPrefix(tag, "v"), "+")
	return v
}

// retryAfter reads how long GitHub asks to wait: Retry-After, or, when that is
// missing or cannot be read, the reset time of an exhausted rate limit. The
// caller waits at least an hour anyway.
func retryAfter(h http.Header, now time.Time) time.Duration {
	var wait time.Duration
	read := false
	if v := strings.TrimSpace(h.Get("Retry-After")); v != "" {
		if s, err := strconv.Atoi(v); err == nil && s >= 0 {
			wait, read = time.Duration(s)*time.Second, true
		} else if t, err := http.ParseTime(v); err == nil {
			wait, read = t.Sub(now), true
		}
	}
	if !read && h.Get("X-RateLimit-Remaining") == "0" {
		if s, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			wait = time.Unix(s, 0).Sub(now)
		}
	}
	return min(max(wait, 0), checkInterval)
}

// releaseURL is the release's page from GitHub when it is one of this
// repository's release pages, otherwise the page built from the tag.
func releaseURL(tag, htmlURL string) string {
	if isReleasePage(htmlURL) {
		return htmlURL
	}
	return ReleasesURL + "tag/" + url.PathEscape(tag)
}

// isReleasePage reports whether s is a plain URL under ReleasesURL: no query,
// fragment, escaped path or "." and ".." segments.
func isReleasePage(s string) bool {
	if !strings.HasPrefix(s, ReleasesURL) {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && u.RawQuery == "" && u.Fragment == "" && u.RawPath == "" && path.Clean(u.Path) == u.Path
}

// load reads the cache file; a missing, oversized or malformed one is ignored.
func (c *Client) load() (record, bool) {
	if c.o.CachePath == "" {
		return record{}, false
	}
	body, err := os.ReadFile(c.o.CachePath)
	if err != nil || len(body) > maxCacheBytes {
		return record{}, false
	}
	var rec record
	if json.Unmarshal(body, &rec) != nil || rec.CheckedAt < 0 || rec.NextAt < 0 {
		return record{}, false
	}
	if rec.Latest != "" {
		if _, ok := parseVersion(rec.Latest); !ok {
			return record{}, false
		}
		// A file written before build metadata was dropped may still have it.
		rec.Latest = displayVersion(rec.Latest)
		if !isReleasePage(rec.URL) {
			// The file does not keep the tag, which may or may not start
			// with "v", so the page of the latest release stands in.
			rec.URL = ReleasesURL + "latest"
		}
	} else {
		rec.URL = ""
	}
	return rec, true
}

func (c *Client) save(rec record) error {
	if c.o.CachePath == "" {
		return nil
	}
	body, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(c.o.CachePath), ".update-check-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(body)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), c.o.CachePath)
}
