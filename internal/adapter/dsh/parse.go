package dsh

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/710leo/tokendot/internal/model"
)

// genMinTokens is the minimum output token count required to include a request
// in generation-speed statistics (same threshold as Antigravity and Kimi Code).
const genMinTokens = 200

// ignoredTypes are event types dsh writes that carry nothing TokenDot stores.
// They are skipped without counting as unknown.
var ignoredTypes = map[string]bool{
	"action-cards/decision":                  true,
	"agent-preset/selected":                  true,
	"agent/inbox/spliced":                    true,
	"approval/asked":                         true,
	"approval/decided":                       true,
	"approval/policy":                        true,
	"command/done":                           true,
	"command/run":                            true,
	"compaction/prune":                       true,
	"deliverables/presented":                 true,
	"feedback/message-delete":                true,
	"feedback/message-put":                   true,
	"feedback/record":                        true,
	"goal/change":                            true,
	"hook/invoked":                           true,
	"hook/result":                            true,
	"image/offload":                          true,
	"job/registered":                         true,
	"job/settled":                            true,
	"llm/retry":                              true,
	"model/selection":                        true,
	"sandbox/mode":                           true,
	"schedule/change":                        true,
	"session-log-deepseek/delivery-accepted": true,
	"session/end-seed":                       true,
	"session/title-llm-request":              true,
	"subagent/catalog":                       true,
	"subagent/model-selection-policy":        true,
	"team/member":                            true,
	"team/message/delivered":                 true,
	"team/message/queued":                    true,
	"team/mode":                              true,
	"team/task":                              true,
	"todo/write":                             true,
	"tool-workflow/agent-end":                true,
	"tool-workflow/agent-start":              true,
	"tool-workflow/run-end":                  true,
	"tool-workflow/run-start":                true,
	"web/deepseek-search-llm-request":        true,
	"working-directory/change":               true,
	"workspace-root/change":                  true,
	"workspace/changes":                      true,
}

// Message sources that start a turn. Every other user/message source is
// context the agent adds on its own (time, reminders, instructions).
var (
	humanSources = map[string]bool{
		"user":  true, // typed in the terminal, the web client, ACP or headless
		"retry": true, // the user asked to run the last prompt again
		"im":    true, // a message sent from a chat app
	}
	automationSources = map[string]bool{
		"schedule":            true,
		"webhook":             true,
		"goal":                true,
		"subagent-settled":    true,
		"agent-message":       true,
		"team-message":        true,
		"session-auto-resume": true,
	}
)

// IsPrompt reports whether a user/message source kind starts a turn, as
// opposed to context dsh adds on its own.
func IsPrompt(kind string) bool { return humanSources[kind] || automationSources[kind] }

var toolKinds = map[string]string{
	"read":               model.ToolRead,
	"read_image":         model.ToolRead,
	"grep":               model.ToolSearch,
	"glob":               model.ToolSearch,
	"edit":               model.ToolEdit,
	"write":              model.ToolEdit,
	"apply_patch":        model.ToolEdit,
	"str_replace_editor": model.ToolEdit,
	"bash":               model.ToolExec,
	"pwsh":               model.ToolExec,
	"web_fetch":          model.ToolWeb,
	"web_search":         model.ToolWeb,
	"subagent":           model.ToolAgent,
	"subagent_fork":      model.ToolAgent,
	"send_message":       model.ToolAgent,
	"wait_agent":         model.ToolAgent,
	"list_agents":        model.ToolAgent,
	"workflow":           model.ToolAgent,
	"list_mcp_resources": model.ToolMCP,
	"read_mcp_resource":  model.ToolMCP,
}

func toolKind(name string) string {
	if strings.HasPrefix(name, "mcp__") {
		return model.ToolMCP
	}
	if k, ok := toolKinds[name]; ok {
		return k
	}
	return model.ToolOther
}

// classifyError maps a dsh LLM failure to an error type. code is dsh's
// provider-neutral failure code; HTTP_<n> codes carry the status.
func classifyError(code string, status int) string {
	if status == 0 {
		if n, ok := strings.CutPrefix(code, "HTTP_"); ok {
			status, _ = strconv.Atoi(n)
		}
	}
	switch {
	case status == 429 || code == "RATE_LIMIT" || code == "QUOTA" || code == "ACCOUNT_QUOTA":
		return model.ErrRateLimit
	case status >= 500 || code == "SERVER":
		return model.ErrServerError
	case status == 401 || status == 403 || code == "AUTH" || code == "ACCOUNT_TOKEN_INVALID" ||
		code == "INVALID_CREDENTIAL" || code == "MISSING_CREDENTIAL" || code == "ACCOUNT_SIGN_IN_REQUIRED":
		return model.ErrAuth
	}
	return model.ErrOther
}

