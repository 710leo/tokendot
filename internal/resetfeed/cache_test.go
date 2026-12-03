package resetfeed

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestCanceledCallerDoesNotCancelSharedRefresh(t *testing.T) {
	var requests atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			io.WriteString(w, `{"state":"fresh"}`)
		case <-r.Context().Done():
		}
	}))
	defer server.Close()

	client := New(Options{Endpoint: server.URL}, func(raw []byte) error {
		var value map[string]string
		return json.Unmarshal(raw, &value)
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan *Snapshot, 1)
	go func() {
		snap, _ := client.Get(ctx, Locale{})
		first <- snap
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream request did not start")
	}
	cancel()
	select {
	case snap := <-first:
		if snap != nil {
			t.Fatal("first caller had no cache yet")
		}
	case <-time.After(time.Second):
		t.Fatal("canceled caller is still waiting")
	}
	close(release)
	if snap, stale := client.Get(context.Background(), Locale{}); snap == nil || stale || requests.Load() != 1 {
		t.Fatalf("snapshot = %+v, stale = %v, requests = %d", snap, stale, requests.Load())
	}
}
