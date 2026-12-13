package codexreset

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/resetfeed"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResp(status int, body string, headers map[string]string) *http.Response {
	h := make(http.Header)
	h.Set("Content-Type", "application/json")
	for k, v := range headers {
		h.Set(k, v)
	}
	return &http.Response{
		StatusCode: status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

const sampleAnnounced = `{
  "mode": "announced",
  "updated_at": "2026-12-03T04:10:50.231Z",
  "last_reset_at": "2026-12-02T04:46:02.000Z",
  "age_days": 1.1,
  "probabilities": {"rounded_24h": 12, "rounded_48h": 23},
  "time_window": {"start_hour": 12, "end_hour": 15, "timezone": "Asia/Shanghai"},
  "official_signal": {
    "summary": "Tomorrow, we reset again by EOD.",
    "localized_summary": "明天将在今日结束前再次重置。",
    "url": "https://x.com/thsottiaux/status/2127987172976529572",
    "score": {"value": 93},
    "window": {
      "label": "end of Wednesday",
      "localized_label": "周三结束前",
      "end_at": "2026-12-03T07:59:59.999Z",
      "target_kind": "deadline",
      "target_at": "2026-12-03T07:59:59.999Z"
    }
  },
  "latest_alert": {
    "kind": "watch",
    "state": "active",
    "summary": "Tomorrow, we reset again by EOD.",
    "url": "https://x.com/thsottiaux/status/2127987172976529572",
    "score": 93
  }
}`

func TestAnnouncedNormalizationAndHeaders(t *testing.T) {
	now := time.Date(2026, 12, 3, 4, 15, 0, 0, time.UTC) // 12:15 Asia/Shanghai
	var gotUA, gotLocale, gotTZ string
	hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotUA = r.Header.Get("User-Agent")
		gotLocale = r.URL.Query().Get("locale")
		gotTZ = r.URL.Query().Get("tz")
		return jsonResp(http.StatusOK, sampleAnnounced, nil), nil
	})}
	c := New(Options{
		Endpoint:   "https://codex-reset.example/api/forecast",
		UserAgent:  "TokenDot/0.1.0 (+https://github.com/710leo/tokendot)",
		HTTPClient: hc,
		TTL:        4 * time.Hour,
		Now:        func() time.Time { return now },
	})

	f := c.Get(context.Background(), "Asia/Shanghai", "zh")
	if gotUA != "TokenDot/0.1.0 (+https://github.com/710leo/tokendot)" || gotLocale != "zh" || gotTZ != "Asia/Shanghai" {
		t.Fatalf("unexpected request: ua=%q locale=%q tz=%q", gotUA, gotLocale, gotTZ)
	}
	if !f.Enabled || f.State != StateAnnounced || f.Source != SourceURL || f.Stale {
		t.Fatalf("unexpected top-level forecast: %+v", f)
	}
	if f.Prob24h == nil || *f.Prob24h != 12 || f.Prob48h == nil || *f.Prob48h != 23 {
		t.Fatalf("unexpected probabilities: %+v", f)
	}
	if f.AgeDays == nil || *f.AgeDays != 1.1 {
		t.Fatalf("age_days = %v, want 1.1", f.AgeDays)
	}
	if f.TypicalWindow == nil || f.TypicalWindow.StartHour != 12 || f.TypicalWindow.EndHour != 15 {
		t.Fatalf("unexpected typical window: %+v", f.TypicalWindow)
	}
	if f.Signal == nil {
		t.Fatal("expected signal")
	}
	// 2026-12-03T07:59:59.999Z rounds up to 08:00:00Z (16:00 Asia/Shanghai).
	wantTarget := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC).UnixMilli()
	if f.Signal.TargetAt == nil || *f.Signal.TargetAt != wantTarget {
		t.Fatalf("target_at = %v, want %d", f.Signal.TargetAt, wantTarget)
	}
	if f.Signal.TargetKind != "deadline" || f.Signal.WindowExpired {
		t.Fatalf("unexpected signal timing: %+v", f.Signal)
	}
	if f.Signal.WindowLabel != "周三结束前" || f.Signal.Summary != "明天将在今日结束前再次重置。" {
		t.Fatalf("expected localized zh text, got %+v", f.Signal)
	}
	if f.Signal.Score == nil || *f.Signal.Score != 93 {
		t.Fatalf("unexpected score: %+v", f.Signal.Score)
	}

	// Advancing clock past end_at flips window_expired even from cache.
	now = time.Date(2026, 12, 3, 8, 1, 0, 0, time.UTC)
	expired := c.Get(context.Background(), "Asia/Shanghai", "zh")
	if expired.Signal == nil || !expired.Signal.WindowExpired {
		t.Fatalf("expected window_expired=true past end_at, got %+v", expired.Signal)
	}
}

