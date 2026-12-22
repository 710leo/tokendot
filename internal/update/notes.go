package update

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	NotesOK          = "ok"
	NotesMissing     = "missing"
	NotesUnavailable = "unavailable"
	NotesChanged     = "changed"
)

// Notes is the public, text-only part of the tagged update manifest.
type Notes struct {
	Version    string              `json:"version"`
	State      string              `json:"state"`
	Highlights map[string][]string `json:"highlights,omitempty"`
}

type notesRequest struct {
	version string
	done    chan struct{}
	result  Notes
}

var stableRelease = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// Notes never triggers a check. Only the release already offered by the core
// can be looked up. Share one bounded request, even if a dialog closes early.
func (c *Client) Notes(ctx context.Context, version string) Notes {
	c.mu.Lock()
	current := c.status()
	if !c.parsed || current.State != StateAvailable || current.Latest != version || len(version) > 32 || !stableRelease.MatchString(version) {
		c.mu.Unlock()
		return Notes{Version: version, State: NotesChanged}
	}
	req := c.notes
	if req == nil || req.version != version {
		req = &notesRequest{version: version, done: make(chan struct{})}
		c.notes = req
		go func() {
			result := c.fetchNotes(context.WithoutCancel(ctx), version)
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.rec.Latest != version {
				result = Notes{Version: version, State: NotesChanged}
			}
			if result.State != NotesOK && result.State != NotesMissing && c.notes == req {
				c.notes = nil
			}
			req.result = result
			close(req.done)
		}()
	}
	c.mu.Unlock()
	select {
	case <-req.done:
		return req.result
	case <-ctx.Done():
		return Notes{Version: version, State: NotesUnavailable}
	}
}

func (c *Client) fetchNotes(ctx context.Context, version string) Notes {
	ctx, cancel := context.WithTimeout(ctx, min(c.o.Timeout, 4*time.Second))
	defer cancel()
	target := c.o.Manifest
	if target == "" {
		target = ReleasesURL + "download/v" + version + "/latest.json"
	}
	out := Notes{Version: version, State: NotesUnavailable}
	resp, err := c.get(ctx, c.o.HTTPClient, target, c.o.UserAgent, "application/json")
	if err != nil {
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		out.State = NotesChanged
		return out
	}
	if resp.StatusCode != http.StatusOK {
		return out
	}
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit {
		return out
	}
	var manifest struct {
		Version    string          `json:"version"`
		Highlights json.RawMessage `json:"highlights"`
	}
	if json.Unmarshal(data, &manifest) != nil {
		return out
	}
	if manifest.Version != version {
		out.State = NotesChanged
		return out
	}
	out.State = NotesMissing
	var localized map[string]json.RawMessage
	if len(manifest.Highlights) > 16<<10 || json.Unmarshal(manifest.Highlights, &localized) != nil {
		return out
	}
	out.Highlights = make(map[string][]string)
	for _, lang := range []string{"en", "zh", "zh-Hant", "ja", "ko"} {
		var lines []string
		if json.Unmarshal(localized[lang], &lines) != nil || len(lines) == 0 || len(lines) > 5 {
			continue
		}
		valid := true
		for _, line := range lines {
			if strings.TrimSpace(line) == "" || utf8.RuneCountInString(line) > 160 || strings.ContainsAny(line, "\r\n") {
				valid = false
				break
			}
		}
		if valid {
			out.Highlights[lang] = lines
			out.State = NotesOK
		}
	}
	return out
}
