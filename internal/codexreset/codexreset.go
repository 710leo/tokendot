// Package codexreset fetches and caches Codex global reset forecasts from
// codex-reset.com (the upstream data source behind tiboreset.com). It depends
// only on the standard library and keeps a small JSON snapshot on disk so
// restarts do not wait on the network.
package codexreset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// SourceURL is the upstream data provider credited in API payloads and UI.
	SourceURL = "https://codex-reset.com/"
	// DefaultEndpoint is the public read-only forecast endpoint.
	DefaultEndpoint = "https://codex-reset.com/api/forecast"
	// CacheFilename is stored inside TokenDot's data directory alongside prices.json.
	CacheFilename = "codex-reset-forecast.json"

	DefaultTTL         = 3 * time.Minute
	DefaultMinInterval = 60 * time.Second
	DefaultMaxStale    = 30 * time.Minute
	DefaultRetryAfter  = 5 * time.Minute
	DefaultTimeout     = 5 * time.Second
	MaxResponseBytes   = 256 << 10
	maxRetryAfter      = time.Hour
	recentResetWindow  = 12 * time.Hour

	StateAnnounced       = "announced"
	StateRollingOut      = "rolling_out"
	StateConfirmedRecent = "confirmed_recent"
	StateQuiet           = "quiet"
	StateUnavailable     = "unavailable"
	StateDisabled        = "disabled"
)

// TypicalWindow is the localized historical hour range when resets most often land.
type TypicalWindow struct {
	StartHour int    `json:"start_hour"`
	EndHour   int    `json:"end_hour"`
	Timezone  string `json:"timezone"`
}

// Signal describes an active Tibo reset commitment or roll-out alert.
type Signal struct {
	TargetKind    string `json:"target_kind"`
	TargetAt      *int64 `json:"target_at"`
	EndAt         *int64 `json:"end_at"`
	WindowExpired bool   `json:"window_expired"`
	WindowLabel   string `json:"window_label"`
	Summary       string `json:"summary"`
	URL           string `json:"url"`
	Score         *int   `json:"score"`
	Pending       string `json:"pending,omitempty"`
}

// Forecast is the body of GET /api/v1/codex/reset-forecast.
// Timestamps are UTC unix milliseconds, matching the rest of TokenDot's API.
type Forecast struct {
	Enabled       bool           `json:"enabled"`
	State         string         `json:"state"`
	Source        string         `json:"source"`
	FetchedAt     int64          `json:"fetched_at"`
	UpdatedAt     int64          `json:"updated_at"`
	Stale         bool           `json:"stale"`
	Prob24h       *int           `json:"prob_24h"`
	Prob48h       *int           `json:"prob_48h"`
	LastResetAt   *int64         `json:"last_reset_at"`
	AgeDays       *float64       `json:"age_days"`
	TypicalWindow *TypicalWindow `json:"typical_window,omitempty"`
	Signal        *Signal        `json:"signal,omitempty"`
}

// Disabled returns the response when the feature is turned off in settings.
func Disabled() Forecast {
	return Forecast{Enabled: false, State: StateDisabled, Source: SourceURL}
}

// Unavailable returns the response when upstream cannot be reached and no fresh
// enough cache is available.
func Unavailable() Forecast {
	return Forecast{Enabled: true, State: StateUnavailable, Source: SourceURL}
}

// Options configures a Client. Zero values pick production defaults.
type Options struct {
	Endpoint    string
	CachePath   string
	UserAgent   string
	HTTPClient  *http.Client
	TTL         time.Duration
	MinInterval time.Duration
	MaxStale    time.Duration
	Timeout     time.Duration
	Now         func() time.Time
	Logger      *slog.Logger
}

// Client fetches, caches and classifies Codex global reset forecasts.
type Client struct {
	endpoint    string
	cachePath   string
	userAgent   string
	httpClient  *http.Client
	ttl         time.Duration
	minInterval time.Duration
	maxStale    time.Duration
	timeout     time.Duration
	now         func() time.Time
	log         *slog.Logger

	mu           sync.Mutex
	cached       *cachedSnapshot
	lastAttempt  time.Time
	backoffUntil time.Time
	inflight     *fetchCall
}

