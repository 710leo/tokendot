package api

import (
	"errors"
	"io/fs"
	"net/http"
	"unicode/utf8"

	"github.com/710leo/tokendot/internal/store"
	"github.com/710leo/tokendot/internal/transcript"
)

// Conversation text is not in the database. These endpoints read it from the
// agent's own session file each time it is asked for, mask what looks like a
// secret, and cut it to a length a page can show.

const (
	maxTurnText = 4000  // characters of a prompt or a reply in the turn list
	maxSpanText = 20000 // characters of a span's input or output
)

// turnText is the two ends of one turn.
type turnText struct {
	Prompt          string `json:"prompt"`
	Reply           string `json:"reply"`
	PromptTruncated bool   `json:"prompt_truncated,omitempty"`
	ReplyTruncated  bool   `json:"reply_truncated,omitempty"`
}

// turnTexts is the body of GET /content/turns.
type turnTexts struct {
	// Available is false when none of the session's files could be read, as
	// after the agent deleted them.
	Available bool                `json:"available"`
	Turns     map[string]turnText `json:"turns"`
	// Redacted is how many secret-looking strings were masked.
	Redacted int `json:"redacted"`
}

// spanText is the body of GET /content/span.
type spanText struct {
	// Available is false when the session file is gone or no longer holds
	// the span.
	Available       bool     `json:"available"`
	Input           string   `json:"input"`
	Output          string   `json:"output"`
	InputTruncated  bool     `json:"input_truncated,omitempty"`
	OutputTruncated bool     `json:"output_truncated,omitempty"`
	Calls           []string `json:"calls"`
	Redacted        int      `json:"redacted"`
}

// redactMargin is how far past the limit a text is kept while secrets are
// masked, so that a secret lying across the cut is masked whole instead of
// leaving its first characters at the end of what is shown.
const redactMargin = 2000

// cutRunes returns the first n characters of s and whether anything was left off.
func cutRunes(s string, n int) (string, bool) {
	if len(s) <= n {
		return s, false
	}
	i := 0
	for ; n > 0 && i < len(s); n-- {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return s[:i], i < len(s)
}

// shown masks secrets in s and cuts it to limit characters.
func shown(s string, limit int, redacted *int) (string, bool) {
	s, long := cutRunes(s, limit+redactMargin)
	s, n := transcript.Redact(s)
	*redacted += n
	s, cut := cutRunes(s, limit)
	return s, cut || long
}

func (s *server) turnTexts(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("session")
	if id == "" {
		s.fail(w, r, badRequest("session is required"))
		return
	}
	files, err := s.Store.SessionFiles(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := turnTexts{Turns: map[string]turnText{}}
	for _, f := range files {
		if f.Missing || len(f.TurnIDs) == 0 {
			continue
		}
		texts, err := transcript.TurnTexts(f.Agent, f.Path, f.TurnIDs)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			s.Logger.Warn("api: reading session text", "session", f.SessionID, "err", err)
			continue
		}
		out.Available = true
		for _, turn := range f.TurnIDs {
			tt, ok := texts[turn]
			if !ok {
				continue
			}
			var t turnText
			t.Prompt, t.PromptTruncated = shown(tt.Prompt, maxTurnText, &out.Redacted)
			t.Reply, t.ReplyTruncated = shown(tt.Last, maxTurnText, &out.Redacted)
			out.Turns[turn] = t
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) spanText(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		s.fail(w, r, badRequest("id is required"))
		return
	}
	src, ok, err := s.Store.SpanSource(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := spanText{Calls: []string{}}
	if !ok || src.Missing {
		writeJSON(w, http.StatusOK, out)
		return
	}
	read := transcript.RequestContent
	if src.Type == store.SpanTool {
		read = transcript.ToolContent
	}
	c, found, err := read(src.Agent, src.Path, id)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.Logger.Warn("api: reading span text", "span", id, "err", err)
	}
	if err != nil || !found {
		writeJSON(w, http.StatusOK, out)
		return
	}
	out.Available = true
	out.Input, out.InputTruncated = shown(c.Input, maxSpanText, &out.Redacted)
	out.Output, out.OutputTruncated = shown(c.Output, maxSpanText, &out.Redacted)
	out.Calls = nonNil(c.Calls)
	writeJSON(w, http.StatusOK, out)
}
