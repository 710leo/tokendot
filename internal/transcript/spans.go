package transcript

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/710leo/tokendot/internal/adapter/agy"
	"github.com/710leo/tokendot/internal/adapter/opencode"
	"github.com/710leo/tokendot/internal/model"
)

// Content is the text of one span as the session file has it.
type Content struct {
	// Input is a tool call's arguments. A model request has none of its own:
	// what it was sent is the whole conversation up to that point.
	Input string
	// Output is a tool call's result, or the text the model wrote in one
	// request.
	Output string
	// Calls names the tools a model request asked for, in order.
	Calls []string
}

// ToolContent reads the arguments and the result of one tool call. id is the
// call's ID in the store ("cc:tool:..." or "cx:tool:..."). found is false when
// the file does not hold the call.
func ToolContent(agent, path, id string) (c Content, found bool, err error) {
	switch agent {
	case model.AgentClaudeCode:
		if raw, ok := strings.CutPrefix(id, "cc:tool:"); ok && raw != "" {
			return claudeTool(path, raw)
		}
	case model.AgentCodex:
		if raw, ok := strings.CutPrefix(id, "cx:tool:"); ok && raw != "" {
			return codexTool(path, raw)
		}
	case model.AgentAgy:
		return agySpan(path, id, true)
	case model.AgentKimiCode:
		if raw, ok := strings.CutPrefix(id, "km:tool:"); ok && raw != "" {
			return kimiTool(path, raw)
		}
	case model.AgentOpenCode:
		if strings.HasPrefix(id, "oc:tool:") {
			return openCodeSpan(path, id)
		}
	case model.AgentDsh:
		return dshTool(path, id)
	}
	return Content{}, false, nil
}

// RequestContent reads what the model wrote in one request: its text and the
// tools it asked for, or the message of an API error. id is the request's ID in the store ("cc:..." or
// "cx:..."). found is false when the file does not hold the request.
func RequestContent(agent, path, id string) (c Content, found bool, err error) {
	switch agent {
	case model.AgentClaudeCode:
		// An API error has no response; what it says is its message.
		if uuid, ok := strings.CutPrefix(id, "cc:err:"); ok && uuid != "" {
			text, found, err := claudeError(path, uuid)
			return Content{Output: text}, found, err
		}
		if raw, ok := strings.CutPrefix(id, "cc:"); ok && raw != "" {
			msg, req, _ := strings.Cut(raw, ":")
			return claudeRequest(path, msg, req)
		}
	case model.AgentCodex:
		if raw, ok := strings.CutPrefix(id, "cx:"); ok && raw != "" {
			return codexRequest(path, raw)
		}
	case model.AgentAgy:
		return agySpan(path, id, false)
	case model.AgentKimiCode:
		if strings.HasPrefix(id, "km:err:") {
			text, found, err := kimiError(path, id)
			return Content{Output: text}, found, err
		}
		if raw, ok := strings.CutPrefix(id, "km:r:"); ok && raw != "" {
			return kimiRequest(path, raw)
		}
	case model.AgentOpenCode:
		if strings.HasPrefix(id, "oc:r:") {
			return openCodeSpan(path, id)
		}
	case model.AgentDsh:
		return dshRequest(path, id)
	}
	return Content{}, false, nil
}

func agySpan(path, id string, tool bool) (Content, bool, error) {
	text, found, err := agy.ReadSpan(context.Background(), path, id, tool)
	return Content{Input: pretty(text.Input), Output: text.Output, Calls: text.Calls}, found, err
}

func openCodeSpan(path, id string) (Content, bool, error) {
	text, found, err := opencode.ReadSpan(context.Background(), path, id)
	return Content{Input: pretty(text.Input), Output: text.Output, Calls: text.Calls}, found, err
}

// pretty indents s when it is a JSON object or array, and returns it as it
// is otherwise.
func pretty(s string) string {
	t := strings.TrimSpace(s)
	if t == "" || (t[0] != '{' && t[0] != '[') {
		return s
	}
	var buf bytes.Buffer
	if json.Indent(&buf, []byte(t), "", "  ") != nil {
		return s
	}
	return buf.String()
}

// ---- Claude Code

type ccSpanLine struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId"`
	Message   struct {
		ID      string          `json:"id"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type ccSpanBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Text      string          `json:"text"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
}

func ccBlocks(raw json.RawMessage) []ccSpanBlock {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		return nil
	}
	var blocks []ccSpanBlock
	_ = json.Unmarshal(raw, &blocks)
	return blocks
}

