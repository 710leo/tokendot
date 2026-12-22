package update

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func offeredClient(url string) *Client {
	c := New(Options{Current: "1.0.0", Manifest: url})
	c.rec = record{CheckedAt: 1, Latest: "1.1.0"}
	return c
}

func TestNotes(t *testing.T) {
	for _, tc := range []struct {
		name, body, state string
		code              int
	}{
		{"old", `{"version":"1.1.0","notes":"https://example.org"}`, NotesMissing, 200},
		{"different", `{"version":"1.2.0","highlights":{"zh":["wrong"]}}`, NotesChanged, 200},
		{"withdrawn", "", NotesChanged, 404},
		{"malformed", "{", NotesUnavailable, 200},
		{"large", strings.Repeat(" ", 64<<10) + `{"version":"1.1.0"}`, NotesUnavailable, 200},
		{"empty", `{"version":"1.1.0","highlights":{"en":[""],"zh":"text","fr":["x"]}}`, NotesMissing, 200},
		{"too many", `{"version":"1.1.0","highlights":{"en":["1","2","3","4","5","6"]}}`, NotesMissing, 200},
		{"long", fmt.Sprintf(`{"version":"1.1.0","highlights":{"zh":["%s"]}}`, strings.Repeat("啦", 161)), NotesMissing, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.code)
				io.WriteString(w, tc.body)
			}))
			defer s.Close()
			c := offeredClient(s.URL)
			if got := c.Notes(t.Context(), "1.1.0"); got.State != tc.state || len(got.Highlights) != 0 {
				t.Fatal(got)
			}
		})
	}
}

func TestNotesShareAndRetry(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		io.WriteString(w, `{"version":"1.1.0","highlights":{"en":["<b>plain text</b>"],"ko":42}}`)
	}))
	defer s.Close()
	c := offeredClient(s.URL)
	for _, v := range []string{"", "1.2.0", "../1.1.0"} {
		if got := c.Notes(t.Context(), v); got.State != NotesChanged {
			t.Fatal(got)
		}
	}
	if got := c.Notes(t.Context(), "1.1.0"); got.State != NotesUnavailable {
		t.Fatal(got)
	}
	out := make(chan Notes, 8)
	for range cap(out) {
		go func() { out <- c.Notes(t.Context(), "1.1.0") }()
	}
	for range cap(out) {
		got := <-out
		if got.State != NotesOK || len(got.Highlights) != 1 || strings.Join(got.Highlights["en"], "") != "<b>plain text</b>" {
			t.Fatal(got)
		}
	}
	if calls.Load() != 2 || c.rec.NextAt != 0 {
		t.Fatal("unexpected checks", calls.Load(), c.rec)
	}
}

func TestNotesDiscardLateResponse(t *testing.T) {
	started, finish := make(chan struct{}), make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-finish
		io.WriteString(w, `{"version":"1.1.0","highlights":{"en":["old"]}}`)
	}))
	defer s.Close()
	c := offeredClient(s.URL)
	out := make(chan Notes, 1)
	go func() { out <- c.Notes(context.Background(), "1.1.0") }()
	<-started
	c.mu.Lock()
	c.rec.Latest = "1.2.0"
	c.mu.Unlock()
	close(finish)
	if got := <-out; got.State != NotesChanged || got.Highlights != nil {
		t.Fatal(got)
	}
}