type fetchCall struct {
	done chan struct{}
	snap *cachedSnapshot
	err  error
}

type cachedSnapshot struct {
	Raw       json.RawMessage `json:"raw"`
	Lang      string          `json:"lang"`
	TZ        string          `json:"tz"`
	FetchedAt int64           `json:"fetched_at"`
}

// New constructs a Client and loads any valid on-disk cache snapshot.
func New(o Options) *Client {
	if o.Endpoint == "" {
		o.Endpoint = DefaultEndpoint
	}
	if o.UserAgent == "" {
		o.UserAgent = "TokenDot/dev (+https://github.com/710leo/tokendot)"
	}
	if o.HTTPClient == nil {
		o.HTTPClient = http.DefaultClient
	}
	if o.TTL <= 0 {
		o.TTL = DefaultTTL
	}
	if o.MinInterval <= 0 {
		o.MinInterval = DefaultMinInterval
	}
	if o.MaxStale <= 0 {
		o.MaxStale = DefaultMaxStale
	}
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	c := &Client{
		endpoint:    o.Endpoint,
		cachePath:   o.CachePath,
		userAgent:   o.UserAgent,
		httpClient:  o.HTTPClient,
		ttl:         o.TTL,
		minInterval: o.MinInterval,
		maxStale:    o.MaxStale,
		timeout:     o.Timeout,
		now:         o.Now,
		log:         o.Logger,
	}
	c.loadDiskCache()
	return c
}

// Get returns the current forecast for lang ("zh" or "en") and tz (IANA name,
// empty means UTC). Network failures fall back to a cached snapshot up to
// MaxStale old, or return StateUnavailable.
func (c *Client) Get(ctx context.Context, tz, lang string) Forecast {
	lang = normalizeLang(lang)
	loc, tzName := loadLocation(tz)
	now := c.now()

	c.mu.Lock()
	snap := c.cached
	// Fresh matching cache: serve immediately without hitting upstream.
	if snap != nil && c.isFresh(snap, now) && snap.Lang == lang && snap.TZ == tzName {
		c.mu.Unlock()
		return c.derive(snap, now, loc, tzName, lang, false)
	}
	// Coalesce concurrent upstream fetches before enforcing minInterval, since
	// the leader has already recorded lastAttempt for the active request.
	if call := c.inflight; call != nil {
		c.mu.Unlock()
		select {
		case <-call.done:
			if call.err == nil && call.snap != nil {
				return c.derive(call.snap, c.now(), loc, tzName, lang, false)
			}
			return c.fallback(c.currentCache(), c.now(), loc, tzName, lang)
		case <-ctx.Done():
			return c.fallback(c.currentCache(), c.now(), loc, tzName, lang)
		}
	}
	// Honor 429 Retry-After backoff or the minimum 60s upstream poll interval.
	if (!c.backoffUntil.IsZero() && now.Before(c.backoffUntil)) ||
		(!c.lastAttempt.IsZero() && now.Sub(c.lastAttempt) < c.minInterval) {
		c.mu.Unlock()
		return c.fallback(snap, now, loc, tzName, lang)
	}
	call := &fetchCall{done: make(chan struct{})}
	c.inflight = call
	c.lastAttempt = now
	c.mu.Unlock()

	fetched, retryAfter, err := c.fetch(ctx, tzName, lang)
	finishNow := c.now()

	c.mu.Lock()
	if err == nil && fetched != nil {
		c.cached = fetched
		c.backoffUntil = time.Time{}
		call.snap = fetched
	} else {
		call.err = err
		if retryAfter > 0 {
			c.backoffUntil = finishNow.Add(retryAfter)
		}
	}
	c.inflight = nil
	close(call.done)
	latest := c.cached
	c.mu.Unlock()

	if err == nil && fetched != nil {
		c.saveDiskCache(fetched)
		return c.derive(fetched, finishNow, loc, tzName, lang, false)
	}
	if err != nil {
		c.log.Warn("codexreset: upstream fetch failed", "err", err)
	}
	return c.fallback(latest, finishNow, loc, tzName, lang)
}

func (c *Client) currentCache() *cachedSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cached
}