func claudeTool(path, toolID string) (Content, bool, error) {
	var c Content
	var call, result bool
	needle := []byte(`"` + toolID + `"`)
	err := eachLineUntil(path, func(line []byte) bool {
		if !bytes.Contains(line, needle) {
			return true
		}
		var rec ccSpanLine
		if json.Unmarshal(line, &rec) != nil {
			return true
		}
		for _, b := range ccBlocks(rec.Message.Content) {
			switch {
			case !call && rec.Type == "assistant" && b.Type == "tool_use" && b.ID == toolID:
				call = true
				c.Input = pretty(string(b.Input))
			case !result && rec.Type == "user" && b.Type == "tool_result" && b.ToolUseID == toolID:
				result = true
				c.Output = ccContentText(b.Content, false)
			}
		}
		return !(call && result)
	})
	return c, call, err
}

func claudeRequest(path, msgID, requestID string) (Content, bool, error) {
	var c Content
	var texts []string
	found := false
	needle := []byte(`"` + msgID + `"`)
	err := eachLine(path, func(line []byte) {
		if !bytes.Contains(line, needle) {
			return
		}
		var rec ccSpanLine
		if json.Unmarshal(line, &rec) != nil || rec.Type != "assistant" || rec.Message.ID != msgID {
			return
		}
		if requestID != "" && rec.RequestID != requestID {
			return
		}
		found = true
		// A response is written one block per line, so the lines of a
		// request add up to its whole output.
		for _, b := range ccBlocks(rec.Message.Content) {
			switch b.Type {
			case "text":
				if strings.TrimSpace(b.Text) != "" {
					texts = append(texts, b.Text)
				}
			case "tool_use":
				c.Calls = append(c.Calls, b.Name)
			}
		}
	})
	c.Output = strings.Join(texts, "\n\n")
	return c, found, err
}

// ---- Codex

type cxSpanPayload struct {
	Type       string          `json:"type"`
	Role       string          `json:"role"`
	CallID     string          `json:"call_id"`
	Name       string          `json:"name"`
	Namespace  string          `json:"namespace"`
	Arguments  string          `json:"arguments"`
	Input      json.RawMessage `json:"input"`
	Output     json.RawMessage `json:"output"`
	ResponseID string          `json:"response_id"`
	Content    []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

// cxText is a value Codex writes either as a string or as a list of items
// with a "text" each.
func cxText(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return ""
	}
	switch raw[0] {
	case '"':
		var s string
		_ = json.Unmarshal(raw, &s)
		return s
	case '[':
		var items []struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(raw, &items)
		parts := make([]string, 0, len(items))
		for _, it := range items {
			parts = append(parts, it.Text)
		}
		return strings.Join(parts, "\n")
	}
	return string(raw)
}

func cxToolName(name, ns string) string {
	if ns != "" && ns != "functions" {
		return ns + "." + name
	}
	return name
}

var cxOutputPrefix = regexp.MustCompile(`^\{"timestamp":"[^"]*","(?:ordinal":\d+,")?type":"response_item","payload":\{"type":"(?:function|custom_tool)_call_output"`)

// cxOutputLine reports whether a line is a tool result, from how Codex
// writes the start of one. A line written another way is decoded instead.
func cxOutputLine(line []byte) bool {
	return cxOutputPrefix.Match(line[:min(len(line), 160)])
}

func codexTool(path, callID string) (Content, bool, error) {
	var c Content
	var call, result bool
	needle := []byte(`"` + callID + `"`)
	err := eachLineUntil(path, func(line []byte) bool {
		if !bytes.Contains(line, needle) {
			return true
		}
		var rec cxLine
		var p cxSpanPayload
		if json.Unmarshal(line, &rec) != nil || rec.Type != "response_item" || json.Unmarshal(rec.Payload, &p) != nil || p.CallID != callID {
			return true
		}
		switch p.Type {
		case "function_call":
			if !call {
				call = true
				c.Input = pretty(p.Arguments)
			}
		case "custom_tool_call":
			if !call {
				call = true
				c.Input = pretty(cxText(p.Input))
			}
		case "function_call_output", "custom_tool_call_output":
			if !result {
				result = true
				c.Output = pretty(cxText(p.Output))
			}
		}
		return !(call && result)
	})
	return c, call, err
}

