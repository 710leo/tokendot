// Package transcript reads text out of raw session files on demand.
//
// The database keeps no prompt or response text. What the interface and the
// model analysis show of a conversation is read here from the agent's own
// session file each time, and is never stored.
package transcript

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/710leo/tokendot/internal/adapter/agy"
	"github.com/710leo/tokendot/internal/adapter/codex"
	"github.com/710leo/tokendot/internal/adapter/opencode"
	"github.com/710leo/tokendot/internal/model"
)

// TurnText is the text at the two ends of one turn.
type TurnText struct {
	Prompt string // the prompt that started the turn
	Last   string // the agent's last text in the turn
}

// eachLine calls f for every complete line of a file. Lines can be many
// megabytes (tool results, pasted files), which rules out bufio.Scanner's
// default limit. A last line without a newline may still be being written and
// is skipped, as the adapters do.
func eachLine(path string, f func(line []byte)) error {
	return eachLineUntil(path, func(line []byte) bool {
		f(line)
		return true
	})
}

// eachLineUntil is eachLine that stops reading once f returns false.
func eachLineUntil(path string, f func(line []byte) bool) error {
	fh, err := codex.Open(path)
	if err != nil {
		return err
	}
	defer fh.Close()
	r := bufio.NewReaderSize(fh, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if !f(line) {
			return nil
		}
	}
}

// ---- Claude Code

// ccLine is the part of a Claude Code record the turn texts need.
type ccLine struct {
	Type        string `json:"type"`
	UUID        string `json:"uuid"`
	IsSidechain bool   `json:"isSidechain"`
	Message     struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type ccBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

var uuidKey = []byte(`"uuid":"`)

// lineUUIDs returns every value of a "uuid" key in a raw line. A key inside a
// JSON string is escaped (\"uuid\") and does not match, so these are real
// keys; there may be more than one when a record nests another.
func lineUUIDs(line []byte) []string {
	var out []string
	for {
		i := bytes.Index(line, uuidKey)
		if i < 0 {
			return out
		}
		line = line[i+len(uuidKey):]
		j := bytes.IndexByte(line, '"')
		if j < 0 {
			return out
		}
		out = append(out, string(line[:j]))
		line = line[j:]
	}
}

// readClaudeText reads the prompt and the agent's last text of each turn.
// starts maps the uuid of every turn's start record, human or not, to the
// turn ID: a turn runs from its start record to the next one, and its last
// text is the last "text" block of the main thread in that stretch.
func readClaudeText(path string, starts map[string]string) (map[string]TurnText, error) {
	out := map[string]TurnText{}
	cur := ""
	err := eachLine(path, func(line []byte) {
		isUser := bytes.Contains(line, []byte(`"type":"user"`))
		isAssistant := bytes.Contains(line, []byte(`"type":"assistant"`))
		if !isUser && !isAssistant {
			return
		}
		turn := ""
		if isUser {
			for _, u := range lineUUIDs(line) {
				if id, ok := starts[u]; ok {
					turn = id
					break
				}
			}
			// Most user records are tool results; skip decoding them.
			if turn == "" {
				return
			}
		}
		var rec ccLine
		if json.Unmarshal(line, &rec) != nil || rec.IsSidechain {
			return
		}
		switch rec.Type {
		case "user":
			id, ok := starts[rec.UUID]
			if !ok {
				return
			}
			cur = id
			t := out[cur]
			t.Prompt = ccContentText(rec.Message.Content, false)
			out[cur] = t
		case "assistant":
			if cur == "" {
				return
			}
			if text := ccContentText(rec.Message.Content, true); text != "" {
				t := out[cur]
				t.Last = text
				out[cur] = t
			}
		}
	})
	return out, err
}

// ccContentText returns a message's text: the string itself, or its text
// blocks joined. With lastOnly it returns only the last non-empty block.
func ccContentText(raw json.RawMessage, lastOnly bool) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return ""
	}
	if raw[0] == '"' {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s
	}
	var blocks []ccBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			parts = append(parts, b.Text)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	if lastOnly {
		return parts[len(parts)-1]
	}
	return strings.Join(parts, "\n")
}

// ---- Codex

type cxLine struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