func (c *Client) isFresh(snap *cachedSnapshot, now time.Time) bool {
	age := now.Sub(time.UnixMilli(snap.FetchedAt))
	return age >= 0 && age < c.ttl
}

func (c *Client) fallback(snap *cachedSnapshot, now time.Time, loc *time.Location, tzName, lang string) Forecast {
	if snap == nil {
		return Unavailable()
	}
	age := now.Sub(time.UnixMilli(snap.FetchedAt))
	if age < 0 || age > c.maxStale {
		return Unavailable()
	}
	return c.derive(snap, now, loc, tzName, lang, age >= c.ttl)
}

func (c *Client) fetch(ctx context.Context, tz, lang string) (*cachedSnapshot, time.Duration, error) {
	u, err := url.Parse(c.endpoint)
	if err != nil {
		return nil, 0, err
	}
	q := u.Query()
	q.Set("locale", lang)
	q.Set("tz", tz)
	u.RawQuery = q.Encode()

	reqCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		wait := parseRetryAfter(resp.Header.Get("Retry-After"), c.now())
		return nil, wait, fmt.Errorf("HTTP 429 (retry after %s)", wait)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if err != nil {
		return nil, 0, fmt.Errorf("read body: %w", err)
	}
	if len(body) > MaxResponseBytes {
		return nil, 0, errors.New("response exceeds size limit")
	}
	// Validate JSON structure before overwriting the working cache.
	var probe upstreamForecast
	if err := json.Unmarshal(body, &probe); err != nil {
		return nil, 0, fmt.Errorf("decode json: %w", err)
	}
	return &cachedSnapshot{
		Raw:       json.RawMessage(body),
		Lang:      lang,
		TZ:        tz,
		FetchedAt: c.now().UnixMilli(),
	}, 0, nil
}

func (c *Client) loadDiskCache() {
	if c.cachePath == "" {
		return
	}
	b, err := os.ReadFile(c.cachePath)
	if err != nil {
		return
	}
	var snap cachedSnapshot
	if err := json.Unmarshal(b, &snap); err != nil || len(snap.Raw) == 0 || snap.FetchedAt <= 0 {
		return
	}
	var probe upstreamForecast
	if err := json.Unmarshal(snap.Raw, &probe); err != nil {
		return
	}
	c.cached = &snap
}

func (c *Client) saveDiskCache(snap *cachedSnapshot) {
	if c.cachePath == "" || snap == nil {
		return
	}
	b, err := json.Marshal(snap)
	if err != nil {
		return
	}
	tmp := c.cachePath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		c.log.Debug("codexreset: write temp cache", "err", err)
		return
	}
	if err := os.Rename(tmp, c.cachePath); err != nil {
		_ = os.Remove(tmp)
		c.log.Debug("codexreset: replace cache", "err", err)
	}
}

type upstreamWindow struct {
	Label          string `json:"label"`
	LocalizedLabel string `json:"localized_label"`
	StartAt        string `json:"start_at"`
	EndAt          string `json:"end_at"`
	TimeZone       string `json:"time_zone"`
	TargetKind     string `json:"target_kind"`
	TargetAt       string `json:"target_at"`
}

type upstreamOfficialSignal struct {
	Summary          string `json:"summary"`
	LocalizedSummary string `json:"localized_summary"`
	URL              string `json:"url"`
	Score            *struct {
		Value *float64 `json:"value"`
	} `json:"score"`
	Window *upstreamWindow `json:"window"`
}

type upstreamLatestAlert struct {
	Kind             string          `json:"kind"`
	State            string          `json:"state"`
	Summary          string          `json:"summary"`
	LocalizedSummary string          `json:"localized_summary"`
	URL              string          `json:"url"`
	Score            *float64        `json:"score"`
	Pending          string          `json:"pending"`
	Window           *upstreamWindow `json:"window"`
	ObservedAt       string          `json:"observed_at"`
	ConfirmedAt      string          `json:"confirmed_at"`
}

