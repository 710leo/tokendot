package codex

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// titleCache holds the thread names from <CODEX_HOME>/session_index.jsonl.
// Ingest parses files in parallel and every Parse needs the index, so it is
// read once and reloaded only when the file's path, size or mtime changes.
//
// Known limitation: a session's title is applied when its rollout file is
// parsed. A name Codex writes to the index after the rollout file last
// changed is picked up only when that rollout file changes again.
type titleCache struct {
	mu     sync.Mutex
	path   string
	size   int64
	mtime  time.Time
	loaded bool
	titles map[string]string
}

// indexPath sits next to the sessions directory that Roots returns.
func (a *Adapter) indexPath() string {
	roots := a.Roots()
	if len(roots) == 0 {
		return ""
	}
	return filepath.Join(filepath.Dir(roots[0]), "session_index.jsonl")
}

// get returns the thread names by raw session ID. A missing or unreadable
// index yields no titles; it is never an error.
func (c *titleCache) get(path string) map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if path == "" {
		return nil
	}
	st, err := os.Stat(path)
	if err != nil {
		c.loaded, c.titles = false, nil
		return nil
	}
	if c.loaded && c.path == path && c.size == st.Size() && c.mtime.Equal(st.ModTime()) {
		return c.titles
	}
	data, err := os.ReadFile(path)
	if err != nil {
		c.loaded, c.titles = false, nil
		return nil
	}
	c.path, c.size, c.mtime, c.loaded = path, st.Size(), st.ModTime(), true
	c.titles = parseIndex(data)
	return c.titles
}

// parseIndex maps each thread id to the thread_name on its last line.
// Malformed lines are skipped.
func parseIndex(data []byte) map[string]string {
	titles := map[string]string{}
	for _, line := range bytes.Split(data, []byte("\n")) {
		var e struct {
			ID         string `json:"id"`
			ThreadName string `json:"thread_name"`
		}
		if len(bytes.TrimSpace(line)) == 0 || json.Unmarshal(line, &e) != nil || e.ID == "" {
			continue
		}
		titles[e.ID] = e.ThreadName
	}
	return titles
}