// codexRequest collects what the model wrote between the end of the step
// before a response and the record that ends the response. The steps are the
// adapter's: a turn starting, its context or prompt, a tool returning, a
// compaction and the previous response.
func codexRequest(path, responseID string) (Content, bool, error) {
	var c Content
	var texts []string
	found := false
	reset := func() { texts, c.Calls = nil, nil }
	markers := [][]byte{[]byte(`"response_item"`), []byte(`"token_usage_record"`), []byte(`"task_started"`), []byte(`"turn_context"`), []byte(`"compacted"`)}
	err := eachLineUntil(path, func(line []byte) bool {
		hit := false
		for _, m := range markers {
			if bytes.Contains(line, m) {
				hit = true
				break
			}
		}
		if !hit {
			return true
		}
		// Tool results are most of the file and only end a step; telling
		// them apart by their prefix skips decoding megabytes of output.
		if cxOutputLine(line) {
			reset()
			return true
		}
		var rec cxLine
		if json.Unmarshal(line, &rec) != nil {
			return true
		}
		var p cxSpanPayload
		_ = json.Unmarshal(rec.Payload, &p)
		switch rec.Type {
		case "turn_context", "compacted":
			reset()
		case "event_msg":
			if p.Type == "task_started" {
				reset()
			}
		case "token_usage_record":
			if p.ResponseID == responseID {
				found = true
				return false
			}
			reset()
		case "response_item":
			switch p.Type {
			case "message":
				if p.Role == "user" {
					reset()
					return true
				}
				if p.Role != "assistant" {
					return true
				}
				var b strings.Builder
				for _, part := range p.Content {
					if part.Type == "output_text" {
						b.WriteString(part.Text)
					}
				}
				if strings.TrimSpace(b.String()) != "" {
					texts = append(texts, b.String())
				}
			case "function_call", "custom_tool_call":
				c.Calls = append(c.Calls, cxToolName(p.Name, p.Namespace))
			case "function_call_output", "custom_tool_call_output":
				reset()
			}
		}
		return true
	})
	if !found {
		return Content{}, false, err
	}
	c.Output = strings.Join(texts, "\n\n")
	return c, true, err
}

// ---- Kimi Code

type kmLoopLine struct {
	Type  string `json:"type"`
	Event struct {
		Type       string          `json:"type"`
		UUID       string          `json:"uuid"`
		StepUUID   string          `json:"stepUuid"`
		ToolCallID string          `json:"toolCallId"`
		Name       string          `json:"name"`
		Args       json.RawMessage `json:"args"`
		Part       struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"part"`
		Result *struct {
			Output string `json:"output"`
		} `json:"result"`
	} `json:"event"`
}

func kimiTool(path, toolCallID string) (Content, bool, error) {
	var c Content
	var call, result bool
	needle := []byte(`"` + toolCallID + `"`)
	err := eachLineUntil(path, func(line []byte) bool {
		if !bytes.Contains(line, needle) {
			return true
		}
		var rec kmLoopLine
		if json.Unmarshal(line, &rec) != nil || rec.Type != "context.append_loop_event" || rec.Event.ToolCallID != toolCallID {
			return true
		}
		switch rec.Event.Type {
		case "tool.call":
			if !call {
				call = true
				c.Input = pretty(string(rec.Event.Args))
			}
		case "tool.result":
			if !result && rec.Event.Result != nil {
				result = true
				c.Output = pretty(rec.Event.Result.Output)
			}
		}
		return !(call && result)
	})
	return c, call, err
}

func kimiRequest(path, stepUUID string) (Content, bool, error) {
	var c Content
	var texts []string
	found := false
	inStep := false
	needle := []byte(`"` + stepUUID + `"`)
	err := eachLineUntil(path, func(line []byte) bool {
		if !inStep && !bytes.Contains(line, needle) {
			return true
		}
		var rec kmLoopLine
		if json.Unmarshal(line, &rec) != nil || rec.Type != "context.append_loop_event" {
			return true
		}
		ev := rec.Event
		switch ev.Type {
		case "step.begin":
			if ev.UUID == stepUUID {
				inStep = true
				found = true
			}
		case "step.end":
			if ev.UUID == stepUUID {
				found = true
				return false
			}
		case "content.part":
			if (inStep || ev.StepUUID == stepUUID) && ev.Part.Type == "text" && strings.TrimSpace(ev.Part.Text) != "" {
				found = true
				texts = append(texts, ev.Part.Text)
			}
		case "tool.call":
			if (inStep || ev.StepUUID == stepUUID) && ev.Name != "" {
				found = true
				c.Calls = append(c.Calls, ev.Name)
			}
		}
		return true
	})
	if !found {
		return Content{}, false, err
	}
	c.Output = strings.Join(texts, "\n\n")
	return c, true, err
}
