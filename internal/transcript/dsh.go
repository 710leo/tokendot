package transcript

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/710leo/tokendot/internal/adapter/dsh"
)

// ---- DeepSeek Harness
//
// A dsh log is usually zstd-compressed, so a stored offset names a frame,
// not a line: spans are found by reading the log through the adapter's
// reader, which also leaves out what a fork inherited from its source.

type dshBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// dshText joins the text blocks of a message's content.
func dshText(blocks []dshBlock, sep string) string {
	var texts []string
	for _, b := range blocks {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			texts = append(texts, b.Text)
		}
	}
	return strings.Join(texts, sep)
}

type dshMessage struct {
	Turn    int64 `json:"turn"`
	Step    int64 `json:"step"`
	Message struct {
		ID      string     `json:"id"`
		Content []dshBlock `json:"content"`
		Source  struct {
			Kind string `json:"kind"`
		} `json:"source"`
		ToolCallID string `json:"toolCallId"`
	} `json:"message"`
}

func readDshText(path string) (map[string]TurnText, error) {
	out := map[string]TurnText{}
	cur := ""
	prompted := false
	err := dsh.ReadLog(path, func(h *dsh.Header, ev *dsh.Event) bool {
		switch ev.Type {
		case "turn/start":
			var d struct {
				Turn int64 `json:"turn"`
			}
			if json.Unmarshal(ev.Data, &d) == nil {
				cur = fmt.Sprintf("ds:t:%s:%d", h.ID, d.Turn)
				out[cur] = TurnText{}
				prompted = false
			}
		case "turn/end":
			cur = ""
		case "user/message":
			var m struct {
				Content []dshBlock `json:"content"`
				Source  struct {
					Kind string `json:"kind"`
				} `json:"source"`
			}
			if cur != "" && !prompted && json.Unmarshal(ev.Data, &m) == nil && dsh.IsPrompt(m.Source.Kind) {
				prompted = true
				t := out[cur]
				t.Prompt = dshText(m.Content, "\n")
				out[cur] = t
			}
		case "assistant/message":
			var m dshMessage
			if cur != "" && json.Unmarshal(ev.Data, &m) == nil {
				if text := dshText(m.Message.Content, "\n\n"); text != "" {
					t := out[cur]
					t.Last = text
					out[cur] = t
				}
			}
		}
		return true
	})
	return out, err
}

// dshTool reads one tool call: a model's call and its result, or a call made
// from code that run_code ran. id is "ds:tool:<session>:<call id>".
func dshTool(path, id string) (Content, bool, error) {
	rest, ok := strings.CutPrefix(id, "ds:tool:")
	if !ok {
		return Content{}, false, nil
	}
	_, callID, ok := strings.Cut(rest, ":")
	if !ok || callID == "" {
		return Content{}, false, nil
	}
	var c Content
	var call, result bool
	err := dsh.ReadLog(path, func(_ *dsh.Header, ev *dsh.Event) bool {
		switch ev.Type {
		case "tool/call":
			var d struct {
				CallID    string `json:"callId"`
				Arguments string `json:"arguments"`
			}
			if !call && json.Unmarshal(ev.Data, &d) == nil && d.CallID == callID {
				call = true
				c.Input = pretty(d.Arguments)
			}
		case "tool/result":
			var m dshMessage
			if call && !result && json.Unmarshal(ev.Data, &m) == nil && m.Message.ToolCallID == callID {
				result = true
				c.Output = pretty(dshText(m.Message.Content, "\n"))
			}
		case "tool/ptc-dispatch-start", "tool/ptc-dispatch":
			var d struct {
				SubCallID string          `json:"subCallId"`
				Arguments json.RawMessage `json:"arguments"`
				Content   []dshBlock      `json:"content"`
			}
			if json.Unmarshal(ev.Data, &d) != nil || d.SubCallID != callID {
				return true
			}
			if !call {
				call = true
				args := string(d.Arguments)
				var s string
				if json.Unmarshal(d.Arguments, &s) == nil {
					args = s
				}
				c.Input = pretty(args)
			}
			if ev.Type == "tool/ptc-dispatch" {
				result = true
				c.Output = pretty(dshText(d.Content, "\n"))
			}
		}
		return !(call && result)
	})
	return c, call, err
}