func TestStatesRollingOutConfirmedRecentAndQuiet(t *testing.T) {
	shanghaiNow := time.Date(2026, 12, 3, 6, 0, 0, 0, time.UTC) // 14:00 Asia/Shanghai

	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "rolling_out",
			body: `{
			  "updated_at": "2026-12-03T05:55:00Z",
			  "last_reset_at": "2026-12-01T04:00:00Z",
			  "probabilities": {"rounded_24h": 15, "rounded_48h": 30},
			  "official_signal": null,
			  "latest_alert": {"kind": "watch", "state": "active", "pending": "done", "summary": "Done.", "url": "https://x.com/thsottiaux/status/1"}
			}`,
			want: StateRollingOut,
		},
		{
			name: "confirmed_same_local_day",
			body: `{
			  "updated_at": "2026-12-03T05:55:00Z",
			  "last_reset_at": "2026-12-02T17:00:00Z",
			  "age_days": 0,
			  "probabilities": {"rounded_24h": 8, "rounded_48h": 16},
			  "official_signal": null,
			  "latest_alert": {"kind": "reset", "state": "confirmed"}
			}`,
			// 2026-12-02T17:00:00Z == 2026-12-03 01:00 Asia/Shanghai (same local day, >12h ago).
			want: StateConfirmedRecent,
		},
		{
			name: "confirmed_within_12h_across_midnight",
			body: `{
			  "updated_at": "2026-12-02T16:30:00Z",
			  "last_reset_at": "2026-12-02T15:30:00Z",
			  "age_days": 0,
			  "probabilities": {"rounded_24h": 8, "rounded_48h": 16},
			  "official_signal": null,
			  "latest_alert": {"kind": "reset", "state": "confirmed"}
			}`,
			// 2026-12-02T15:30Z == 23:30 Asia/Shanghai on Dec 2; within 12h of 00:30 Dec 3.
			want: StateConfirmedRecent,
		},
		{
			name: "quiet",
			body: `{
			  "updated_at": "2026-12-03T05:55:00Z",
			  "last_reset_at": "2026-12-01T04:00:00Z",
			  "age_days": 2,
			  "probabilities": {"rounded_24h": 19, "rounded_48h": 35},
			  "official_signal": null,
			  "latest_alert": {"kind": "reset", "state": "confirmed"}
			}`,
			want: StateQuiet,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := shanghaiNow
			if tc.name == "confirmed_within_12h_across_midnight" {
				now = time.Date(2026, 12, 2, 16, 30, 0, 0, time.UTC) // 00:30 Dec 3 Asia/Shanghai
			}
			hc := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return jsonResp(http.StatusOK, tc.body, nil), nil
			})}
			c := New(Options{
				Endpoint:   "https://codex-reset.example/api/forecast",
				HTTPClient: hc,
				Now:        func() time.Time { return now },
			})
			got := c.Get(context.Background(), "Asia/Shanghai", "en")
			if got.State != tc.want {
				t.Fatalf("state = %q, want %q (forecast=%+v)", got.State, tc.want, got)
			}
		})
	}
}

