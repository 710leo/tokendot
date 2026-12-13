package opencode

import (
	"bytes"
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// millis is a time in unix ms. OpenCode writes numbers; anything else is 0.
type millis int64

func (m *millis) UnmarshalJSON(b []byte) error {
	if f, err := strconv.ParseFloat(string(b), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		*m = millis(f)
	}
	return nil
}

// count is a token count, written as a JSON number.
type count int64

func (c *count) UnmarshalJSON(b []byte) error {
	if f, err := strconv.ParseFloat(string(b), 64); err == nil && f > 0 && f < math.MaxInt64 {
		*c = count(f)
	}
	return nil
}

type modelRef struct {
	ID         string `json:"id"`
	ProviderID string `json:"providerID"`
	Variant    string `json:"variant"`
}

type tokenUsage struct {
	Input     count `json:"input"`
	Output    count `json:"output"`
	Reasoning count `json:"reasoning"`
	Cache     struct {
		Read  count `json:"read"`
		Write count `json:"write"`
	} `json:"cache"`
}

type failure struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Status  int    `json:"status"`
}

// envelope holds the fields of every message type that TokenDot reads.
type envelope struct {
	Type  string `json:"type"`
	Text  string `json:"text"` // user, synthetic
	Files []struct {
		Mime string `json:"mime"`
	} `json:"files"`
	Skills  []json.RawMessage `json:"skills"`
	Model   *modelRef         `json:"model"`
	Content []json.RawMessage `json:"content"`
	Finish  string            `json:"finish"`
	Tokens  *tokenUsage       `json:"tokens"`
	Error   *failure          `json:"error"`
	Status  string            `json:"status"`  // compaction
	Reason  string            `json:"reason"`  // compaction
	Summary string            `json:"summary"` // compaction
	Outcome string            `json:"outcome"` // idle
	Time    struct {
		Created    millis `json:"created"`
		FirstToken millis `json:"firstToken"`
		Streamed   millis `json:"streamed"`
		Completed  millis `json:"completed"`
	} `json:"time"`
}

// part is one item of an assistant message's content.
type part struct {
	Type  string `json:"type"`
	Text  string `json:"text"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	State struct {
		Status  string          `json:"status"`
		Input   json.RawMessage `json:"input"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Error    *failure        `json:"error"`
		Metadata json.RawMessage `json:"metadata"`
	} `json:"state"`
	Time struct {
		Created   millis `json:"created"`
		Ran       millis `json:"ran"`
		Completed millis `json:"completed"`
	} `json:"time"`
}

