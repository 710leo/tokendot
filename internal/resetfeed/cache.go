// Package resetfeed caches the public JSON feeds used for global reset reminders.
package resetfeed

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
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const MaxResponseBytes = 256 << 10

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

// Locale is empty for feeds that return the same data in all locales.
type Locale struct {
	Lang string `json:"lang"`
	TZ   string `json:"tz"`
}

// Snapshot is an immutable copy of a validated feed.
type Snapshot struct {
	Locale
	Raw       json.RawMessage `json:"raw"`
	FetchedAt int64           `json:"fetched_at"`
}

type Client struct {
	o        Options
	validate func([]byte) error

	mu           sync.Mutex
	cached       *Snapshot
	lastAttempt  time.Time
	backoffUntil time.Time
	inflight     chan struct{}
}

func New(o Options, validate func([]byte) error) *Client {
	if o.UserAgent == "" {
		o.UserAgent = "TokenDot/dev (+https://github.com/710leo/tokendot)"
	}
	if o.HTTPClient == nil {
		o.HTTPClient = http.DefaultClient
	}
	if o.TTL <= 0 {
		o.TTL = 3 * time.Minute
	}
	if o.MinInterval <= 0 {
		o.MinInterval = time.Minute
	}
	if o.MaxStale <= 0 {
		o.MaxStale = 30 * time.Minute
	}
	if o.Timeout <= 0 {
		o.Timeout = 5 * time.Second
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	c := &Client{o: o, validate: validate}
	if o.CachePath != "" {
		var saved Snapshot
		body, err := os.ReadFile(o.CachePath)
		if err == nil && len(body) <= MaxResponseBytes*2 && json.Unmarshal(body, &saved) == nil &&
			saved.FetchedAt > 0 && validate(saved.Raw) == nil {
			c.cached = &saved
		}
	}
	return c
}

// Get fetches on demand and coalesces callers. Once started, the bounded
// refresh can finish even if a request was canceled when the panel refreshed.
func (c *Client) Get(ctx context.Context, locale Locale) (*Snapshot, bool) {
	c.mu.Lock()
	now := c.o.Now()
	cached, stale := c.fallback(now)
	if cached != nil && !stale && cached.Locale == locale {
		c.mu.Unlock()
		return cached, false
	}
	done := c.inflight
	if done == nil && ctx.Err() == nil && !now.Before(c.backoffUntil) &&
		(c.lastAttempt.IsZero() || now.Sub(c.lastAttempt) >= c.o.MinInterval) {
		done = make(chan struct{})
		c.inflight = done
		c.lastAttempt = now
		go c.refresh(context.WithoutCancel(ctx), locale, done)
	}
	c.mu.Unlock()
	if done == nil {
		return cached, stale
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fallback(c.o.Now())
}

// fallback is called with c.mu held.
func (c *Client) fallback(now time.Time) (*Snapshot, bool) {
	if c.cached == nil {
		return nil, false
	}
	age := now.Sub(time.UnixMilli(c.cached.FetchedAt))
	if age < 0 || (age >= c.o.TTL && age > c.o.MaxStale) {
		return nil, false
	}
	return c.cached, age >= c.o.TTL
}

func (c *Client) refresh(ctx context.Context, locale Locale, done chan struct{}) {
	snapshot, wait, err := c.fetch(ctx, locale)
	if err == nil {
		if err := c.save(snapshot); err != nil {
			c.o.Logger.Debug("save reset feed", "err", err)
		}
	} else {
		c.o.Logger.Warn("refresh reset feed", "endpoint", c.o.Endpoint, "err", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		c.cached = snapshot
		c.backoffUntil = time.Time{}
	} else if wait > 0 {
		c.backoffUntil = c.o.Now().Add(wait)
	}
	c.inflight = nil
	close(done)
}

func (c *Client) fetch(ctx context.Context, locale Locale) (*Snapshot, time.Duration, error) {
	u, err := url.Parse(c.o.Endpoint)
	if err != nil {
		return nil, 0, err
	}
	if locale != (Locale{}) {
		query := u.Query()
		query.Set("locale", locale.Lang)
		query.Set("tz", locale.TZ)
		u.RawQuery = query.Encode()
	}
	ctx, cancel := context.WithTimeout(ctx, c.o.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", c.o.UserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := c.o.HTTPClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests:
		return nil, retryAfter(resp.Header.Get("Retry-After"), c.o.Now()), errors.New("HTTP 429")
	default:
		return nil, 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if err != nil {
		return nil, 0, err
	}
	if len(body) > MaxResponseBytes {
		return nil, 0, errors.New("response exceeds size limit")
	}
	if err := c.validate(body); err != nil {
		return nil, 0, fmt.Errorf("decode reset feed: %w", err)
	}
	return &Snapshot{Locale: locale, Raw: body, FetchedAt: c.o.Now().UnixMilli()}, 0, nil
}

func (c *Client) save(snap *Snapshot) error {
	if c.o.CachePath == "" {
		return nil
	}
	body, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(c.o.CachePath), ".reset-feed-*.tmp")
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

func retryAfter(header string, now time.Time) time.Duration {
	header = strings.TrimSpace(header)
	if seconds, err := strconv.Atoi(header); err == nil && seconds > 0 {
		return time.Duration(min(max(seconds, 60), 3600)) * time.Second
	}
	if t, err := http.ParseTime(header); err == nil && t.After(now) {
		return min(max(t.Sub(now), time.Minute), time.Hour)
	}
	return 5 * time.Minute
}
