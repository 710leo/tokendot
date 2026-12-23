package transcript

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/710leo/tokendot/internal/model"
)

// Start is what a session file says about the repository the work began in,
// and the shell commands the session ran.
type Start struct {
	// Commit is the commit checked out when the session began. Only Codex
	// records it.
	Commit string
	// Branch is the branch checked out when the session began.
	Branch string
	// Commands are the inputs of the session's shell calls, in order: the
	// command itself for Claude Code, the call's whole input for Codex.
	Commands []string
}

// ReadStart reads Start from a Claude Code or Codex session file. Other agents
// give an empty Start.
func ReadStart(agent, path string) (Start, error) {
	switch agent {
	case model.AgentClaudeCode:
		return claudeStart(path)
	case model.AgentCodex:
		return codexStart(path)
	}
	return Start{}, nil
}

func claudeStart(path string) (Start, error) {
	var s Start
	branch, call := []byte(`"gitBranch"`), []byte(`"tool_use"`)
	err := eachLine(path, func(line []byte) {
		if s.Branch == "" && bytes.Contains(line, branch) {
			var rec struct {
				GitBranch string `json:"gitBranch"`
			}
			if json.Unmarshal(line, &rec) == nil && rec.GitBranch != "HEAD" {
				s.Branch = rec.GitBranch
			}
		}
		if !bytes.Contains(line, call) {
			return
		}
		var rec ccSpanLine
		if json.Unmarshal(line, &rec) != nil || rec.Type != "assistant" {
			return
		}
		for _, b := range ccBlocks(rec.Message.Content) {
			if b.Type != "tool_use" || (b.Name != "Bash" && b.Name != "PowerShell" && b.Name != "Monitor") {
				continue
			}
			var in struct {
				Command string `json:"command"`
			}
			if json.Unmarshal(b.Input, &in) == nil && in.Command != "" {
				s.Commands = append(s.Commands, in.Command)
			}
		}
	})
	return s, err
}

func codexStart(path string) (Start, error) {
	var s Start
	first := true
	meta, call := []byte(`"session_meta"`), []byte(`_call"`)
	err := eachLine(path, func(line []byte) {
		if first && bytes.Contains(line, meta) {
			var rec cxLine
			var p struct {
				Git struct {
					CommitHash string `json:"commit_hash"`
					Branch     string `json:"branch"`
				} `json:"git"`
			}
			// A forked session repeats its parent's header after its own.
			if json.Unmarshal(line, &rec) == nil && rec.Type == "session_meta" && json.Unmarshal(rec.Payload, &p) == nil {
				first = false
				s.Commit, s.Branch = p.Git.CommitHash, p.Git.Branch
			}
			return
		}
		if !bytes.Contains(line[:min(len(line), 400)], call) {
			return
		}
		var rec cxLine
		var p cxSpanPayload
		if json.Unmarshal(line, &rec) != nil || rec.Type != "response_item" || json.Unmarshal(rec.Payload, &p) != nil {
			return
		}
		switch p.Type {
		case "function_call":
			if strings.Contains(p.Name, "shell") || strings.Contains(p.Name, "exec") {
				s.Commands = append(s.Commands, p.Arguments)
			}
		case "custom_tool_call":
			// A patch is not a command: its text may well mention one.
			if p.Name != "apply_patch" {
				s.Commands = append(s.Commands, cxText(p.Input))
			}
		}
	})
	return s, err
}
