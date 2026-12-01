// Package claudecode reads Claude Code session files (JSONL) into TokenDot
// records. The rules are in docs/implementation-plan.md §5.3; the Python
// reference in tools/fixtures/expected.py is the tie-breaker.
package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/710leo/tokendot/internal/model"
)

// Adapter implements model.Adapter for Claude Code. It holds no state between
// calls, so one value can parse many files concurrently.
type Adapter struct{}

var _ model.StreamAdapter = (*Adapter)(nil)

// New returns a Claude Code adapter.
func New() *Adapter { return &Adapter{} }

// Name implements model.Adapter.
func (*Adapter) Name() string { return model.AgentClaudeCode }

// Version implements model.Adapter.
func (*Adapter) Version() int { return 6 }

// Roots implements model.Adapter.
func (*Adapter) Roots() []string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return []string{filepath.Join(dir, "projects")}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return []string{filepath.Join(home, ".claude", "projects")}
}

// Match implements model.Adapter. It accepts <root>/<project>/<session>.jsonl
// and <root>/<project>/<session>/subagents/<name>.jsonl and nothing else, so
// tool-results/ dumps and .meta.json sidecars are ignored.
func (a *Adapter) Match(path string) bool {
	for _, root := range a.Roots() {
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		parts := strings.Split(rel, string(filepath.Separator))
		name := parts[len(parts)-1]
		if !strings.HasSuffix(name, ".jsonl") || name == ".jsonl" {
			continue
		}
		switch len(parts) {
		case 2:
			return true
		case 4:
			if parts[2] == "subagents" {
				return true
			}
		}
	}
	return false
}

// identify derives the session identity from the file's place on disk; the
// raw IDs inside the file are not needed for it.
func identify(path string) (id, parentID string, sub bool) {
	dir, file := filepath.Split(path)
	stem := strings.TrimSuffix(file, ".jsonl")
	dir = filepath.Clean(dir)
	if filepath.Base(dir) == "subagents" {
		parent := filepath.Base(filepath.Dir(dir))
		return model.AgentClaudeCode + ":" + parent + "/" + stem, model.AgentClaudeCode + ":" + parent, true
	}
	return model.AgentClaudeCode + ":" + stem, "", false
}

// subagentTitle reads the description from the sidecar meta file. The file is
// optional, so any failure just means no title.
func subagentTitle(path string) string {
	b, err := os.ReadFile(strings.TrimSuffix(path, ".jsonl") + ".meta.json")
	if err != nil {
		return ""
	}
	var meta struct {
		Description string `json:"description"`
	}
	if json.Unmarshal(b, &meta) != nil {
		return ""
	}
	return meta.Description
}
