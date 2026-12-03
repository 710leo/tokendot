package geminireset

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/resetfeed"
)

func TestNextResetKeepsAnnouncementAndConfirmationDistinct(t *testing.T) {
	list, err := decode([]byte(`{
		"schemaVersion":"1.0","productId":"antigravity","dataAsOf":"2026-12-03T11:02:15Z",
		"events":[
			{"eventId":"current","eventType":"extra_public_reset","revision":2,
			 "modelScope":{"gemini":true,"models":["Gemini"]},"affectedUsers":"all_users",
			 "lifecycle":"expired_unconfirmed","announcementAt":"2026-12-01T06:19:52Z","expiresAt":"2026-12-03T06:19:52Z",
			 "evidence":[{"sourceUrl":"https://x.com/_mohansolo/status/2127648858826223888","publishedAt":"2026-12-01T06:19:52Z"}]},
			{"eventId":"previous","eventType":"extra_public_reset","revision":2,"modelScope":{"kind":"all_models"},
			 "lifecycle":"confirmed","announcementAt":"2026-11-26T07:19:24Z","confirmedAt":"2026-11-26T07:28:49Z",
			 "evidence":[{"sourceUrl":"https://x.com/_mohansolo/status/2125851902009311306","publishedAt":"2026-11-26T07:19:24Z"},
			             {"sourceUrl":"https://x.com/kevinhou22/status/2125854270289240346","publishedAt":"2026-11-26T07:28:49Z"},
			             {"sourceUrl":"https://x.com.evil.example/_mohansolo/status/123"}]},
			{"eventId":"other","eventType":"extra_public_reset","revision":1,"modelScope":{"gemini":false},
			 "lifecycle":"confirmed","confirmedAt":"2026-12-02T11:00:00Z"},
			{"eventId":"corrected","eventType":"extra_public_reset","revision":1,"modelScope":{"gemini":true},
			 "lifecycle":"confirmed","confirmedAt":"2026-12-02T10:00:00Z"},
			{"eventId":"corrected","eventType":"extra_public_reset","revision":2,"modelScope":{"gemini":false},
			 "lifecycle":"confirmed","confirmedAt":"2026-12-02T10:00:00Z"}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	now := list.DataAsOf.Add(time.Hour)
	got := list.status(now, false)
	if got.State != StateAvailable || got.Source != SourceURL || got.Stale {
		t.Fatalf("status = %+v", got)
	}
	if got.Notice == nil || got.Notice.Lifecycle != "expired_unconfirmed" || got.Notice.ConfirmedAt != 0 ||
		got.Notice.AffectedUsers != "all_users" || len(got.Notice.Sources) != 1 {
		t.Fatalf("notice = %+v", got.Notice)
	}
	wantConfirmed := time.Date(2026, 11, 26, 7, 28, 49, 0, time.UTC).UnixMilli()
	if got.LastConfirmed == nil || got.LastConfirmed.ConfirmedAt != wantConfirmed || !got.LastConfirmed.AllModels ||
		len(got.LastConfirmed.Sources) != 2 || got.LastConfirmed.Sources[1].PublishedAt != wantConfirmed {
		t.Fatalf("last confirmation = %+v", got.LastConfirmed)
	}
	if !list.status(now.Add(2*time.Hour), false).Stale {
		t.Fatal("old source check was shown as fresh")
	}
}

func TestNextResetCacheRespectsMinimumIntervalAndKeepsValidData(t *testing.T) {
	now := time.Date(2026, 12, 3, 11, 5, 0, 0, time.UTC)
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" || r.Header.Get("User-Agent") != "TokenDot/test" || r.Header.Get("Accept") != "application/json" {
			t.Errorf("unexpected request to feed: %s, %s", r.URL, r.Header.Get("User-Agent"))
		}
		if hits.Add(1) == 1 {
			fmt.Fprint(w, `{"schemaVersion":"1.0","productId":"antigravity","dataAsOf":"2026-12-03T11:02:15Z","events":[]}`)
			return
		}
		fmt.Fprint(w, `{"schemaVersion":"2.0","events":[]}`)
	}))
	defer server.Close()
	options := resetfeed.Options{
		Endpoint: server.URL, CachePath: filepath.Join(t.TempDir(), CacheFilename),
		UserAgent: "TokenDot/test", Now: func() time.Time { return now },
	}
	ctx := context.Background()
	client := New(options)
	if got := client.Get(ctx); got.State != StateAvailable || got.Stale {
		t.Fatalf("first response = %+v", got)
	}
	now = now.Add(5*time.Minute - time.Second)
	if got := New(options).Get(ctx); got.State != StateAvailable || got.Stale || hits.Load() != 1 {
		t.Fatalf("disk cache before minimum interval = %+v, requests = %d", got, hits.Load())
	}
	now = now.Add(time.Second)
	if got := client.Get(ctx); got.State != StateAvailable || !got.Stale || hits.Load() != 2 {
		t.Fatalf("fallback after invalid response = %+v, requests = %d", got, hits.Load())
	}
	if got := client.Get(ctx); got.State != StateAvailable || hits.Load() != 2 {
		t.Fatalf("retry inside minimum interval = %+v, requests = %d", got, hits.Load())
	}
}
