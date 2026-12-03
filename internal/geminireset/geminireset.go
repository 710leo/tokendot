// Package geminireset reads NextReset's public Antigravity reset records.
package geminireset

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/710leo/tokendot/internal/resetfeed"
)

const (
	SourceURL       = "https://nextreset.org/gemini-reset/"
	DefaultEndpoint = "https://nextreset.org/api/v1/antigravity/events.json"
	CacheFilename   = "gemini-reset-events.json"

	cacheInterval = 5 * time.Minute
	// The same upstream build can be served repeatedly. Measure its age from
	// dataAsOf so successful downloads do not make old source checks look new.
	sourceStaleAfter = 2 * time.Hour
)

const (
	StateAvailable   = "available"
	StateUnavailable = "unavailable"
	StateDisabled    = "disabled"
)

// Status is the body of GET /api/v1/gemini/reset-status.
type Status struct {
	State         string `json:"state"`
	Source        string `json:"source"`
	UpdatedAt     int64  `json:"updated_at"`
	Stale         bool   `json:"stale"`
	Notice        *Event `json:"notice,omitempty"`
	LastConfirmed *Event `json:"last_confirmed,omitempty"`
}

// Event times are Unix milliseconds. Evidence preserves links to the original
// notices, including the completion post when NextReset has verified one.
type Event struct {
	Lifecycle      string   `json:"lifecycle"`
	AnnouncementAt int64    `json:"announcement_at,omitempty"`
	ExpectedAt     int64    `json:"expected_at,omitempty"`
	ExpiresAt      int64    `json:"expires_at,omitempty"`
	ConfirmedAt    int64    `json:"confirmed_at,omitempty"`
	AllModels      bool     `json:"all_models"`
	Models         []string `json:"models,omitempty"`
	AffectedUsers  string   `json:"affected_users"`
	AffectedPlans  []string `json:"affected_plans,omitempty"`
	Sources        []Source `json:"sources,omitempty"`
}

type Source struct {
	URL         string `json:"url"`
	PublishedAt int64  `json:"published_at,omitempty"`
}

func Disabled() Status    { return Status{State: StateDisabled, Source: SourceURL} }
func Unavailable() Status { return Status{State: StateUnavailable, Source: SourceURL} }

type Client struct {
	feed *resetfeed.Client
	now  func() time.Time
}

func New(o resetfeed.Options) *Client {
	if o.Endpoint == "" {
		o.Endpoint = DefaultEndpoint
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	o.TTL = max(o.TTL, cacheInterval)
	o.MinInterval = max(o.MinInterval, cacheInterval)
	feed := resetfeed.New(o, func(raw []byte) error {
		_, err := decode(raw)
		return err
	})
	return &Client{feed: feed, now: o.Now}
}

func (c *Client) Get(ctx context.Context) Status {
	snap, stale := c.feed.Get(ctx, resetfeed.Locale{})
	if snap == nil {
		return Unavailable()
	}
	list, err := decode(snap.Raw)
	if err != nil {
		return Unavailable()
	}
	return list.status(c.now(), stale)
}

type eventList struct {
	SchemaVersion string          `json:"schemaVersion"`
	ProductID     string          `json:"productId"`
	DataAsOf      time.Time       `json:"dataAsOf"`
	Events        []upstreamEvent `json:"events"`
}

type upstreamEvent struct {
	EventID        string    `json:"eventId"`
	EventType      string    `json:"eventType"`
	Revision       int       `json:"revision"`
	Lifecycle      string    `json:"lifecycle"`
	AnnouncementAt time.Time `json:"announcementAt"`
	ExpectedAt     time.Time `json:"expectedAt"`
	ExpiresAt      time.Time `json:"expiresAt"`
	ConfirmedAt    time.Time `json:"confirmedAt"`
	AffectedUsers  string    `json:"affectedUsers"`
	AffectedPlans  []string  `json:"affectedPlans"`
	ModelScope     struct {
		Kind   string   `json:"kind"`
		Gemini bool     `json:"gemini"`
		Models []string `json:"models"`
	} `json:"modelScope"`
	Evidence []struct {
		URL         string    `json:"sourceUrl"`
		PublishedAt time.Time `json:"publishedAt"`
	} `json:"evidence"`
}

func decode(raw []byte) (eventList, error) {
	var list eventList
	if err := json.Unmarshal(raw, &list); err != nil {
		return list, err
	}
	if major, _, _ := strings.Cut(list.SchemaVersion, "."); major != "1" ||
		list.ProductID != "antigravity" || list.Events == nil || list.DataAsOf.IsZero() {
		return list, errors.New("unexpected Antigravity event feed")
	}
	return list, nil
}

func (list eventList) status(now time.Time, stale bool) Status {
	out := Status{
		State:     StateAvailable,
		Source:    SourceURL,
		UpdatedAt: list.DataAsOf.UnixMilli(),
		Stale:     stale || now.Sub(list.DataAsOf) > sourceStaleAfter,
	}

	// Keep the latest revision before checking its scope and lifecycle. A
	// correction can remove a Gemini event or withdraw a completion claim.
	revisions := make(map[string]upstreamEvent, len(list.Events))
	for _, e := range list.Events {
		if previous, ok := revisions[e.EventID]; e.EventID != "" && (!ok || e.Revision > previous.Revision) {
			revisions[e.EventID] = e
		}
	}

	var notice, confirmed upstreamEvent
	for _, e := range revisions {
		if e.EventType != "extra_public_reset" || !(e.ModelScope.Gemini || e.ModelScope.Kind == "all_models") {
			continue
		}
		switch e.Lifecycle {
		case "confirmed":
			if !e.ConfirmedAt.After(now) && newer(e.ConfirmedAt, confirmed.ConfirmedAt, e.EventID, confirmed.EventID) {
				confirmed = e
			}
		case "announced", "rolling_out", "expired_unconfirmed":
			if !e.AnnouncementAt.After(now) && newer(e.AnnouncementAt, notice.AnnouncementAt, e.EventID, notice.EventID) {
				notice = e
			}
		}
	}
	if confirmed.EventID != "" {
		out.LastConfirmed = confirmed.event()
	}
	if notice.EventID != "" {
		out.Notice = notice.event()
	}
	return out
}

func newer(t, previous time.Time, id, previousID string) bool {
	return !t.IsZero() && (t.After(previous) || (t.Equal(previous) && id > previousID))
}

func (e upstreamEvent) event() *Event {
	out := &Event{
		Lifecycle:      e.Lifecycle,
		AnnouncementAt: millis(e.AnnouncementAt),
		ExpectedAt:     millis(e.ExpectedAt),
		ExpiresAt:      millis(e.ExpiresAt),
		ConfirmedAt:    millis(e.ConfirmedAt),
		AllModels:      e.ModelScope.Kind == "all_models",
		Models:         e.ModelScope.Models,
		AffectedUsers:  e.AffectedUsers,
		AffectedPlans:  e.AffectedPlans,
	}
	for _, source := range e.Evidence {
		if link := postURL(source.URL); link != "" &&
			!slices.ContainsFunc(out.Sources, func(s Source) bool { return s.URL == link }) {
			out.Sources = append(out.Sources, Source{URL: link, PublishedAt: millis(source.PublishedAt)})
		}
	}
	return out
}

func millis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func postURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return ""
	}
	if !slices.Contains([]string{"x.com", "www.x.com", "twitter.com"}, u.Host) || !strings.Contains(u.Path, "/status/") {
		return ""
	}
	return u.String()
}
