// Package codexreset fetches and caches Codex global reset forecasts from
// codex-reset.com (the upstream data source behind tiboreset.com). It depends
// only on the standard library and keeps a small JSON snapshot on disk so
// restarts do not wait on the network.
package codexreset

import (
	"context"
	"encoding/json"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/710leo/tokendot/internal/resetfeed"
)

const (
	// SourceURL is the upstream data provider credited in API payloads and UI.
	SourceURL = "https://codex-reset.com/"
	// DefaultEndpoint is the public read-only forecast endpoint.
	DefaultEndpoint = "https://codex-reset.com/api/forecast"
	// CacheFilename is stored inside TokenDot's data directory alongside prices.json.
	CacheFilename = "codex-reset-forecast.json"

	recentResetWindow = 12 * time.Hour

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

// Options configures the forecast cache. Zero values pick production defaults.
type Options = resetfeed.Options

// Client fetches and classifies Codex global reset forecasts.
type Client struct {
	feed *resetfeed.Client
	now  func() time.Time
}

func New(o Options) *Client {
	if o.Endpoint == "" {
		o.Endpoint = DefaultEndpoint
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	feed := resetfeed.New(o, func(raw []byte) error {
		var probe upstreamForecast
		return json.Unmarshal(raw, &probe)
	})
	return &Client{feed: feed, now: o.Now}
}

// Get returns the current forecast for an interface language and an IANA time zone.
// The feed's text is in English and Simplified Chinese; other languages get the English.
func (c *Client) Get(ctx context.Context, tz, lang string) Forecast {
	lang = normalizeLang(lang)
	loc, tzName := loadLocation(tz)
	snap, stale := c.feed.Get(ctx, resetfeed.Locale{Lang: lang, TZ: tzName})
	if snap == nil {
		return Unavailable()
	}
	return c.derive(snap, c.now(), loc, tzName, lang, stale)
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

func (c *Client) derive(snap *resetfeed.Snapshot, now time.Time, loc *time.Location, tzName, lang string, stale bool) Forecast {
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
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "zh", "zh-cn", "zh-hans":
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
