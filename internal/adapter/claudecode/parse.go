package claudecode

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/710leo/tokendot/internal/model"
)

const interruptMarker = "[Request interrupted by user"

// ignoredTypes are record types Claude Code writes that carry nothing
// TokenDot needs. They are skipped without being counted as unknown.
var ignoredTypes = map[string]bool{
	"attachment": true, "last-prompt": true, "atis-latch": true, "mode": true,
	"file-history-snapshot": true, "file-history-delta": true,
	"queue-operation": true, "tools-used": true, "agent-name": true,
	"agent-setting": true, "pr-link": true, "relocated": true,
	"worktree-state": true, "frame-link": true, "continued-in": true,
	"artifact-autoreact-ledger": true, "artifact-comment-monitor": true,
}

var toolKinds = map[string]string{
	"Read": model.ToolRead, "Grep": model.ToolSearch, "Glob": model.ToolSearch,
	"Edit": model.ToolEdit, "Write": model.ToolEdit, "NotebookEdit": model.ToolEdit,
	"Bash": model.ToolExec, "WebFetch": model.ToolWeb, "WebSearch": model.ToolWeb,
	"Agent": model.ToolAgent, "Task": model.ToolAgent,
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

func errorType(e string) string {
	switch e {
	case "rate_limit":
		return model.ErrRateLimit
	case "server_error", "overloaded_error", "api_error":
		return model.ErrServerError
	case "authentication_failed", "authentication_error":
		return model.ErrAuth
	}
	return model.ErrOther
}

// Narrow views of the record types we handle. Unknown fields are skipped by
// encoding/json, and a field of an unexpected type is tolerated (see decode).

type userLine struct {
	UUID             string `json:"uuid"`
	IsMeta           bool   `json:"isMeta"`
	IsCompactSummary bool   `json:"isCompactSummary"`
	Origin           struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type userBlock struct {
	Type      string          `json:"type"`
	Text      json.RawMessage `json:"text"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   json.RawMessage `json:"is_error"`
	Content   json.RawMessage `json:"content"`
}

type assistantLine struct {
	UUID              string `json:"uuid"`
	RequestID         string `json:"requestId"`
	RequestRef        string `json:"requestRef"`
	Effort            string `json:"effort"`
	IsAPIErrorMessage bool   `json:"isApiErrorMessage"`
	Error             string `json:"error"`
	APIErrorStatus    int    `json:"apiErrorStatus"`
	RequestedModel    string `json:"requestedModel"`
	// ThinkingDurationMS is on the line of a thinking block: how long the
	// model thought before the line was written. It stays raw until number
	// reads it (see there).
	ThinkingDurationMS json.RawMessage `json:"thinkingDurationMs"`
	QuotaLimits        *struct {
		Status        string   `json:"status"`
		ResetsAt      *float64 `json:"resetsAt"`
		RateLimitType string   `json:"rateLimitType"`
	} `json:"quotaLimits"`
	Message struct {
		ID         string           `json:"id"`
		Model      string           `json:"model"`
		StopReason string           `json:"stop_reason"`
		Content    []assistantBlock `json:"content"`
		Usage      json.RawMessage  `json:"usage"`
	} `json:"message"`
}

type assistantBlock struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

type tokenCounts struct {
	InputTokens   int64 `json:"input_tokens"`
	OutputTokens  int64 `json:"output_tokens"`
	CacheRead     int64 `json:"cache_read_input_tokens"`
	CacheWrite    int64 `json:"cache_creation_input_tokens"`
	CacheCreation struct {
		Ephemeral1h int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

type usage struct {
	tokenCounts
	OutputDetails struct {
		Thinking int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
	Iterations []struct {
		Type  string `json:"type"`
		Model string `json:"model"`
		tokenCounts
	} `json:"iterations"`
}

type systemLine struct {
	Subtype         string `json:"subtype"`
	DurationMS      *int64 `json:"durationMs"`
	CompactMetadata struct {
		Trigger    string `json:"trigger"`
		PreTokens  int64  `json:"preTokens"`
		PostTokens int64  `json:"postTokens"`
	} `json:"compactMetadata"`
}

type apiRequestLine struct {
	ID          string `json:"id"`
	QuerySource string `json:"querySource"`
	// The request's messages: the first Keep of the request Base, which is
	// the previous one in the file, then the hashes in Tail (see bodyLog).
	Base      *string  `json:"base"`
	Keep      *int     `json:"keep"`
	Tail      []string `json:"tail"`
	ShapeHash string   `json:"shapeHash"`
	Cut       *struct {
		Messages []json.RawMessage `json:"messages"`
	} `json:"cut"`
}

type costStateLine struct {
	ModelUsage map[string]struct {
		InputTokens  int64   `json:"inputTokens"`
		OutputTokens int64   `json:"outputTokens"`
		CacheRead    int64   `json:"cacheReadInputTokens"`
		CacheWrite   int64   `json:"cacheCreationInputTokens"`
		CostUSD      float64 `json:"costUSD"`
	} `json:"modelUsage"`
}

// decode unmarshals a line into v. A value of the wrong type for one field
// only leaves that field zero, like a missing key; a syntax error rejects the
// whole line, matching the reference, which drops lines json.loads refuses.
func decode(b []byte, v any) bool {
	err := json.Unmarshal(b, v)
	var te *json.UnmarshalTypeError
	return err == nil || errors.As(err, &te)
}

// content is a message body, which Claude Code writes either as a plain
// string or as a list of blocks.
type content struct {
	isString bool
	str      string
	blocks   []userBlock
}

func parseContent(raw json.RawMessage) content {
	var c content
	if len(raw) == 0 {
		return c
	}
	switch raw[0] {
	case '"':
		c.isString = json.Unmarshal(raw, &c.str) == nil
	case '[':
		decode(raw, &c.blocks)
	}
	return c
}

// textLen counts characters (code points, as Python's len does) in a string
// body, or in the text blocks of a list body. Images and other blocks count 0.
func textLen(raw json.RawMessage) int { return parseContent(raw).textLen() }

func (c content) textLen() int {
	if c.isString {
		return utf8.RuneCountInString(c.str)
	}
	n := 0
	for _, b := range c.blocks {
		if b.Type == "text" {
			n += utf8.RuneCountInString(blockText(b))
		}
	}
	return n
}

func blockText(b userBlock) string {
	var s string
	if json.Unmarshal(b.Text, &s) != nil {
		return ""
	}
	return s
}

// interrupt reports whether the body is an interrupt marker, and whether the
// interruption happened while a tool was running.
func (c content) interrupt() (marker, duringTool bool) {
	if c.isString {
		if strings.HasPrefix(c.str, interruptMarker) {
			return true, strings.Contains(c.str, "for tool use")
		}
		return false, false
	}
	for _, b := range c.blocks {
		if b.Type != "text" {
			continue
		}
		if t := blockText(b); strings.HasPrefix(t, interruptMarker) {
			return true, strings.Contains(t, "for tool use")
		}
	}
	return false, false
}

func (c content) hasPromptBlock() bool {
	if c.isString {
		return true
	}
	for _, b := range c.blocks {
		if b.Type != "tool_result" {
			return true
		}
	}
	return false
}

// truthy mirrors Python truthiness for a JSON scalar, which is how the
// reference reads is_error.
func truthy(raw json.RawMessage) bool {
	switch string(raw) {
	case "", "null", "false", "0", `""`, "[]", "{}":
		return false
	}
	return true
}

func parseTS(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0, false
	}
	return t.Round(time.Millisecond).UnixMilli(), true
}

type request struct {
	rec      model.Request
	lastTS   int64
	ref      string
	advisors []model.Request
	// thinking sums thinkingDurationMs over the request's lines; hasThinking
	// says whether any line had it.
	thinking    float64
	hasThinking bool
	// firstToken is when the first token came, when the first line is a
	// thinking block with its duration: finish subtracts the start from it.
	firstToken *int64
}

func (r *request) addThinking(ms *float64) {
	if ms != nil {
		r.thinking += *ms
		r.hasThinking = true
	}
}

type turn struct {
	rec      model.Turn
	lastTS   int64
	requests int
}

type apiRequest struct {
	ts          int64
	hasTS       bool
	querySource string
	off         int64
}

type rateState struct {
	rl  model.RateLimit
	off int64
}

// parser holds the state rebuilt from the start of the file on every Parse.
// Every record remembers in SrcOff the last line that changed it, which is how
// Parse decides what to emit for a given since.
type parser struct {
	since     int64
	sub       bool
	sess      model.Session
	metaTitle string // subagent description from the .meta.json sidecar

	haveTS  bool
	lastTS  int64 // latest timestamp seen so far
	anyNew  bool  // a complete line at or after since exists
	unknown map[string]int

	reqs    map[string]*request
	reqList []*request
	errs    map[string]bool
	errList []*model.Request
	apiReqs map[string]apiRequest

	turns    []*turn
	cur      *turn // the open turn, always the last element of turns
	lastStop string

	tools    map[string]*model.ToolCall
	toolList []*model.ToolCall

	// rate holds the latest limit rejection per window.
	rate map[string]*rateState

	events  []*model.SessionEvent
	mode    string
	costs   []*model.ReportedCost
	costSeq int
	// Events and costs written before the first timestamp get that timestamp
	// once it shows up; until then their TS is unknown.
	pendingEvents []*model.SessionEvent
	pendingCosts  []*model.ReportedCost

	// body rebuilds the size of each request body.
	body *bodyLog
}

// Parse implements model.Adapter.
func (a *Adapter) Parse(ctx context.Context, f model.SourceFile, r io.Reader, since int64, emit func(model.Record)) (model.ParseResult, error) {
	id, parentID, sub := identify(f.Path)
	p := &parser{
		since: since,
		sub:   sub,
		sess: model.Session{
			ID: id, Agent: model.AgentClaudeCode, ParentID: parentID, FilePath: f.Path,
		},
		unknown: map[string]int{},
		reqs:    map[string]*request{},
		errs:    map[string]bool{},
		apiReqs: map[string]apiRequest{},
		tools:   map[string]*model.ToolCall{},
		rate:    map[string]*rateState{},
		body:    newBodyLog(),
	}
	if sub {
		p.metaTitle = subagentTitle(f.Path)
	}

	br := bufio.NewReaderSize(r, 1<<20)
	var off int64
	var long []byte
	for n := 0; ; n++ {
		if n%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return model.ParseResult{}, err
			}
		}
		line, err := br.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			// ReadSlice's buffer is reused, so a long line is assembled in
			// our own buffer, which is kept for the next long line.
			long = append(long[:0], line...)
			for err == bufio.ErrBufferFull {
				line, err = br.ReadSlice('\n')
				long = append(long, line...)
			}
			line = long
		}
		if err == io.EOF {
			break // a final line without a newline is left for the next run
		}
		if err != nil {
			return model.ParseResult{}, err
		}
		if off >= since {
			p.anyNew = true
		}
		p.line(line[:len(line)-1], off)
		off += int64(len(line))
	}
	p.finish(emit)
	return model.ParseResult{NextOffset: off, UnknownTypes: p.unknown}, nil
}

func (p *parser) line(b []byte, off int64) {
	top, ok := scanTop(b)
	if !ok {
		return
	}
	switch top.Type {
	case "user":
		var u userLine
		if !decode(b, &u) {
			return
		}
		ts, hasTS := p.commit(top, off)
		p.user(&u, top.ToolUseResult, ts, hasTS, off)
		p.body.user(u.Message.Content)
	case "assistant":
		var a assistantLine
		if !decode(b, &a) {
			return
		}
		ts, hasTS := p.commit(top, off)
		p.assistant(&a, top.Entrypoint, ts, hasTS, off)
		// The blocks as written, which assistantLine does not keep.
		if msg, ok := field(b, "message"); ok {
			if blocks, ok := field(msg, "content"); ok {
				p.body.assistant(a.Message.ID, a.UUID, blocks)
			}
		}
	case "system":
		var s systemLine
		if !decode(b, &s) {
			return
		}
		ts, hasTS := p.commit(top, off)
		p.system(&s, ts, hasTS, off)
	case "api-request":
		var a apiRequestLine
		if !decode(b, &a) {
			return
		}
		ts, hasTS := p.commit(top, off)
		p.apiReqs[a.ID] = apiRequest{ts: ts, hasTS: hasTS, querySource: a.QuerySource, off: off}
		p.body.request(&a)
	case "api-request-shape":
		p.body.shape(b)
	case "api-request-blob":
		p.body.blob(b)
	case "ai-title":
		var t struct {
			AITitle string `json:"aiTitle"`
		}
		if !decode(b, &t) {
			return
		}
		p.commit(top, off)
		p.sess.Title = t.AITitle
	case "permission-mode":
		var m struct {
			PermissionMode string `json:"permissionMode"`
		}
		if !decode(b, &m) {
			return
		}
		ts, hasTS := p.commit(top, off)
		if m.PermissionMode != p.mode {
			p.mode = m.PermissionMode
			data, _ := json.Marshal(map[string]string{"mode": m.PermissionMode})
			p.addEvent(model.EventModeChange, data, ts, hasTS, off)
		}
	case "cost-state":
		var c costStateLine
		if !decode(b, &c) {
			return
		}
		p.commit(top, off)
		p.costState(&c, off)
	default:
		p.commit(top, off)
		if top.Type != "" && !ignoredTypes[top.Type] {
			p.unknown[top.Type]++
		}
	}
}

// commit applies the fields every accepted line contributes to the session.
// It runs only after a line has been accepted, so a rejected line leaves no
// trace, as in the reference.
func (p *parser) commit(top topFields, off int64) (int64, bool) {
	ts, ok := parseTS(top.Timestamp)
	if ok {
		if !p.haveTS {
			p.haveTS = true
			p.sess.StartedAt = ts
			for _, e := range p.pendingEvents {
				e.TS, e.SrcOff = ts, off
			}
			for _, c := range p.pendingCosts {
				c.TS, c.SrcOff = ts, off
			}
			p.pendingEvents, p.pendingCosts = nil, nil
		}
		p.lastTS = ts
		p.sess.LastAt = ts
	}
	if p.sess.Cwd == "" {
		p.sess.Cwd = top.Cwd
	}
	if p.sess.Client == "" {
		p.sess.Client = top.Entrypoint
	}
	if p.sess.CLIVersion == "" {
		p.sess.CLIVersion = top.Version
	}
	return ts, ok
}

func (p *parser) user(u *userLine, result []byte, ts int64, hasTS bool, off int64) {
	c := parseContent(u.Message.Content)
	// toolUseResult describes the record's tool result. Claude Code writes one
	// result per record; should a record hold several, it is not known which
	// one the toolUseResult belongs to, and it is left unread.
	results := 0
	for _, b := range c.blocks {
		if b.Type == "tool_result" {
			results++
		}
	}
	for _, b := range c.blocks {
		if b.Type != "tool_result" {
			continue
		}
		if tc := p.tools[b.ToolUseID]; tc != nil {
			ok := !truthy(b.IsError)
			tc.OK = &ok
			tc.ResultChars = textLen(b.Content)
			if hasTS && tc.TS > 0 {
				tc.DurationMS = ptr(max(ts-tc.TS, 0))
			}
			if results == 1 {
				added, removed, exts, commit, pr := readToolResult(result)
				tc.LinesAdded, tc.LinesRemoved = added, removed
				if exts != "" {
					tc.Exts = exts
				}
				// Only commands count as commits and PRs, as for the command
				// text in assistant.
				if tc.Kind == model.ToolExec {
					tc.GitCommit = tc.GitCommit || commit
					tc.PRCreate = tc.PRCreate || pr
				}
			}
			tc.SrcOff = off
		}
	}

	if marker, duringTool := c.interrupt(); marker {
		data, _ := json.Marshal(map[string]bool{"during_tool": duringTool})
		p.addEvent(model.EventInterrupt, data, ts, hasTS, off)
		if p.cur != nil {
			var d *int64
			if hasTS {
				d = ptr(ts - p.cur.rec.StartedAt)
			}
			p.close(model.TurnInterrupted, d, off)
		}
	} else if !u.IsMeta && !u.IsCompactSummary && c.hasPromptBlock() {
		human := u.Origin.Kind == "human"
		var start bool
		switch {
		case p.cur == nil:
			start = true
		case p.cur.requests == 0:
			// Nothing has run yet: a later prompt replaces a start that was
			// not a person typing (local commands, notifications).
			start = p.cur.rec.Origin != model.OriginHuman
			if start {
				p.turns = p.turns[:len(p.turns)-1]
				p.cur = nil
			}
		default:
			start = human && p.lastStop == "end_turn"
		}
		if start {
			if p.cur != nil {
				p.close(model.TurnCompleted, ptr(p.cur.lastTS-p.cur.rec.StartedAt), off)
			}
			origin := model.OriginAutomation
			switch {
			case p.sub:
				origin = model.OriginSubagent
			case human:
				origin = model.OriginHuman
			}
			p.cur = &turn{
				rec: model.Turn{
					ID: "cc:t:" + u.UUID, SessionID: p.sess.ID, Agent: model.AgentClaudeCode,
					StartedAt: ts, Origin: origin, Ended: model.TurnOpen, PromptChars: c.textLen(), PromptFlags: c.promptFlags(),
				},
				lastTS: ts,
			}
			p.turns = append(p.turns, p.cur)
			p.lastStop = ""
		}
	}
	p.touchTurn(ts, hasTS, off)
}

// touchTurn records that a user or assistant line belongs to the open turn.
// SrcOff moves even without a timestamp: the line may still change how the
// turn is finished at the end of the file.
func (p *parser) touchTurn(ts int64, hasTS bool, off int64) {
	if p.cur == nil {
		return
	}
	if hasTS {
		p.cur.lastTS = ts
	}
	p.cur.rec.SrcOff = off
}

func (p *parser) close(ended string, d *int64, off int64) {
	p.cur.rec.Ended = ended
	p.cur.rec.DurationMS = d
	p.cur.rec.SrcOff = off
	p.cur = nil
}

func (p *parser) curTurnID() string {
	if p.cur == nil {
		return ""
	}
	return p.cur.rec.ID
}

// origin says who started the work a request belongs to; the cases are
// checked in order.
func (p *parser) origin(a *assistantLine, entrypoint string) model.Origin {
	switch {
	case p.sub:
		return model.OriginSubagent
	case p.apiReqs[a.RequestRef].querySource == "sdk" || entrypoint == "sdk-cli":
		return model.OriginAutomation
	case p.cur != nil:
		return p.cur.rec.Origin
	case entrypoint == "cli":
		return model.OriginHuman
	}
	return model.OriginAutomation
}

func (p *parser) assistant(a *assistantLine, entrypoint string, ts int64, hasTS bool, off int64) {
	p.touchTurn(ts, hasTS, off)
	m := &a.Message
	if a.IsAPIErrorMessage {
		// Taken before the duplicate check, so the last copy of a line wins
		// as in the reference.
		if q := a.QuotaLimits; q != nil && q.Status == "rejected" && q.ResetsAt != nil && hasTS {
			if w, ok := limitWindows[q.RateLimitType]; ok {
				p.rate[q.RateLimitType] = &rateState{off: off, rl: model.RateLimit{
					Agent: model.AgentClaudeCode, Name: q.RateLimitType, TS: ts, UsedPercent: 100,
					WindowMinutes: w, ResetsAt: int64(*q.ResetsAt * 1000),
				}}
			}
		}
		id := "cc:err:" + a.UUID
		if a.UUID == "" {
			id = "cc:err:@" + strconv.FormatInt(off, 10)
		}
		if p.errs[id] {
			return
		}
		p.errs[id] = true
		mdl := a.RequestedModel
		if mdl == "" {
			mdl = "unknown"
		}
		p.errList = append(p.errList, &model.Request{
			ID: id, SessionID: p.sess.ID, TurnID: p.curTurnID(), Agent: model.AgentClaudeCode,
			TS: ts, Model: mdl, Origin: p.origin(a, entrypoint), Kind: model.KindMessage,
			ErrorType: errorType(a.Error), ErrorStatus: a.APIErrorStatus, SrcOff: off,
		})
		return
	}
	if m.StopReason != "" {
		p.lastStop = m.StopReason
	}

	origin := p.origin(a, entrypoint)
	for _, b := range m.Content {
		if b.Type != "tool_use" || p.tools[b.ID] != nil {
			continue
		}
		sum := sha256.Sum256(b.Input)
		kind := toolKind(b.Name)
		cmd := execCommand(kind, b.Input)
		tc := &model.ToolCall{
			ID: "cc:tool:" + b.ID, SessionID: p.sess.ID, TurnID: p.curTurnID(), TS: ts,
			Name: b.Name, Kind: kind, Model: m.Model, Origin: origin,
			InputHash: hex.EncodeToString(sum[:16]), Verify: verify(cmd),
			GitCommit: gitCommit(cmd), PRCreate: prCreate(cmd), SrcOff: off,
		}
		if kind == model.ToolEdit {
			tc.Exts = model.EditExts(b.Input)
		}
		p.tools[b.ID] = tc
		p.toolList = append(p.toolList, tc)
	}

	if m.Model == "<synthetic>" || !hasUsage(m.Usage) {
		return
	}
	id := "cc:" + m.ID
	if a.RequestID != "" {
		id += ":" + a.RequestID
	}
	// A response split over several lines repeats the same usage on each;
	// the first line counts, the last one ends the request.
	if r := p.reqs[id]; r != nil {
		if hasTS {
			r.lastTS = ts
		}
		r.addThinking(number(a.ThinkingDurationMS))
		r.rec.SrcOff = off
		return
	}
	var u usage
	decode(m.Usage, &u)
	r := &request{
		rec: model.Request{
			ID: id, SessionID: p.sess.ID, TurnID: p.curTurnID(), Agent: model.AgentClaudeCode,
			TS: ts, Model: m.Model, Effort: a.Effort, Origin: origin, Kind: model.KindMessage,
			InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
			CacheReadTokens: u.CacheRead, CacheWriteTokens: u.CacheWrite,
			CacheWrite1hTokens: u.CacheCreation.Ephemeral1h, ReasoningTokens: u.OutputDetails.Thinking,
			SrcOff: off,
		},
		lastTS: ts,
		ref:    a.RequestRef,
	}
	thinking := number(a.ThinkingDurationMS)
	r.addThinking(thinking)
	// A line is written once its content block is complete. When the first
	// one is thinking, its time less the thinking time is when the first
	// token came; any other first block was generated before it was written,
	// and that time cannot be taken out.
	if hasTS && thinking != nil && hasBlock(m.Content, "thinking") {
		r.firstToken = ptr(ts - roundMS(*thinking))
	}
	for i, it := range u.Iterations {
		switch it.Type {
		case "message", "":
			// "message" repeats the top-level usage.
		case "advisor_message":
			mdl := it.Model
			if mdl == "" {
				mdl = "unknown"
			}
			r.advisors = append(r.advisors, model.Request{
				ID: id + ":adv" + strconv.Itoa(i), SessionID: p.sess.ID, TurnID: r.rec.TurnID,
				Agent: model.AgentClaudeCode, TS: ts, Model: mdl, Origin: origin, Kind: model.KindAdvisor,
				InputTokens: it.InputTokens, OutputTokens: it.OutputTokens,
				CacheReadTokens: it.CacheRead, CacheWriteTokens: it.CacheWrite,
				CacheWrite1hTokens: it.CacheCreation.Ephemeral1h, SrcOff: off,
			})
		default:
			p.unknown["iteration:"+it.Type]++
		}
	}
	p.reqs[id] = r
	p.reqList = append(p.reqList, r)
	if p.cur != nil {
		p.cur.requests++
		if p.cur.requests == 1 {
			p.cur.rec.Model = m.Model
		}
	}
}

// genMinTokens is the least output a request must have for its generation
// to be timed.
const genMinTokens = 200

func hasBlock(blocks []assistantBlock, typ string) bool {
	for _, b := range blocks {
		if b.Type == typ {
			return true
		}
	}
	return false
}

// hasUsage mirrors the reference's `if not usage`: absent, null and an empty
// object all mean the line is not a request.
func hasUsage(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && raw[0] == '{' && string(raw) != "{}"
}

func (p *parser) system(s *systemLine, ts int64, hasTS bool, off int64) {
	switch s.Subtype {
	case "compact_boundary":
		data, _ := json.Marshal(struct {
			Trigger    string `json:"trigger"`
			PreTokens  int64  `json:"pre_tokens"`
			PostTokens int64  `json:"post_tokens"`
		}{s.CompactMetadata.Trigger, s.CompactMetadata.PreTokens, s.CompactMetadata.PostTokens})
		p.addEvent(model.EventCompaction, data, ts, hasTS, off)
	case "turn_duration":
		if p.cur != nil {
			p.close(model.TurnCompleted, s.DurationMS, off)
		}
	}
}

// addEvent records a session event. Lines without their own timestamp
// (permission-mode) take the latest one seen before them.
func (p *parser) addEvent(kind string, data []byte, ts int64, hasTS bool, off int64) {
	if !hasTS {
		ts = p.lastTS
	}
	// Events have no natural key (permission-mode lines carry no uuid), so the
	// ID is the event's position in the file, which is stable because session
	// files are append-only.
	e := &model.SessionEvent{
		ID:        "cc:ev:" + strings.TrimPrefix(p.sess.ID, model.AgentClaudeCode+":") + ":" + strconv.Itoa(len(p.events)),
		SessionID: p.sess.ID, TS: ts, Kind: kind, Data: string(data), SrcOff: off,
	}
	p.events = append(p.events, e)
	if !p.haveTS {
		p.pendingEvents = append(p.pendingEvents, e)
	}
}

func (p *parser) costState(c *costStateLine, off int64) {
	models := make([]string, 0, len(c.ModelUsage))
	for m := range c.ModelUsage {
		models = append(models, m)
	}
	sort.Strings(models)
	for _, m := range models {
		mu := c.ModelUsage[m]
		rc := &model.ReportedCost{
			SessionID: p.sess.ID, Seq: p.costSeq, TS: p.lastTS, Model: m,
			InputTokens: mu.InputTokens, OutputTokens: mu.OutputTokens,
			CacheReadTokens: mu.CacheRead, CacheWriteTokens: mu.CacheWrite,
			CostUSD: mu.CostUSD, SrcOff: off,
		}
		p.costs = append(p.costs, rc)
		if !p.haveTS {
			p.pendingCosts = append(p.pendingCosts, rc)
		}
	}
	p.costSeq++
}

// finish settles what can only be known at the end of the file and emits the
// records changed at or after since.
func (p *parser) finish(emit func(model.Record)) {
	// A subagent file is one finished turn; elsewhere the turn is finished
	// when the agent's last message ended its turn.
	if c := p.cur; c != nil && c.requests > 0 && (p.sub || p.lastStop == "end_turn") {
		c.rec.Ended = model.TurnCompleted
		c.rec.DurationMS = ptr(c.lastTS - c.rec.StartedAt)
	}
	// Durations are resolved here, not when the request is first seen, so an
	// api-request record anywhere in the file counts; it then also counts as
	// a contributing line.
	bodies := p.body.bodies()
	for _, r := range p.reqList {
		if b, ok := bodies[r.ref]; ok && r.ref != "" {
			r.rec.BodyBytes, r.rec.ImageBytes = ptr(b.bytes), ptr(b.image)
		}
		if r.hasThinking {
			r.rec.ThinkingMS = ptr(roundMS(r.thinking))
		}
		if a, ok := p.apiReqs[r.ref]; ok && a.hasTS {
			r.rec.StartedAt = a.ts
			r.rec.DurationMS = ptr(r.lastTS - a.ts)
			r.rec.SrcOff = max(r.rec.SrcOff, a.off)
			// A negative result means the records do not fit the reasoning
			// behind it, so it is dropped rather than clamped.
			if r.firstToken != nil && *r.firstToken >= a.ts {
				r.rec.TTFTMS = ptr(*r.firstToken - a.ts)
				// Everything after the first token is generation, thinking
				// included; a short response is too noisy to time.
				if gen := *r.rec.DurationMS - *r.rec.TTFTMS; gen > 0 && r.rec.OutputTokens >= genMinTokens {
					r.rec.GenTokens, r.rec.GenMS = ptr(r.rec.OutputTokens-1), ptr(gen)
				}
			}
		}
	}

	// Without any timestamp there is no session to hang records on, and the
	// store would keep a zero StartedAt forever, so wait for one.
	if !p.haveTS {
		return
	}
	// The meta description wins; an ai-title, should a subagent file ever
	// have one, only stands in when the meta file is missing.
	if p.metaTitle != "" {
		p.sess.Title = p.metaTitle
	}
	if p.anyNew {
		emit(p.sess)
	}
	for _, r := range p.reqList {
		if r.rec.SrcOff >= p.since {
			emit(r.rec)
		}
		for _, a := range r.advisors {
			if a.SrcOff >= p.since {
				emit(a)
			}
		}
	}
	for _, e := range p.errList {
		if e.SrcOff >= p.since {
			emit(*e)
		}
	}
	for _, t := range p.turns {
		if (t.requests > 0 || t.rec.Ended != model.TurnOpen) && t.rec.SrcOff >= p.since {
			emit(t.rec)
		}
	}
	for _, tc := range p.toolList {
		if tc.SrcOff >= p.since {
			emit(*tc)
		}
	}
	for _, e := range p.events {
		if e.SrcOff >= p.since {
			emit(*e)
		}
	}
	for _, c := range p.costs {
		if c.SrcOff >= p.since {
			emit(*c)
		}
	}
	for _, name := range limitNames {
		if r := p.rate[name]; r != nil && r.off >= p.since {
			emit(r.rl)
		}
	}
}

func ptr[T any](v T) *T { return &v }

// number reads a JSON number, fractions included; any other value is nil.
// Decoding into a *float64 would not do: a string there leaves the pointer
// set to 0.
func number(raw json.RawMessage) *float64 {
	var v float64
	if len(raw) == 0 || raw[0] != '-' && (raw[0] < '0' || raw[0] > '9') || json.Unmarshal(raw, &v) != nil {
		return nil
	}
	return &v
}

// roundMS rounds a duration in milliseconds to a whole one.
func roundMS(ms float64) int64 { return int64(math.Round(ms)) }
