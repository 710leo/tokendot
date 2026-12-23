package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/710leo/tokendot/internal/evals"
	"github.com/710leo/tokendot/internal/ingest"
	"github.com/710leo/tokendot/internal/insight"
)

// events streams ingest events, insight run progress and eval run progress as
// server-sent events until the client disconnects, the request context ends or
// one of the sources closes its subscription.
func (s *server) events(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	// A server-wide WriteTimeout would otherwise cut every stream after a
	// fixed time. Not every writer supports deadlines; that is fine.
	_ = rc.SetWriteDeadline(time.Time{})

	// Subscribe before reading the initial progress so no change between the
	// two is lost. A nil channel blocks forever, so a missing source simply
	// never fires.
	var ingestCh <-chan ingest.Event
	if s.Ingest != nil {
		c, unsubscribe := s.Ingest.Subscribe()
		defer unsubscribe()
		ingestCh = c
	}
	var insightCh <-chan insight.Run
	if s.Insight != nil {
		c, unsubscribe := s.Insight.Subscribe()
		defer unsubscribe()
		insightCh = c
	}

	var evalsCh <-chan evals.Run
	if s.Evals != nil {
		c, unsubscribe := s.Evals.Subscribe()
		defer unsubscribe()
		evalsCh = c
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)

	send := func(kind string, v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, b); err != nil {
			return err
		}
		return rc.Flush()
	}

	if send(ingest.EventProgress, ingest.Event{Kind: ingest.EventProgress, Progress: s.progress()}) != nil {
		return
	}
	tick := time.NewTicker(s.keepAlive)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ingestCh:
			if !ok || send(ev.Kind, ev) != nil {
				return
			}
		case run, ok := <-insightCh:
			// A closed channel means the engine stopped; ending the stream
			// lets the client's EventSource reconnect and resubscribe.
			if !ok || send(eventInsight, run) != nil {
				return
			}
		case run, ok := <-evalsCh:
			if !ok || send(eventEvals, run) != nil {
				return
			}
		case <-tick.C:
			// Comment lines keep proxies and the webview from closing an idle
			// connection, and surface a dead client as a write error.
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		}
	}
}