func TestCacheDiskReloadAndBackoff(t *testing.T) {
	dir := t.TempDir()
	cachePath := filepath.Join(dir, CacheFilename)
	now := time.Date(2026, 12, 3, 4, 15, 0, 0, time.UTC)

	var calls atomic.Int32
	status := http.StatusOK
	retryHdr := ""
	hc := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		if status != http.StatusOK {
			h := map[string]string{}
			if retryHdr != "" {
				h["Retry-After"] = retryHdr
			}
			return jsonResp(status, `{"error":"rate limited"}`, h), nil
		}
		return jsonResp(http.StatusOK, sampleAnnounced, nil), nil
	})}

	c := New(Options{
		Endpoint:   "https://codex-reset.example/api/forecast",
		CachePath:  cachePath,
		HTTPClient: hc,
		Now:        func() time.Time { return now },
	})

	// First call fetches upstream and writes disk cache.
	f1 := c.Get(context.Background(), "Asia/Shanghai", "zh")
	if f1.State != StateAnnounced || f1.Stale || calls.Load() != 1 {
		t.Fatalf("first call: state=%q stale=%v calls=%d", f1.State, f1.Stale, calls.Load())
	}

	// Within TTL (3m): served from memory cache without fetching.
	now = now.Add(2 * time.Minute)
	f2 := c.Get(context.Background(), "Asia/Shanghai", "zh")
	if f2.State != StateAnnounced || f2.Stale || calls.Load() != 1 {
		t.Fatalf("within TTL: state=%q stale=%v calls=%d", f2.State, f2.Stale, calls.Load())
	}

	// A restarted client loads disk cache immediately with zero network calls.
	c2 := New(Options{
		Endpoint:   "https://codex-reset.example/api/forecast",
		CachePath:  cachePath,
		HTTPClient: hc,
		Now:        func() time.Time { return now },
	})
	fReload := c2.Get(context.Background(), "Asia/Shanghai", "zh")
	if fReload.State != StateAnnounced || fReload.Stale || calls.Load() != 1 {
		t.Fatalf("disk reload: state=%q stale=%v calls=%d", fReload.State, fReload.Stale, calls.Load())
	}

	// Past TTL, upstream returns 429 with Retry-After: 120 -> fall back to stale cache.
	now = now.Add(2 * time.Minute) // total age 4m (> 3m TTL, <= 30m maxStale)
	status = http.StatusTooManyRequests
	retryHdr = "120"
	f3 := c.Get(context.Background(), "Asia/Shanghai", "zh")
	if f3.State != StateAnnounced || !f3.Stale || calls.Load() != 2 {
		t.Fatalf("429 stale fallback: state=%q stale=%v calls=%d", f3.State, f3.Stale, calls.Load())
	}

	// During 120s Retry-After window: do not hit upstream again.
	now = now.Add(90 * time.Second)
	f4 := c.Get(context.Background(), "Asia/Shanghai", "zh")
	if f4.State != StateAnnounced || !f4.Stale || calls.Load() != 2 {
		t.Fatalf("during backoff: state=%q stale=%v calls=%d", f4.State, f4.Stale, calls.Load())
	}

	// Past Retry-After and upstream recovers -> fresh data again.
	now = now.Add(60 * time.Second)
	status = http.StatusOK
	f5 := c.Get(context.Background(), "Asia/Shanghai", "zh")
	if f5.State != StateAnnounced || f5.Stale || calls.Load() != 3 {
		t.Fatalf("after recovery: state=%q stale=%v calls=%d", f5.State, f5.Stale, calls.Load())
	}

	// Past MaxStale (30m) while upstream fails -> unavailable.
	now = now.Add(35 * time.Minute)
	status = http.StatusServiceUnavailable
	f6 := c.Get(context.Background(), "Asia/Shanghai", "zh")
	if f6.State != StateUnavailable {
		t.Fatalf("past maxStale expected unavailable, got %+v", f6)
	}
}

func TestCoalescesConcurrentFetches(t *testing.T) {
	now := time.Date(2026, 12, 3, 4, 15, 0, 0, time.UTC)
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	hc := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return jsonResp(http.StatusOK, sampleAnnounced, nil), nil
	})}
	c := New(Options{
		Endpoint:   "https://codex-reset.example/api/forecast",
		HTTPClient: hc,
		Now:        func() time.Time { return now },
	})

	var wg sync.WaitGroup
	results := make([]Forecast, 4)
	wg.Add(1)
	go func() {
		defer wg.Done()
		results[0] = c.Get(context.Background(), "Asia/Shanghai", "zh")
	}()
	<-started
	for i := 1; i < len(results); i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = c.Get(context.Background(), "Asia/Shanghai", "zh")
		}(i)
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()

	if calls.Load() != 1 {
		t.Fatalf("expected 1 coalesced upstream call, got %d", calls.Load())
	}
	for i, r := range results {
		if r.State != StateAnnounced {
			t.Fatalf("result[%d].State = %q, want %q", i, r.State, StateAnnounced)
		}
	}
}

func TestRejectsOversizedOrBadResponse(t *testing.T) {
	now := time.Date(2026, 12, 3, 4, 15, 0, 0, time.UTC)
	huge := bytes.Repeat([]byte("a"), resetfeed.MaxResponseBytes+10)
	hc := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(bytes.NewReader(huge)),
		}, nil
	})}
	c := New(Options{
		Endpoint:   "https://codex-reset.example/api/forecast",
		HTTPClient: hc,
		Now:        func() time.Time { return now },
	})
	if got := c.Get(context.Background(), "UTC", "en"); got.State != StateUnavailable {
		t.Fatalf("oversized response: state = %q, want %q", got.State, StateUnavailable)
	}
}

func TestNormalizeLang(t *testing.T) {
	// The feed has Simplified Chinese besides English; every other language reads the English.
	for in, want := range map[string]string{"zh": "zh", "zh-CN": "zh", "zh-Hans": "zh", "zh-Hant": "en", "en": "en", "ja": "en", "ko": "en", "": "en"} {
		if got := normalizeLang(in); got != want {
			t.Errorf("normalizeLang(%q) = %q, want %q", in, got, want)
		}
	}
}