// ---- event data

type failure struct {
	Message string `json:"message"`
	Code    string `json:"code"`
	Status  int    `json:"status"`
}

type usage struct {
	InputTokens      int64 `json:"inputTokens"`
	OutputTokens     int64 `json:"outputTokens"`
	CacheReadTokens  int64 `json:"cacheReadTokens"`
	CacheWriteTokens int64 `json:"cacheWriteTokens"`
	ReasoningTokens  int64 `json:"reasoningTokens"`
}

// streamRec is one record of an assistant stream: a raw chunk or a packed
// run of deltas whose member i arrived at time0 + dt[0] + ... + dt[i-1].
// Fragments stay raw JSON, since only their emptiness matters here.
type streamRec struct {
	Type  string            `json:"type"`
	Time  int64             `json:"time"`
	Time0 int64             `json:"time0"`
	DT    []int64           `json:"dt"`
	Texts []json.RawMessage `json:"texts"`
	Args  []json.RawMessage `json:"args"`
	Name  *string           `json:"name"`
	Chunk *struct {
		Type           string          `json:"type"`
		Text           json.RawMessage `json:"text"`
		ArgumentsDelta json.RawMessage `json:"argumentsDelta"`
		Name           *string         `json:"name"`
		Reason         *struct {
			Kind    string   `json:"kind"`
			Failure *failure `json:"failure"`
		} `json:"reason"`
	} `json:"chunk"`
}

// timing is what an assistant stream tells about one model request.
type timing struct {
	firstToken     int64 // first text, reasoning or tool-call token
	firstReasoning int64
	lastReasoning  int64
	firstOther     int64 // first text or tool-call token
	finish         int64 // the finish chunk
	finishKind     string
	failure        *failure
}

func nonEmpty(raw json.RawMessage) bool {
	return len(raw) > 0 && string(raw) != `""` && string(raw) != "null"
}

// readStream applies dsh's own first-token rule: a non-empty text or
// reasoning delta, or a tool-call delta with arguments or a name.
func readStream(recs []streamRec) timing {
	var t timing
	token := func(ts int64, reasoning bool) {
		if t.firstToken == 0 {
			t.firstToken = ts
		}
		if reasoning {
			if t.firstReasoning == 0 {
				t.firstReasoning = ts
			}
			t.lastReasoning = ts
		} else if t.firstOther == 0 {
			t.firstOther = ts
		}
	}
	for _, r := range recs {
		switch r.Type {
		case "chunk":
			c := r.Chunk
			if c == nil {
				continue
			}
			switch c.Type {
			case "text-delta":
				if nonEmpty(c.Text) {
					token(r.Time, false)
				}
			case "reasoning-delta":
				if nonEmpty(c.Text) {
					token(r.Time, true)
				}
			case "tool-call-delta":
				if nonEmpty(c.ArgumentsDelta) || c.Name != nil {
					token(r.Time, false)
				}
			case "finish":
				t.finish = r.Time
				if c.Reason != nil {
					t.finishKind = c.Reason.Kind
					t.failure = c.Reason.Failure
				}
			}
		case "text-chunks", "reasoning-chunks", "tool-call-chunks":
			members := r.Texts
			if r.Type == "tool-call-chunks" {
				members = r.Args
			}
			reasoning := r.Type == "reasoning-chunks"
			ts := r.Time0
			if r.Type == "tool-call-chunks" && r.Name != nil {
				token(ts, false)
			}
			for i, m := range members {
				if i > 0 && i-1 < len(r.DT) {
					ts += r.DT[i-1]
				}
				if nonEmpty(m) {
					token(ts, reasoning)
				}
			}
		}
	}
	return t
}

type messageData struct {
	Turn    int64 `json:"turn"`
	Step    int64 `json:"step"`
	Message struct {
		ID     string `json:"id"`
		Source struct {
			Kind  string `json:"kind"`
			Model string `json:"model"`
		} `json:"source"`
	} `json:"message"`
	Usage       *usage      `json:"usage"`
	Stream      []streamRec `json:"stream"`
	Interrupted bool        `json:"interrupted"`
}