type upstreamForecast struct {
	Mode          string   `json:"mode"`
	UpdatedAt     string   `json:"updated_at"`
	LastResetAt   string   `json:"last_reset_at"`
	AgeDays       *float64 `json:"age_days"`
	Probabilities struct {
		Rounded24h *float64 `json:"rounded_24h"`
		Rounded48h *float64 `json:"rounded_48h"`
	} `json:"probabilities"`
	TimeWindow *struct {
		StartHour float64 `json:"start_hour"`
		EndHour   float64 `json:"end_hour"`
		Timezone  string  `json:"timezone"`
	} `json:"time_window"`
	OfficialSignal *upstreamOfficialSignal `json:"official_signal"`
	LatestAlert    *upstreamLatestAlert    `json:"latest_alert"`
}

func (c *Client) derive(snap *cachedSnapshot, now time.Time, loc *time.Location, tzName, lang string, stale bool) Forecast {
	var u upstreamForecast
	if err := json.Unmarshal(snap.Raw, &u); err != nil {
		return Unavailable()
	}
	out := Forecast{
		Enabled:   true,
		State:     StateQuiet,
		Source:    SourceURL,
		FetchedAt: snap.FetchedAt,
		Stale:     stale,
		Prob24h:   roundFloatPtr(u.Probabilities.Rounded24h),
		Prob48h:   roundFloatPtr(u.Probabilities.Rounded48h),
		AgeDays:   cloneFloat(u.AgeDays),
	}
	if ts, ok := parseISO(u.UpdatedAt); ok {
		out.UpdatedAt = ts.UnixMilli()
	}
	var lastReset time.Time
	if ts, ok := parseISO(u.LastResetAt); ok {
		lastReset = ts
		ms := ts.UnixMilli()
		out.LastResetAt = &ms
	} else if u.LatestAlert != nil && u.LatestAlert.Kind == "reset" && u.LatestAlert.State == "confirmed" {
		if ts, ok := parseISO(firstNonEmpty(u.LatestAlert.ConfirmedAt, u.LatestAlert.ObservedAt)); ok {
			lastReset = ts
			ms := ts.UnixMilli()
			out.LastResetAt = &ms
		}
	}
	if u.TimeWindow != nil {
		start, end := int(math.Round(u.TimeWindow.StartHour)), int(math.Round(u.TimeWindow.EndHour))
		if validHour(start) && validHour(end) {
			twTZ := u.TimeWindow.Timezone
			if twTZ == "" {
				twTZ = snap.TZ
			}
			if twLoc, err := time.LoadLocation(twTZ); err == nil && twTZ != tzName {
				_, srcOff := now.In(twLoc).Zone()
				_, dstOff := now.In(loc).Zone()
				delta := (dstOff - srcOff) / 3600
				start = ((start+delta)%24 + 24) % 24
				end = ((end+delta)%24 + 24) % 24
				twTZ = tzName
			}
			out.TypicalWindow = &TypicalWindow{
				StartHour: start,
				EndHour:   end,
				Timezone:  twTZ,
			}
		}
	}

	activeWatch := u.LatestAlert != nil && u.LatestAlert.Kind == "watch" && u.LatestAlert.State == "active"
	pending := ""
	if activeWatch {
		p := strings.TrimSpace(u.LatestAlert.Pending)
		if p == "done" || p == "on_its_way" {
			pending = p
		}
	}

	switch {
	case pending != "":
		out.State = StateRollingOut
		out.Signal = buildSignal(u.OfficialSignal, u.LatestAlert, pending, now, lang)
	case u.OfficialSignal != nil || activeWatch:
		out.State = StateAnnounced
		out.Signal = buildSignal(u.OfficialSignal, u.LatestAlert, "", now, lang)
	case !lastReset.IsZero() && isRecentReset(lastReset, now, loc):
		out.State = StateConfirmedRecent
	default:
		out.State = StateQuiet
	}
	return out
}