func (p part) resultText() string {
	var texts []string
	if p.State.Error != nil && p.State.Error.Message != "" {
		texts = append(texts, p.State.Error.Message)
	}
	for _, c := range p.State.Content {
		if c.Type == "text" && c.Text != "" {
			texts = append(texts, c.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// toolMeta is what TokenDot reads of a tool's metadata, whose other fields
// differ from tool to tool.
type toolMeta struct {
	interrupted bool   // the user stopped a shell command
	exit        *int64 // a shell command's exit code
}

func readToolMeta(raw json.RawMessage) toolMeta {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return toolMeta{}
	}
	var meta toolMeta
	_ = json.Unmarshal(fields["interrupted"], &meta.interrupted)
	var exit float64
	if json.Unmarshal(fields["exit"], &exit) == nil && exit == math.Trunc(exit) && math.Abs(exit) < 1<<31 {
		code := int64(exit)
		meta.exit = &code
	}
	return meta
}

// tool is what a tool call in a message contributes to the store.
type tool struct {
	id, name, status, errType string
	created, ran, completed   int64
	input                     json.RawMessage
	meta                      toolMeta
	resultChars               int
	result                    string // kept only for display
}

// stopped reports whether a call failed because it was interrupted: by the
// user (aborted, or a shell command marked interrupted), by a restart, or by
// the move from OpenCode 1.x.
func (t tool) stopped() bool {
	return t.status == "error" && (t.errType == "aborted" || t.errType == "tool.interrupted" || t.meta.interrupted)
}

// content is what TokenDot keeps of an assistant message's content. Text
// and tool names are kept only for display.
type content struct {
	tools     []tool
	stretches []stretch
	text      string
	calls     []string
}

// stretch is when one part of a message started and ended.
type stretch struct {
	reasoning  bool
	start, end int64
}

// add reads one part. created is its session_part row's time, which text
// parts record nowhere else, or 0 for content inline in the message.
func (c *content) add(raw []byte, created int64, keepText bool) {
	var p part
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	start := int64(p.Time.Created)
	if start == 0 {
		start = created
	}
	c.stretches = append(c.stretches, stretch{reasoning: p.Type == "reasoning", start: start, end: int64(p.Time.Completed)})
	switch p.Type {
	case "text":
		if keepText && strings.TrimSpace(p.Text) != "" {
			c.text = joinText(c.text, p.Text)
		}
	case "tool":
		if p.ID == "" {
			return
		}
		t := tool{
			id: p.ID, name: p.Name, status: p.State.Status,
			created: int64(p.Time.Created), ran: int64(p.Time.Ran), completed: int64(p.Time.Completed),
			input:       bytes.Clone(p.State.Input),
			meta:        readToolMeta(p.State.Metadata),
			resultChars: utf8.RuneCountInString(p.resultText()),
		}
		if p.State.Error != nil {
			t.errType = p.State.Error.Type
		}
		if keepText {
			t.result = p.resultText()
			c.calls = append(c.calls, p.Name)
		}
		c.tools = append(c.tools, t)
	}
}

// thinking is the time spent in reasoning parts, nil without one. Some
// providers end a reasoning part only when the whole response ends (DeepSeek
// through the OpenAI-compatible SDK), so thinking stops where the next part
// starts.
func (c content) thinking() *int64 {
	var total int64
	found := false
	for i, s := range c.stretches {
		if !s.reasoning || s.start <= 0 || s.end < s.start {
			continue
		}
		end := s.end
		for _, next := range c.stretches[i+1:] {
			if next.start >= s.start {
				end = min(end, next.start)
				break
			}
		}
		total += end - s.start
		found = true
	}
	if !found {
		return nil
	}
	return &total
}

// then appends the content that follows c.
func (c *content) then(next content) {
	c.tools = append(c.tools, next.tools...)
	c.stretches = append(c.stretches, next.stretches...)
	c.text = joinText(c.text, next.text)
	c.calls = append(c.calls, next.calls...)
}

func joinText(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + "\n\n" + b
}

// message is one session_message row reduced to what parsing needs.
type message struct {
	id, typ  string
	seq      int64
	created  int64 // the row's time_created
	updated  int64
	env      envelope
	parseErr bool
	// OpenCode 2.3 and later keep an assistant message's content in
	// session_part rows; older rows have it inline, and a row can have
	// both, the parts first.
	parts, inline content
	prompt        string // user text, kept only for display
	// bound is when the next message of the session was created, or the
	// session's last activity for its last message; 0 when unknown.
	bound int64
}

// setBounds gives each message the time its successor was created.
func setBounds(msgs []*message, last int64) {
	for i, m := range msgs {
		m.bound = last
		if i+1 < len(msgs) {
			m.bound = msgs[i+1].created
		}
	}
}

// done is when an assistant step ended, 0 while it runs. Sessions moved from
// OpenCode 1.x take the end from when the 1.x row was last written, which is
// when 1.2 moved JSON storage to SQLite for older sessions. Without the
// stream times OpenCode 2 records, a step ends before the next message.
func (m *message) done() int64 {
	t := m.env.Time
	end := int64(t.Completed)
	if end > 0 && !m.streams() && m.bound > 0 && end > m.bound {
		end = max(m.bound, int64(t.Created))
	}
	return end
}

// streams reports whether a step has the stream times OpenCode 2 records.
// Steps moved from 1.x have none.
func (m *message) streams() bool { return m.env.Time.FirstToken > 0 || m.env.Time.Streamed > 0 }

// end is the last time a message records.
func (m *message) end() int64 {
	created := int64(m.env.Time.Created)
	switch m.typ {
	case "assistant":
		return max(created, m.done())
	case "compaction":
		end := m.updated
		if m.bound > 0 {
			end = min(end, m.bound)
		}
		return max(created, end)
	}
	return created
}

func (m *message) content() content {
	c := m.parts
	c.tools = append([]tool(nil), c.tools...)
	c.stretches = append([]stretch(nil), c.stretches...)
	c.calls = append([]string(nil), c.calls...)
	c.then(m.inline)
	return c
}

// forkCopy matches the ID a fork gives the messages it copies from its
// parent: "msg_<event>_<seq>". OpenCode's own IDs have no underscore after
// the prefix.
var forkCopy = regexp.MustCompile(`^msg_[^_]+_([0-9]+)$`)

func (m *message) forkCopy() bool {
	sub := forkCopy.FindStringSubmatch(m.id)
	return sub != nil && sub[1] == strconv.FormatInt(m.seq, 10)
}

func decodeMessage(id, typ string, seq, created, updated int64, data []byte, keepText bool) *message {
	m := &message{id: id, typ: typ, seq: seq, created: created, updated: updated}
	if err := json.Unmarshal(data, &m.env); err != nil {
		m.parseErr = true
		return m
	}
	if m.env.Time.Created == 0 {
		m.env.Time.Created = millis(created)
	}
	if keepText && typ == "user" {
		m.prompt = m.env.Text
	}
	for _, raw := range m.env.Content {
		m.inline.add(raw, 0, keepText)
	}
	m.env.Content = nil
	return m
}
