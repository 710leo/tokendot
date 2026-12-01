// Package kimicode reads local Kimi Code CLI session files and quota snapshots.
package kimicode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

// Adapter parses Kimi Code session files (wire.jsonl). It holds no state
// between calls, so one value can parse many files concurrently.
type Adapter struct{}

var _ model.StreamAdapter = (*Adapter)(nil)

// New returns a Kimi Code adapter.
func New() *Adapter { return &Adapter{} }

func (*Adapter) Name() string { return model.AgentKimiCode }

// Version is bumped whenever parsing changes, so ingest re-reads stored files.
func (*Adapter) Version() int { return 1 }

// HomeDir returns Kimi Code's data directory: KIMI_CODE_HOME when set,
// otherwise ~/.kimi-code.
func HomeDir() string {
	if dir := os.Getenv("KIMI_CODE_HOME"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".kimi-code")
}

// Roots returns the Kimi Code sessions directory.
func (*Adapter) Roots() []string {
	home := HomeDir()
	if home == "" {
		return nil
	}
	return []string{filepath.Join(home, "sessions")}
}

// Match reports whether path is a Kimi Code wire log:
// <root>/<workspace>/<session>/agents/<agentId>/wire.jsonl.
func (a *Adapter) Match(path string) bool {
	if filepath.Base(path) != "wire.jsonl" {
		return false
	}
	for _, root := range a.Roots() {
		rel, err := filepath.Rel(root, path)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) == 5 && parts[0] != "" && parts[1] != "" && parts[2] == "agents" && parts[3] != "" && parts[4] == "wire.jsonl" {
			return true
		}
	}
	return false
}

// SkipDir reports subdirectories inside Kimi Code sessions that never hold
// wire.jsonl files, so ingest avoids walking or watching thousands of tool
// output and log directories.
func (*Adapter) SkipDir(path string) bool {
	switch filepath.Base(path) {
	case "tasks", "logs", "notify":
		return true
	}
	return false
}

type fileIdentity struct {
	sessionID  string
	parentID   string
	sessionKey string // compact unique key for turn/event/fallback request IDs
	agentID    string
	sessionDir string
	sub        bool
}

// identify derives session IDs from a wire.jsonl path of the form
// .../<sessionDir>/agents/<agentId>/wire.jsonl.
func identify(path string) fileIdentity {
	agentDir := filepath.Dir(path)
	agentID := filepath.Base(agentDir)
	agentsDir := filepath.Dir(agentDir)
	if filepath.Base(agentsDir) != "agents" {
		// Fallback for synthetic test paths without the agents/<id> layout.
		stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		if stem == "" {
			stem = "unknown"
		}
		return fileIdentity{
			sessionID:  model.AgentKimiCode + ":" + stem,
			sessionKey: stem,
			agentID:    "main",
			sessionDir: agentDir,
		}
	}
	sessionDir := filepath.Dir(agentsDir)
	rawSession := filepath.Base(sessionDir)
	if agentID == "" {
		agentID = "main"
	}
	if agentID != "main" {
		return fileIdentity{
			sessionID:  model.AgentKimiCode + ":" + rawSession + "/" + agentID,
			parentID:   model.AgentKimiCode + ":" + rawSession,
			sessionKey: rawSession + "/" + agentID,
			agentID:    agentID,
			sessionDir: sessionDir,
			sub:        true,
		}
	}
	return fileIdentity{
		sessionID:  model.AgentKimiCode + ":" + rawSession,
		sessionKey: rawSession,
		agentID:    agentID,
		sessionDir: sessionDir,
	}
}

type sessionState struct {
	cwd       string
	title     string
	createdAt int64
}

// readSessionState reads sibling state.json in read-only mode. Missing or
// unreadable state files are fine; wire.jsonl alone still parses.
func readSessionState(sessionDir, agentID string, sub bool) sessionState {
	if sessionDir == "" {
		return sessionState{}
	}
	b, err := os.ReadFile(filepath.Join(sessionDir, "state.json"))
	if err != nil {
		return sessionState{}
	}
	var raw struct {
		Cwd           string          `json:"cwd"`
		WorkDir       string          `json:"workDir"`
		Title         string          `json:"title"`
		IsCustomTitle bool            `json:"isCustomTitle"`
		CreatedAt     json.RawMessage `json:"createdAt"`
		Agents        map[string]struct {
			Labels struct {
				ProfileName string `json:"profileName"`
			} `json:"labels"`
		} `json:"agents"`
	}
	if json.Unmarshal(b, &raw) != nil {
		return sessionState{}
	}
	out := sessionState{
		cwd:       firstNonEmpty(raw.Cwd, raw.WorkDir),
		createdAt: parseTimestamp(raw.CreatedAt),
	}
	if sub {
		if a, ok := raw.Agents[agentID]; ok {
			out.title = strings.TrimSpace(a.Labels.ProfileName)
		}
	} else {
		title := strings.TrimSpace(raw.Title)
		if title != "" && (title != "New Session" || raw.IsCustomTitle) {
			out.title = title
		}
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func parseTimestamp(raw json.RawMessage) int64 {
	raw = trimSpaceBytes(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return 0
	}
	if raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) == nil && s != "" {
			if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
				return t.UnixMilli()
			}
			if t, err := time.Parse(time.RFC3339, s); err == nil {
				return t.UnixMilli()
			}
		}
		return 0
	}
	var ms int64
	if json.Unmarshal(raw, &ms) == nil && ms > 0 {
		return ms
	}
	var f float64
	if json.Unmarshal(raw, &f) == nil && f > 0 {
		return int64(f)
	}
	return 0
}

func trimSpaceBytes(b []byte) []byte {
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\t' || b[0] == '\r' || b[0] == '\n') {
		b = b[1:]
	}
	for len(b) > 0 && (b[len(b)-1] == ' ' || b[len(b)-1] == '\t' || b[len(b)-1] == '\r' || b[len(b)-1] == '\n') {
		b = b[:len(b)-1]
	}
	return b
}