func buildSignal(off *upstreamOfficialSignal, alert *upstreamLatestAlert, pending string, now time.Time, lang string) *Signal {
	sig := &Signal{
		TargetKind: "unknown",
		Pending:    pending,
	}
	var win *upstreamWindow
	if off != nil {
		sig.Summary = pickText(lang, off.LocalizedSummary, off.Summary)
		sig.URL = sanitizeHTTPSURL(off.URL)
		if off.Score != nil && off.Score.Value != nil {
			sig.Score = roundFloatPtr(off.Score.Value)
		}
		win = off.Window
	}
	if alert != nil && alert.Kind == "watch" && alert.State == "active" {
		if sig.Summary == "" {
			sig.Summary = pickText(lang, alert.LocalizedSummary, alert.Summary)
		}
		if sig.URL == "" {
			sig.URL = sanitizeHTTPSURL(alert.URL)
		}
		if sig.Score == nil && alert.Score != nil {
			sig.Score = roundFloatPtr(alert.Score)
		}
		if win == nil {
			win = alert.Window
		}
	}
	if win != nil {
		sig.TargetKind = normalizeTargetKind(win.TargetKind)
		sig.WindowLabel = pickText(lang, win.LocalizedLabel, win.Label)
		if t, ok := parseISO(win.TargetAt); ok {
			ms := normalizeDeadlineTime(t).UnixMilli()
			sig.TargetAt = &ms
		}
		if t, ok := parseISO(win.EndAt); ok {
			sig.WindowExpired = now.After(t)
			ms := normalizeDeadlineTime(t).UnixMilli()
			sig.EndAt = &ms
			if sig.TargetAt == nil {
				sig.TargetAt = &ms
			}
		}
	}
	return sig
}

// isRecentReset reports whether lastReset landed on the user's local today or
// within recentResetWindow (covering resets just before local midnight).
func isRecentReset(lastReset, now time.Time, loc *time.Location) bool {
	if lastReset.After(now.Add(5 * time.Minute)) {
		return false
	}
	if d := now.Sub(lastReset); d >= 0 && d <= recentResetWindow {
		return true
	}
	lr, nw := lastReset.In(loc), now.In(loc)
	return lr.Year() == nw.Year() && lr.Month() == nw.Month() && lr.Day() == nw.Day()
}

// normalizeDeadlineTime rounds end-of-day timestamps like 15:59:59.999 up to
// 16:00:00 so deadlines read cleanly without ":59".
func normalizeDeadlineTime(t time.Time) time.Time {
	if t.Second() == 59 && t.Nanosecond() >= 500_000_000 {
		return t.Truncate(time.Minute).Add(time.Minute)
	}
	return t
}

func normalizeTargetKind(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "deadline", "before":
		return "deadline"
	case "around", "point", "exact":
		return "around"
	case "window", "range":
		return "window"
	default:
		return "unknown"
	}
}

func normalizeLang(lang string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		return "zh"
	}
	return "en"
}

func loadLocation(tz string) (*time.Location, string) {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return time.UTC, "UTC"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC, "UTC"
	}
	return loc, tz
}

func pickText(lang, localized, english string) string {
	localized = strings.TrimSpace(localized)
	english = strings.TrimSpace(english)
	if lang == "zh" && localized != "" {
		return localized
	}
	if english != "" {
		return english
	}
	return localized
}

func parseISO(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func parseRetryAfter(hdr string, now time.Time) time.Duration {
	hdr = strings.TrimSpace(hdr)
	if hdr == "" {
		return DefaultRetryAfter
	}
	if secs, err := strconv.Atoi(hdr); err == nil && secs > 0 {
		return clampRetry(time.Duration(secs) * time.Second)
	}
	if t, err := http.ParseTime(hdr); err == nil {
		if d := t.Sub(now); d > 0 {
			return clampRetry(d)
		}
	}
	return DefaultRetryAfter
}

func clampRetry(d time.Duration) time.Duration {
	if d < DefaultMinInterval {
		return DefaultMinInterval
	}
	if d > maxRetryAfter {
		return maxRetryAfter
	}
	return d
}

func validHour(h int) bool { return h >= 0 && h <= 23 }

func cloneFloat(p *float64) *float64 {
	if p == nil || math.IsNaN(*p) || math.IsInf(*p, 0) {
		return nil
	}
	v := *p
	return &v
}

func roundFloatPtr(p *float64) *int {
	if p == nil || math.IsNaN(*p) || math.IsInf(*p, 0) {
		return nil
	}
	v := int(math.Round(*p))
	return &v
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func sanitizeHTTPSURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	return u.String()
}