type userData struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Source struct {
		Kind string `json:"kind"`
	} `json:"source"`
}

// ---- parser state

type turnState struct {
	n         int64
	rec       model.Turn
	gotPrompt bool
	steps     int
	closed    bool
	lastTS    int64
}

type stepState struct {
	turn  *turnState
	n     int64
	mark  int64 // the latest time the next model call can have started
	fails int   // failed attempts so far, numbering error rows
	model string
	// tools is set once the step's response asked for tools and cleared by
	// the next model call, so an abort can tell where it struck.
	tools bool
}

type compaction struct {
	start   int64
	turn    *turnState
	manual  bool
	preCtx  int64
	reqSeen bool
}

type pendingEdit struct{ added, removed int }

type parser struct {
	since int64
	raw   string // the session's own id
	sub   bool
	sess  model.Session

	anyNew  bool
	lastTS  int64
	unknown map[string]int

	model, effort string
	preset        string
	plan          bool
	subTitle      string

	turns    []*turnState
	turnByN  map[int64]*turnState
	cur      *turnState
	step     *stepState
	lastStep *stepState

	reqs     []*model.Request
	reqIDs   map[string]bool
	tools    map[string]*model.ToolCall
	toolList []*model.ToolCall
	open     map[string]bool
	edits    map[string]pendingEdit
	events   []*model.SessionEvent

	// lastContext is the context size of the latest request, or 0 when a
	// compaction has changed it since.
	lastContext int64
	compactions map[string]*compaction
}

// Parse implements model.StreamAdapter. A compressed log is read whole, frame
// by frame; records carry the offset of the frame their row came from.
func (a *Adapter) Parse(ctx context.Context, f model.SourceFile, r io.Reader, since int64, emit func(model.Record)) (model.ParseResult, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return model.ParseResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return model.ParseResult{}, err
	}
	p := &parser{
		since:       since,
		unknown:     map[string]int{},
		turnByN:     map[int64]*turnState{},
		reqIDs:      map[string]bool{},
		tools:       map[string]*model.ToolCall{},
		open:        map[string]bool{},
		edits:       map[string]pendingEdit{},
		compactions: map[string]*compaction{},
	}
	n := 0
	var cancelled error
	next, bad, h := walkLog(data, compressedPath(f.Path), func(h *Header, ev *Event, inherited bool, off int64) bool {
		if n++; n%4096 == 0 {
			if cancelled = ctx.Err(); cancelled != nil {
				return false
			}
		}
		if p.raw == "" {
			p.start(h, f.Path)
			if off >= since {
				p.anyNew = true
			}
		}
		if inherited {
			p.state(ev)
			return true
		}
		if off >= since {
			p.anyNew = true
		}
		p.event(ev, off)
		return true
	})
	if cancelled != nil {
		return model.ParseResult{}, cancelled
	}
	if h != nil && p.raw == "" {
		// A header with no events yet.
		p.start(h, f.Path)
		p.anyNew = since == 0
	}
	if bad > 0 {
		p.unknown["(unreadable zstd frame)"] += bad
	}
	if p.raw != "" {
		p.finish(emit)
	}
	return model.ParseResult{NextOffset: next, UnknownTypes: p.unknown}, nil
}

func (p *parser) start(h *Header, path string) {
	p.raw = h.ID
	p.sub = h.Origin == "subagent"
	p.sess = model.Session{
		ID:        model.AgentDsh + ":" + h.ID,
		Agent:     model.AgentDsh,
		Cwd:       h.Cwd,
		StartedAt: h.CreatedAt,
		LastAt:    h.CreatedAt,
		FilePath:  path,
	}
	if p.sub && h.ParentSession != "" {
		p.sess.ParentID = model.AgentDsh + ":" + h.ParentSession
	}
}

func (p *parser) origin(t *turnState) model.Origin {
	if p.sub {
		return model.OriginSubagent
	}
	if t != nil {
		return t.rec.Origin
	}
	return model.OriginHuman
}

// state follows the settings an inherited event carries into the session's
// own history: the model and effort in use, and the permission mode.
func (p *parser) state(ev *Event) {
	switch ev.Type {
	case "request/header":
		p.requestHeader(ev.Data)
	case "permission/preset":
		var d struct {
			Preset string `json:"preset"`
		}
		if json.Unmarshal(ev.Data, &d) == nil && d.Preset != "" {
			p.preset = d.Preset
		}
	case "plan/mode":
		var d struct {
			Active bool `json:"active"`
		}
		if json.Unmarshal(ev.Data, &d) == nil {
			p.plan = d.Active
		}
	case "session/title":
		p.title(ev.Data)
	}
}

