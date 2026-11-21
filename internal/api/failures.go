package api

import (
	"errors"
	"io/fs"
	"net/http"

	"github.com/710leo/tokendot/internal/store"
	"github.com/710leo/tokendot/internal/transcript"
)

// The failed spans behind the error count: API errors and failed tool calls.
// What each one said is read from the session file, like the other content
// endpoints, masked and cut.

const (
	defaultErrorLimit = 50
	maxErrorLimit     = 200
	maxErrorText      = 2000 // characters of one failure's text in a list
)

// errorGroups is the body of GET /errors.
type errorGroups struct {
	// Total is the sum of the groups' counts: the error count of the period.
	Total  int64              `json:"total"`
	Groups []store.ErrorGroup `json:"groups"`
}

// errorSpan is one failed span and what it said.
type errorSpan struct {
	store.ErrorSpan
	// Available is false when the session file is gone or no longer holds
	// the span; Text is then empty.
	Available bool   `json:"available"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
}

// errorSpans is the body of GET /errors/spans.
type errorSpans struct {
	Total    int64       `json:"total"`
	Spans    []errorSpan `json:"spans"`
	Redacted int         `json:"redacted"`
}

func (s *server) errorGroups(w http.ResponseWriter, r *http.Request) {
	f, err := parseFilter(r.URL.Query(), true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	groups, err := s.Store.ErrorGroups(r.Context(), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := errorGroups{Groups: nonNil(groups)}
	for _, g := range groups {
		out.Total += g.Count
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) errorSpans(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, err := parseFilter(q, true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	limit, set, err := intParam(q, "limit")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !set {
		limit = defaultErrorLimit
	}
	if limit < 1 || limit > maxErrorLimit {
		s.fail(w, r, badRequest("limit must be from 1 to %d", maxErrorLimit))
		return
	}
	list, err := s.Store.ErrorSpans(r.Context(), store.ErrorQuery{Filter: f, Key: q.Get("key"), Limit: int(limit)})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := errorSpans{Total: list.Total, Spans: make([]errorSpan, 0, len(list.Spans))}
	for _, sp := range list.Spans {
		e := errorSpan{ErrorSpan: sp}
		if !sp.Missing {
			text, found, err := transcript.ErrorText(sp.Agent, sp.Path, sp.ID, sp.SrcOff)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				s.Logger.Warn("api: reading error text", "span", sp.ID, "err", err)
			}
			if err == nil && found {
				e.Available = true
				e.Text, e.Truncated = shown(text, maxErrorText, &out.Redacted)
			}
		}
		out.Spans = append(out.Spans, e)
	}
	writeJSON(w, http.StatusOK, out)
}