type cxPayload struct {
	Type             string `json:"type"`
	TurnID           string `json:"turn_id"`
	Role             string `json:"role"`
	LastAgentMessage string `json:"last_agent_message"`
	Content          []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

// cxInjected matches context Codex writes as a user message, such as
// <environment_context>; <command-name> has a hyphen and never matches.
var (
	cxInjected = regexp.MustCompile(`^<[a-z_]+>`)
	cxCommand  = regexp.MustCompile(`^/[A-Za-z][\w:-]*(\s|$)`)
)

// readCodexText reads the prompt and the agent's last message of each turn,
// keyed by turn ID ("cx:<turn_id>"). The prompt is found with the adapter's
// rule: the first user message after the turn's turn_context that is not
// injected context. The last message is task_complete.last_agent_message.
func readCodexText(path string) (map[string]TurnText, error) {
	type state struct {
		ctxSeen, prompted, ended bool
	}
	out := map[string]TurnText{}
	turns := map[string]*state{}
	cur := ""
	markers := [][]byte{[]byte(`"task_started"`), []byte(`"turn_context"`), []byte(`"task_complete"`), []byte(`"turn_aborted"`), []byte(`"role":"user"`)}
	err := eachLine(path, func(line []byte) {
		hit := false
		for _, m := range markers {
			if bytes.Contains(line, m) {
				hit = true
				break
			}
		}
		if !hit {
			return
		}
		var rec cxLine
		var p cxPayload
		if json.Unmarshal(line, &rec) != nil || json.Unmarshal(rec.Payload, &p) != nil {
			return
		}
		switch {
		case rec.Type == "turn_context":
			if t := turns[p.TurnID]; t != nil {
				t.ctxSeen = true
			}
		case rec.Type == "event_msg" && p.Type == "task_started":
			cur = p.TurnID
			if cur == "" {
				return
			}
			// A repeated task_started restarts the turn, as in the adapter.
			turns[cur] = &state{}
			delete(out, "cx:"+cur)
		case rec.Type == "event_msg" && (p.Type == "task_complete" || p.Type == "turn_aborted"):
			if t := turns[p.TurnID]; t != nil {
				t.ended = true
			}
			if p.Type == "task_complete" && p.LastAgentMessage != "" {
				tt := out["cx:"+p.TurnID]
				tt.Last = p.LastAgentMessage
				out["cx:"+p.TurnID] = tt
			}
		case rec.Type == "response_item" && p.Type == "message" && p.Role == "user":
			t := turns[cur]
			if t == nil || t.ended || !t.ctxSeen || t.prompted {
				return
			}
			var b strings.Builder
			for _, c := range p.Content {
				if c.Type == "input_text" {
					b.WriteString(c.Text)
				}
			}
			text := b.String()
			trimmed := strings.TrimSpace(text)
			isCommand := strings.HasPrefix(trimmed, "<command-name>") || strings.HasPrefix(trimmed, "<command-message>") || cxCommand.MatchString(trimmed)
			if cxInjected.MatchString(trimmed) && !isCommand {
				return
			}
			t.prompted = true
			tt := out["cx:"+cur]
			tt.Prompt = text
			out["cx:"+cur] = tt
		}
	})
	return out, err
}

// TurnTexts reads the text of a session's turns from its file, keyed by turn
// ID. Claude Code turns are found by the IDs given; Codex files name their
// own turns, so turnIDs is not needed there. Whatever was read before an
// error is still returned.
func TurnTexts(agent, path string, turnIDs []string) (map[string]TurnText, error) {
	switch agent {
	case model.AgentClaudeCode:
		starts := make(map[string]string, len(turnIDs))
		for _, id := range turnIDs {
			if u, ok := strings.CutPrefix(id, "cc:t:"); ok {
				starts[u] = id
			}
		}
		return readClaudeText(path, starts)
	case model.AgentCodex:
		return readCodexText(path)
	case model.AgentAgy:
		texts, err := agy.TurnTexts(context.Background(), path)
		out := make(map[string]TurnText, len(texts))
		for id, text := range texts {
			out[id] = TurnText{Prompt: text.Prompt, Last: text.Reply}
		}
		return out, err
	case model.AgentKimiCode:
		return readKimiText(path, turnIDs)
	case model.AgentOpenCode:
		texts, err := opencode.TurnTexts(context.Background(), path, turnIDs)
		out := make(map[string]TurnText, len(texts))
		for id, text := range texts {
			out[id] = TurnText{Prompt: text.Prompt, Last: text.Reply}
		}
		return out, err
	case model.AgentDsh:
		return readDshText(path)
	}
	return nil, nil
}

// ---- Kimi Code

func kimiSessionKey(path string, turnIDs []string) string {
	for _, id := range turnIDs {
		if rest, ok := strings.CutPrefix(id, "km:t:"); ok {
			if i := strings.LastIndexByte(rest, ':'); i > 0 {
				return rest[:i]
			}
		}
	}
	agentDir := filepath.Dir(path)
	agentID := filepath.Base(agentDir)
	agentsDir := filepath.Dir(agentDir)
	if filepath.Base(agentsDir) == "agents" {
		rawSession := filepath.Base(filepath.Dir(agentsDir))
		if agentID != "" && agentID != "main" {
			return rawSession + "/" + agentID
		}
		return rawSession
	}
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if stem == "" {
		return "unknown"
	}
	return stem
}

func kimiPromptText(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return ""
	}
	if raw[0] == '"' {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var texts []string
	for _, p := range parts {
		if p.Type == "text" && strings.TrimSpace(p.Text) != "" {
			texts = append(texts, p.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func readKimiText(path string, turnIDs []string) (map[string]TurnText, error) {
	key := kimiSessionKey(path, turnIDs)
	out := map[string]TurnText{}
	cur := ""
	seq := 0
	err := eachLine(path, func(line []byte) {
		isPrompt := bytes.Contains(line, []byte(`"turn.prompt"`))
		isPart := bytes.Contains(line, []byte(`"content.part"`))
		if !isPrompt && !isPart {
			return
		}
		var env struct {
			Type  string          `json:"type"`
			Input json.RawMessage `json:"input"`
			Event struct {
				Type string `json:"type"`
				Part struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"part"`
			} `json:"event"`
		}
		if json.Unmarshal(line, &env) != nil {
			return
		}
		switch env.Type {
		case "turn.prompt":
			cur = fmt.Sprintf("km:t:%s:%d", key, seq)
			seq++
			out[cur] = TurnText{Prompt: kimiPromptText(env.Input)}
		case "context.append_loop_event":
			if cur != "" && env.Event.Type == "content.part" && env.Event.Part.Type == "text" && strings.TrimSpace(env.Event.Part.Text) != "" {
				t := out[cur]
				t.Last = env.Event.Part.Text
				out[cur] = t
			}
		}
	})
	return out, err
}