// title keeps the latest title: dsh first writes one made from the first
// prompt's words, then the model's, and a rename writes another.
func (p *parser) title(data json.RawMessage) {
	var d struct {
		Title string `json:"title"`
	}
	if json.Unmarshal(data, &d) == nil && strings.TrimSpace(d.Title) != "" {
		p.sess.Title = strings.TrimSpace(d.Title)
	}
}

func (p *parser) requestHeader(data json.RawMessage) {
	var d struct {
		Header struct {
			Config struct {
				Model           string `json:"model"`
				ReasoningEffort string `json:"reasoningEffort"`
			} `json:"config"`
		} `json:"header"`
	}
	if json.Unmarshal(data, &d) != nil {
		return
	}
	if m := d.Header.Config.Model; m != "" {
		p.model = m
	}
	p.effort = d.Header.Config.ReasoningEffort
}

func (p *parser) event(ev *Event, off int64) {
	ts := ev.Time
	if ts > p.lastTS {
		p.lastTS = ts
	}
	if p.cur != nil && ev.Type != "turn/start" && ts > p.cur.lastTS {
		p.cur.lastTS = ts
	}
	switch ev.Type {
	case "turn/start":
		var d struct {
			Turn int64 `json:"turn"`
		}
		if json.Unmarshal(ev.Data, &d) == nil {
			p.turnStart(d.Turn, ts, off)
		}
	case "turn/end":
		p.turnEnd(ev.Data, ts, off)
	case "step/start":
		var d struct {
			Turn int64 `json:"turn"`
			Step int64 `json:"step"`
		}
		if json.Unmarshal(ev.Data, &d) == nil {
			t := p.turnByN[d.Turn]
			if t == nil {
				t = p.cur
			}
			if t != nil {
				t.steps++
			}
			p.step = &stepState{turn: t, n: d.Step, mark: ts}
			p.lastStep = p.step
		}
	case "step/end":
		p.step = nil
	case "user/message":
		p.userMessage(ev.Data, ts, off)
	case "system/message", "developer/message", "request/context", "llm/retry-started":
		p.markStep(ts)
	case "request/header":
		p.requestHeader(ev.Data)
		p.markStep(ts)
	case "assistant/message":
		p.assistantMessage(ev.Data, ts, off)
	case "assistant/attempt":
		p.assistantAttempt(ev.Data, ts, off)
	case "tool/call":
		var d struct {
			CallID    string `json:"callId"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		}
		if json.Unmarshal(ev.Data, &d) == nil {
			p.toolCall(d.CallID, d.Name, json.RawMessage(d.Arguments), ts, off)
		}
	case "tool/result":
		var d struct {
			Message struct {
				ToolCallID string `json:"toolCallId"`
				Source     struct {
					CallID string `json:"callId"`
				} `json:"source"`
				IsError bool              `json:"isError"`
				Content []json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(ev.Data, &d) == nil {
			id := d.Message.ToolCallID
			if id == "" {
				id = d.Message.Source.CallID
			}
			p.toolResult(id, d.Message.IsError, d.Message.Content, ts, off)
		}
	case "tool/ptc-dispatch-start", "tool/ptc-dispatch":
		// A tool called from inside code run by run_code.
		var d struct {
			SubCallID string            `json:"subCallId"`
			Name      string            `json:"name"`
			Arguments json.RawMessage   `json:"arguments"`
			IsError   bool              `json:"isError"`
			Content   []json.RawMessage `json:"content"`
		}
		if json.Unmarshal(ev.Data, &d) != nil || d.SubCallID == "" {
			return
		}
		if p.tools[d.SubCallID] == nil {
			p.toolCall(d.SubCallID, d.Name, argsJSON(d.Arguments), ts, off)
		}
		if ev.Type == "tool/ptc-dispatch" {
			p.toolResult(d.SubCallID, d.IsError, d.Content, ts, off)
		}
	case "session/title":
		p.title(ev.Data)
	case "subagent/descriptor":
		var d struct {
			Label string `json:"label"`
		}
		if json.Unmarshal(ev.Data, &d) == nil {
			p.subTitle = strings.TrimSpace(d.Label)
		}
	case "compaction/start":
		p.compactionStart(ev.Data, ts)
	case "compaction/summary":
		p.compactionSummary(ev.Data, ts, off)
	case "compaction/end":
		p.compactionEnd(ev.Data, ts, off)
	case "permission/preset":
		var d struct {
			Preset string `json:"preset"`
		}
		if json.Unmarshal(ev.Data, &d) == nil && d.Preset != "" && d.Preset != p.preset {
			// The first preset is the session's starting mode, not a change.
			if p.preset != "" && !p.plan {
				p.modeEvent(d.Preset, ts, off)
			}
			p.preset = d.Preset
		}
	case "plan/mode":
		var d struct {
			Active bool `json:"active"`
		}
		if json.Unmarshal(ev.Data, &d) == nil && d.Active != p.plan {
			p.plan = d.Active
			mode := "plan"
			if !d.Active {
				mode = p.preset
				if mode == "" {
					mode = "default"
				}
			}
			p.modeEvent(mode, ts, off)
		}
	default:
		if !ignoredTypes[ev.Type] {
			p.unknown[ev.Type]++
		}
	}
}

// argsJSON turns structured tool arguments into a JSON object; arguments
// given as a JSON string are unwrapped.
func argsJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) > 0 && raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return json.RawMessage(s)
		}
	}
	return raw
}

func (p *parser) markStep(ts int64) {
	if p.step != nil && ts > p.step.mark {
		p.step.mark = ts
	}
}

func (p *parser) turnStart(n, ts, off int64) {
	if p.cur != nil && !p.cur.closed {
		p.closeOpenTurn(p.cur)
	}
	t := &turnState{
		n: n,
		rec: model.Turn{
			ID:        fmt.Sprintf("ds:t:%s:%d", p.raw, n),
			SessionID: p.sess.ID,
			Agent:     model.AgentDsh,
			StartedAt: ts,
			Origin:    model.OriginAutomation,
			Ended:     model.TurnOpen,
			SrcOff:    off,
		},
	}
	if p.sub {
		t.rec.Origin = model.OriginSubagent
	}
	p.turns = append(p.turns, t)
	p.turnByN[n] = t
	p.cur = t
	p.step = nil
}

// closeOpenTurn ends a turn whose turn/end never came before the next turn
// started, as when dsh was killed mid-turn and the session resumed: it was
// interrupted at its last event.
func (p *parser) closeOpenTurn(t *turnState) {
	t.closed = true
	t.rec.Ended = model.TurnInterrupted
	if t.lastTS >= t.rec.StartedAt {
		d := t.lastTS - t.rec.StartedAt
		t.rec.DurationMS = &d
	}
}

func (p *parser) turnEnd(data json.RawMessage, ts, off int64) {
	var d struct {
		Turn   int64 `json:"turn"`
		Reason struct {
			Kind string `json:"kind"`
		} `json:"reason"`
	}
	if json.Unmarshal(data, &d) != nil {
		return
	}
	t := p.turnByN[d.Turn]
	if t == nil || t.closed {
		// A closer for a turn of the history a fork inherited.
		return
	}
	t.closed = true
	t.rec.Ended = model.TurnCompleted
	switch d.Reason.Kind {
	case "aborted", "error", "interrupted":
		t.rec.Ended = model.TurnInterrupted
	}
	if ts >= t.rec.StartedAt {
		dur := ts - t.rec.StartedAt
		t.rec.DurationMS = &dur
	}
	t.rec.SrcOff = off
	if d.Reason.Kind == "aborted" || d.Reason.Kind == "interrupted" {
		// dsh records a result for every call it cancels before the turn
		// ends, so the step says whether tools were running.
		duringTool := len(p.open) > 0 || (p.lastStep != nil && p.lastStep.turn == t && p.lastStep.tools)
		data, _ := json.Marshal(map[string]bool{"during_tool": duringTool})
		p.addEvent(model.EventInterrupt, fmt.Sprintf("interrupt:%d", d.Turn), data, ts, off)
	}
	// Calls left without a result end with the turn.
	clear(p.open)
	if p.cur == t {
		p.cur = nil
	}
	p.step = nil
}

func (p *parser) userMessage(data json.RawMessage, ts, off int64) {
	p.markStep(ts)
	t := p.cur
	if t == nil || t.closed {
		return
	}
	var d userData
	if json.Unmarshal(data, &d) != nil {
		return
	}
	kind := d.Source.Kind
	if kind == "skill-invocation" {
		t.rec.PromptFlags |= model.PromptIsCommand
		t.rec.SrcOff = off
		return
	}
	human, auto := humanSources[kind], automationSources[kind]
	if t.gotPrompt || (!human && !auto) {
		return
	}
	t.gotPrompt = true
	if !p.sub {
		if human {
			t.rec.Origin = model.OriginHuman
		} else {
			t.rec.Origin = model.OriginAutomation
		}
	}
	var texts []string
	hasImage := false
	for _, b := range d.Content {
		switch b.Type {
		case "text":
			if b.Text != "" {
				texts = append(texts, b.Text)
			}
		case "image":
			hasImage = true
		}
	}
	text := strings.Join(texts, "\n")
	t.rec.PromptChars = utf8.RuneCountInString(text)
	t.rec.PromptFlags |= promptFlags(text, hasImage)
	t.rec.SrcOff = off
}

func (p *parser) stepFor(turn, step int64) *stepState {
	if s := p.step; s != nil && s.n == step && (s.turn == nil || s.turn.n == turn) {
		return s
	}
	// An event outside its step/start bracket: make a step for it.
	s := &stepState{turn: p.turnByN[turn], n: step}
	p.step, p.lastStep = s, s
	return s
}

func (p *parser) assistantMessage(data json.RawMessage, ts, off int64) {
	var d messageData
	if json.Unmarshal(data, &d) != nil {
		return
	}
	st := p.stepFor(d.Turn, d.Step)
	started := st.mark
	st.mark = ts
	st.tools = false
	m := d.Message.Source.Model
	if m == "" {
		m = p.model
	}
	if m != "" {
		st.model = m
	}
	if d.Usage == nil {
		// Cancelled mid-stream before the provider reported usage.
		return
	}
	id := "ds:r:" + d.Message.ID
	if d.Message.ID == "" {
		id = fmt.Sprintf("ds:r:%s:%d.%d", p.raw, d.Turn, d.Step)
	}
	if p.reqIDs[id] {
		return
	}
	p.reqIDs[id] = true
	tm := readStream(d.Stream)
	end := tm.finish
	if end == 0 {
		end = ts
	}
	u := d.Usage
	r := &model.Request{
		ID:               id,
		SessionID:        p.sess.ID,
		Agent:            model.AgentDsh,
		TS:               end,
		Model:            m,
		Effort:           p.effort,
		Origin:           p.origin(st.turn),
		Kind:             model.KindMessage,
		InputTokens:      u.InputTokens,
		OutputTokens:     u.OutputTokens,
		CacheReadTokens:  u.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens,
		ReasoningTokens:  min(u.ReasoningTokens, u.OutputTokens),
		SrcOff:           off,
	}
	if st.turn != nil {
		r.TurnID = st.turn.rec.ID
		st.turn.rec.Model = m
		st.turn.rec.SrcOff = off
	}
	if started > 0 && end >= started {
		r.StartedAt = started
		dur := end - started
		r.DurationMS = &dur
		if tm.firstToken >= started {
			ttft := tm.firstToken - started
			r.TTFTMS = &ttft
			// Everything after the first token is generation, thinking
			// included; a short response is too noisy to time.
			if gen := end - tm.firstToken; gen > 0 && r.OutputTokens >= genMinTokens {
				gt := r.OutputTokens - 1
				r.GenTokens, r.GenMS = &gt, &gen
			}
		}
	}
	// Thinking runs from the first reasoning token to the first answer or
	// tool-call token, or to the end of a response that is all reasoning.
	if tm.firstReasoning > 0 {
		stop := tm.firstOther
		switch {
		case stop == 0:
			stop = end
		case stop < tm.firstReasoning:
			stop = tm.lastReasoning // reasoning after the answer began
		}
		if think := stop - tm.firstReasoning; think >= 0 {
			r.ThinkingMS = &think
		}
	}
	p.reqs = append(p.reqs, r)
	p.lastContext = u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
}

func (p *parser) assistantAttempt(data json.RawMessage, ts, off int64) {
	var d struct {
		Turn   int64       `json:"turn"`
		Step   int64       `json:"step"`
		Stream []streamRec `json:"stream"`
	}
	if json.Unmarshal(data, &d) != nil {
		return
	}
	st := p.stepFor(d.Turn, d.Step)
	started := st.mark
	st.mark = ts
	st.tools = false
	tm := readStream(d.Stream)
	if tm.finishKind != "error" {
		// An attempt the user cancelled is not an API error.
		return
	}
	k := st.fails
	st.fails++
	var code string
	var status int
	if tm.failure != nil {
		code, status = tm.failure.Code, tm.failure.Status
	}
	end := tm.finish
	if end == 0 {
		end = ts
	}
	r := &model.Request{
		ID:          fmt.Sprintf("ds:err:%s:%d.%d.%d", p.raw, d.Turn, d.Step, k),
		SessionID:   p.sess.ID,
		Agent:       model.AgentDsh,
		TS:          end,
		Model:       firstNonEmpty(st.model, p.model),
		Effort:      p.effort,
		Origin:      p.origin(st.turn),
		Kind:        model.KindMessage,
		ErrorType:   classifyError(code, status),
		ErrorStatus: status,
		SrcOff:      off,
	}
	if st.turn != nil {
		r.TurnID = st.turn.rec.ID
	}
	if started > 0 && end >= started {
		r.StartedAt = started
		dur := end - started
		r.DurationMS = &dur
	}
	p.reqs = append(p.reqs, r)
}

func (p *parser) toolCall(callID, name string, args json.RawMessage, ts, off int64) {
	if callID == "" || name == "" {
		return
	}
	if tc := p.tools[callID]; tc != nil {
		return
	}
	kind := toolKind(name)
	var m string
	if p.step != nil {
		m = p.step.model
	}
	var turn *turnState
	if p.step != nil && p.step.turn != nil {
		turn = p.step.turn
	} else {
		turn = p.cur
	}
	var inputHash string
	if len(args) > 0 {
		sum := sha256.Sum256(args)
		inputHash = hex.EncodeToString(sum[:])
	}
	cmd := execCommand(kind, args)
	tc := &model.ToolCall{
		ID:        "ds:tool:" + p.raw + ":" + callID,
		SessionID: p.sess.ID,
		TS:        ts,
		Name:      name,
		Kind:      kind,
		Model:     firstNonEmpty(m, p.model),
		Origin:    p.origin(turn),
		InputHash: inputHash,
		Verify:    verify(cmd),
		GitCommit: gitCommit(cmd),
		PRCreate:  prCreate(cmd),
		SrcOff:    off,
	}
	if turn != nil {
		tc.TurnID = turn.rec.ID
	}
	if added, removed, ok := editLines(name, args); ok {
		p.edits[callID] = pendingEdit{added, removed}
	}
	if kind == model.ToolEdit {
		tc.Exts = model.EditExts(args)
	}
	p.tools[callID] = tc
	p.toolList = append(p.toolList, tc)
	p.open[callID] = true
	if p.step != nil {
		p.step.tools = true
	}
}

func (p *parser) toolResult(callID string, isError bool, content []json.RawMessage, ts, off int64) {
	delete(p.open, callID)
	tc := p.tools[callID]
	if tc == nil || tc.OK != nil {
		return
	}
	ok := !isError
	tc.OK = &ok
	chars := 0
	for _, raw := range content {
		var b struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &b) == nil && b.Type == "text" {
			chars += utf8.RuneCountInString(b.Text)
		}
	}
	tc.ResultChars = chars
	if ts >= tc.TS {
		d := ts - tc.TS
		tc.DurationMS = &d
	}
	if ed, has := p.edits[callID]; has && ok && (ed.added > 0 || ed.removed > 0) {
		a, r := ed.added, ed.removed
		tc.LinesAdded, tc.LinesRemoved = &a, &r
	}
	tc.SrcOff = off
}

func (p *parser) compactionStart(data json.RawMessage, ts int64) {
	var d struct {
		CompactionID    string `json:"compactionId"`
		SourceCommandID string `json:"sourceCommandId"`
		Turn            *int64 `json:"turn"`
	}
	if json.Unmarshal(data, &d) != nil || d.CompactionID == "" {
		return
	}
	c := &compaction{start: ts, manual: d.SourceCommandID != "" || d.Turn == nil, preCtx: p.lastContext}
	if d.Turn != nil {
		c.turn = p.turnByN[*d.Turn]
	}
	p.compactions[d.CompactionID] = c
}

func (p *parser) compactionSummary(data json.RawMessage, ts, off int64) {
	var d struct {
		CompactionID string `json:"compactionId"`
		Model        string `json:"model"`
		Usage        *usage `json:"usage"`
	}
	if json.Unmarshal(data, &d) != nil || d.CompactionID == "" || d.Usage == nil {
		return
	}
	c := p.compactions[d.CompactionID]
	if c == nil {
		c = &compaction{turn: p.cur, preCtx: p.lastContext}
		p.compactions[d.CompactionID] = c
	}
	if c.reqSeen {
		return
	}
	c.reqSeen = true
	u := d.Usage
	r := &model.Request{
		ID:               "ds:cmp:" + p.raw + ":" + d.CompactionID,
		SessionID:        p.sess.ID,
		Agent:            model.AgentDsh,
		TS:               ts,
		Model:            firstNonEmpty(d.Model, p.model),
		Effort:           p.effort,
		Origin:           p.origin(c.turn),
		Kind:             model.KindMessage,
		InputTokens:      u.InputTokens,
		OutputTokens:     u.OutputTokens,
		CacheReadTokens:  u.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens,
		ReasoningTokens:  min(u.ReasoningTokens, u.OutputTokens),
		SrcOff:           off,
	}
	if c.turn != nil {
		r.TurnID = c.turn.rec.ID
	} else if !p.sub {
		// A /compact between turns is the user's doing.
		r.Origin = model.OriginHuman
	}
	if c.start > 0 && ts >= c.start {
		r.StartedAt = c.start
		dur := ts - c.start
		r.DurationMS = &dur
	}
	p.reqs = append(p.reqs, r)
}

func (p *parser) compactionEnd(data json.RawMessage, ts, off int64) {
	var d struct {
		CompactionID string `json:"compactionId"`
		Error        string `json:"error"`
	}
	if json.Unmarshal(data, &d) != nil || d.CompactionID == "" || d.Error != "" {
		return
	}
	c := p.compactions[d.CompactionID]
	trigger, pre := "auto", p.lastContext
	if c != nil {
		pre = c.preCtx
		if c.manual {
			trigger = "manual"
		}
	}
	ev := map[string]any{"trigger": trigger}
	if pre > 0 {
		ev["pre_tokens"] = pre
	}
	// The context is smaller now, by an amount no record states: a second
	// compaction before the next request (dsh retries one that left the
	// context above its threshold) has no known size to report.
	p.lastContext = 0
	b, _ := json.Marshal(ev)
	p.addEvent(model.EventCompaction, "compaction:"+d.CompactionID, b, ts, off)
}

func (p *parser) modeEvent(mode string, ts, off int64) {
	b, _ := json.Marshal(map[string]string{"mode": mode})
	p.addEvent(model.EventModeChange, fmt.Sprintf("mode:%d", len(p.events)), b, ts, off)
}

func (p *parser) addEvent(kind, key string, data []byte, ts, off int64) {
	p.events = append(p.events, &model.SessionEvent{
		ID:        "ds:ev:" + p.raw + ":" + key,
		SessionID: p.sess.ID,
		TS:        ts,
		Kind:      kind,
		Data:      string(data),
		SrcOff:    off,
	})
}

func (p *parser) finish(emit func(model.Record)) {
	if p.sub && p.subTitle != "" {
		p.sess.Title = p.subTitle
	}
	if p.lastTS > p.sess.LastAt {
		p.sess.LastAt = p.lastTS
	}
	if p.sess.StartedAt == 0 {
		p.sess.StartedAt = p.firstTS()
	}
	// A turn that never took input (rejected, or cancelled before it
	// started) is not one.
	var turns []*turnState
	for _, t := range p.turns {
		if t.gotPrompt || t.steps > 0 {
			turns = append(turns, t)
		}
	}
	// dsh writes a session's log as soon as it opens; one left before any
	// prompt holds no work.
	if len(turns) == 0 && len(p.reqs) == 0 && len(p.toolList) == 0 {
		return
	}
	if p.sess.StartedAt == 0 || !p.anyNew {
		return
	}
	emit(p.sess)
	for _, t := range turns {
		if t.rec.SrcOff >= p.since && t.rec.StartedAt > 0 {
			emit(t.rec)
		}
	}
	for _, r := range p.reqs {
		if r.SrcOff >= p.since && r.TS > 0 {
			emit(*r)
		}
	}
	for _, tc := range p.toolList {
		if tc.SrcOff >= p.since && tc.TS > 0 {
			emit(*tc)
		}
	}
	for _, ev := range p.events {
		if ev.SrcOff >= p.since && ev.TS > 0 {
			emit(*ev)
		}
	}
}

func (p *parser) firstTS() int64 {
	for _, t := range p.turns {
		if t.rec.StartedAt > 0 {
			return t.rec.StartedAt
		}
	}
	return p.lastTS
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