// dshRequest reads what one model request wrote, or what an API error
// said. The ID forms are those of the adapter: "ds:r:<message id>",
// "ds:r:<session>:<turn>.<step>", "ds:err:<session>:<turn>.<step>.<n>" and
// "ds:cmp:<session>:<compaction id>".
func dshRequest(path, id string) (Content, bool, error) {
	if rest, ok := strings.CutPrefix(id, "ds:err:"); ok {
		text, found, err := dshError(path, rest)
		return Content{Output: text}, found, err
	}
	if rest, ok := strings.CutPrefix(id, "ds:cmp:"); ok {
		_, cmpID, _ := strings.Cut(rest, ":")
		var c Content
		found := false
		err := dsh.ReadLog(path, func(_ *dsh.Header, ev *dsh.Event) bool {
			if ev.Type != "compaction/summary" {
				return true
			}
			var d struct {
				CompactionID string     `json:"compactionId"`
				Summary      []dshBlock `json:"summary"`
			}
			if json.Unmarshal(ev.Data, &d) == nil && d.CompactionID == cmpID && cmpID != "" {
				found = true
				c.Output = dshText(d.Summary, "\n\n")
			}
			return !found
		})
		return c, found, err
	}
	rest, ok := strings.CutPrefix(id, "ds:r:")
	if !ok || rest == "" {
		return Content{}, false, nil
	}
	msgID, turn, step := rest, int64(-1), int64(-1)
	if _, ts, ok := strings.Cut(rest, ":"); ok {
		// A message without an ID is named by its turn and step.
		msgID = ""
		turn, step = turnStep(ts)
	}
	var c Content
	found := false
	err := dsh.ReadLog(path, func(_ *dsh.Header, ev *dsh.Event) bool {
		if ev.Type != "assistant/message" {
			return true
		}
		var m dshMessage
		if json.Unmarshal(ev.Data, &m) != nil {
			return true
		}
		if (msgID != "" && m.Message.ID == msgID) || (msgID == "" && m.Message.ID == "" && m.Turn == turn && m.Step == step) {
			found = true
			c.Output = dshText(m.Message.Content, "\n\n")
			for _, b := range m.Message.Content {
				if b.Type == "tool-call" && b.Name != "" {
					c.Calls = append(c.Calls, b.Name)
				}
			}
		}
		return !found
	})
	return c, found, err
}

// turnStep parses "<turn>.<step>".
func turnStep(s string) (turn, step int64) {
	a, b, _ := strings.Cut(s, ".")
	t, err1 := strconv.ParseInt(a, 10, 64)
	st, err2 := strconv.ParseInt(b, 10, 64)
	if err1 != nil || err2 != nil {
		return -1, -1
	}
	return t, st
}

// dshError reads the failure of the n-th failed attempt of a step. rest is
// "<session>:<turn>.<step>.<n>".
func dshError(path, rest string) (string, bool, error) {
	_, pos, ok := strings.Cut(rest, ":")
	if !ok {
		return "", false, nil
	}
	i := strings.LastIndexByte(pos, '.')
	if i < 0 {
		return "", false, nil
	}
	turn, step := turnStep(pos[:i])
	n, err := strconv.Atoi(pos[i+1:])
	if err != nil || turn < 0 {
		return "", false, nil
	}
	var text string
	found := false
	seen := 0
	err = dsh.ReadLog(path, func(_ *dsh.Header, ev *dsh.Event) bool {
		if ev.Type != "assistant/attempt" {
			return true
		}
		var d struct {
			Turn   int64 `json:"turn"`
			Step   int64 `json:"step"`
			Stream []struct {
				Type  string `json:"type"`
				Chunk *struct {
					Type   string `json:"type"`
					Reason *struct {
						Kind    string `json:"kind"`
						Failure *struct {
							Message string `json:"message"`
						} `json:"failure"`
					} `json:"reason"`
				} `json:"chunk"`
			} `json:"stream"`
		}
		if json.Unmarshal(ev.Data, &d) != nil || d.Turn != turn || d.Step != step {
			return true
		}
		for _, r := range d.Stream {
			if r.Chunk == nil || r.Chunk.Type != "finish" || r.Chunk.Reason == nil || r.Chunk.Reason.Kind != "error" {
				continue
			}
			if seen == n {
				found = true
				if f := r.Chunk.Reason.Failure; f != nil {
					text = f.Message
				}
			}
			seen++
			break
		}
		return !found
	})
	return text, found, err
}
