package kimicode

import (
	"bufio"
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
// in generation-speed statistics (same threshold as Claude Code and Antigravity).
const genMinTokens = 200

// ignoredTypes are record types Kimi Code writes in wire.jsonl that carry no
// metrics TokenDot stores. They are skipped without counting as unknown.
var ignoredTypes = map[string]bool{
	"metadata":                          true,
	"config.update":                     true,
	"llm.tools_snapshot":                true,
	"mcp.tools_discovered":              true,
	"token_counting.turn_recorded":      true,
	"changeNotifier.snapshot":           true,
	"plugin.session_start":              true,
	"staleGuard.recorded":               true,
	"staleGuard.cleared":                true,
	"file_history.tracked":              true,
	"file_history.checkpoint":           true,
	"tool_select.initialized":           true,
	"tools.update_store":                true,
	"tools.set_active_tools":            true,
	"plan_mode.cancel":                  true,
	"interaction.request":               true,
	"interaction.resolved":              true,
	"permission.record_approval_result": true,
	"prompt.accepted":                   true,
	"prompt.completed":                  true,
	"prompt.aborted":                    true,
	"prompt.steered":                    true,
	"task.started":                      true,
	"task.terminated":                   true,
	"task.waitDelivered":                true,
	"subagent.spawned":                  true,
	"subagent.started":                  true,
	"subagent.completed":                true,
	"swarm_mode.enter":                  true,
	"swarm_mode.exit":                   true,
	"interruptionReminder.recorded":     true,
	"interruptionReminder.requested":    true,
	"agent.message.appended":            true,
	"context.append_message":            true,
	"agent.turn.started":                true,
	"turn.steer":                        true,
	"full_compaction.cancel":            true,
	"context.apply_compaction":          true,
}

var toolKinds = map[string]string{
	"Read":          model.ToolRead,
	"ReadMediaFile": model.ToolRead,
	"Grep":          model.ToolSearch,
	"Glob":          model.ToolSearch,
	"Edit":          model.ToolEdit,
	"Write":         model.ToolEdit,
	"MultiEdit":     model.ToolEdit,
	"NotebookEdit":  model.ToolEdit,
	"Bash":          model.ToolExec,
	"WebSearch":     model.ToolWeb,
	"FetchURL":      model.ToolWeb,
	"Agent":         model.ToolAgent,
	"AgentSwarm":    model.ToolAgent,
	"Task":          model.ToolAgent,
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

func normalizeModel(name string) string {
	name = strings.TrimSpace(name)
	name = strings.TrimPrefix(name, "kimi-code/")
	return name
}

func classifyError(code, name string, status int, msg string) string {
	low := strings.ToLower(code + " " + name + " " + msg)
	if status == 429 ||
		strings.Contains(low, "rate_limit") ||
		strings.Contains(low, "ratelimit") ||
		strings.Contains(low, "usage limit") ||
		strings.Contains(low, "quota") {
		return model.ErrRateLimit
	}
	if status >= 500 ||
		strings.Contains(low, "overloaded") ||
		strings.Contains(low, "server_error") ||
		strings.Contains(low, "internal_error") {
		return model.ErrServerError
	}
	if status == 401 || status == 403 ||
		strings.Contains(low, "auth") ||
		strings.Contains(low, "unauthorized") ||
		strings.Contains(low, "forbidden") {
		return model.ErrAuth
	}
	return model.ErrOther
}

// wireEnvelope decodes the top-level fields used by the parser.
type wireEnvelope struct {
	Type string          `json:"type"`
	Time json.RawMessage `json:"time"`
}

type usageCounts struct {
	InputOther         int64 `json:"inputOther"`
	Output             int64 `json:"output"`
	InputCacheRead     int64 `json:"inputCacheRead"`
	InputCacheCreation int64 `json:"inputCacheCreation"`
}

func (u usageCounts) nonzero() bool {
	return u.InputOther > 0 || u.Output > 0 || u.InputCacheRead > 0 || u.InputCacheCreation > 0
}

type promptPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type turnPromptRec struct {
	Input  json.RawMessage `json:"input"`
	Origin struct {
		Kind string `json:"kind"`
	} `json:"origin"`
}

type turnEndedRec struct {
	TurnID     json.RawMessage `json:"turnId"`
	Reason     string          `json:"reason"`
	DurationMS *int64          `json:"durationMs"`
	Error      *struct {
		Code    string `json:"code"`
		Name    string `json:"name"`
		Message string `json:"message"`
		Details struct {
			StatusCode int `json:"statusCode"`
		} `json:"details"`
	} `json:"error"`
}

type agentTurnEndedRec struct {
	Outcome string `json:"outcome"`
}

type llmRequestRec struct {
	Kind           string `json:"kind"`
	Model          string `json:"model"`
	ModelAlias     string `json:"modelAlias"`
	ThinkingEffort string `json:"thinkingEffort"`
}

type usageRecordRec struct {
	Model      string      `json:"model"`
	UsageScope string      `json:"usageScope"`
	Usage      usageCounts `json:"usage"`
}

type profileBindRec struct {
	ModelAlias     string `json:"modelAlias"`
	ProfileName    string `json:"profileName"`
	ThinkingEffort string `json:"thinkingEffort"`
}

type permissionModeRec struct {
	Mode string `json:"mode"`
}

type runtimeBindingRec struct {
	RuntimeID     string `json:"runtimeId"`
	EnvironmentID string `json:"environmentId"`
}

type tokenCountRec struct {
	Tokens int64 `json:"tokens"`
}

type compactionBeginRec struct {
	Source string `json:"source"`
}

type stepRetryingRec struct {
	TurnID        json.RawMessage `json:"turnId"`
	Step          int             `json:"step"`
	StepID        string          `json:"stepId"`
	FailedAttempt int             `json:"failedAttempt"`
	ErrorName     string          `json:"errorName"`
	ErrorMessage  string          `json:"errorMessage"`
	StatusCode    int             `json:"statusCode"`
}

type loopEnvelope struct {
	Event json.RawMessage `json:"event"`
}

type loopEvent struct {
	Type                   string          `json:"type"`
	UUID                   string          `json:"uuid"`
	StepUUID               string          `json:"stepUuid"`
	TurnID                 json.RawMessage `json:"turnId"`
	Step                   int             `json:"step"`
	FinishReason           string          `json:"finishReason"`
	Usage                  *usageCounts    `json:"usage"`
	LLMFirstTokenLatencyMS int64           `json:"llmFirstTokenLatencyMs"`
	LLMStreamDurationMS    int64           `json:"llmStreamDurationMs"`
	ToolCallID             string          `json:"toolCallId"`
	Name                   string          `json:"name"`
	Args                   json.RawMessage `json:"args"`
	Result                 *struct {
		Output     string `json:"output"`
		DurationMS *int64 `json:"durationMs"`
		IsError    bool   `json:"isError"`
	} `json:"result"`
}

type stepState struct {
	uuid        string
	turn        *turnState
	beginTS     int64
	llmReqTS    int64
	usageRecTS  int64
	model       string
	effort      string
	usage       usageCounts
	hasUsage    bool
	sawUsageRec bool
	req         *model.Request
	errReq      *model.Request
}

type turnState struct {
	rec           model.Turn
	lastTS        int64
	lastEndTurnTS int64
	closed        bool
	interrupted   bool
	interruptSent bool
}

type pendingEdit struct {
	added   int
	removed int
	has     bool
}

type pendingCompaction struct {
	ts     int64
	model  string
	effort string
}

type parser struct {
	since int64
	ident fileIdentity
	sess  model.Session

	anyNew  bool
	haveTS  bool
	firstTS int64
	lastTS  int64
	unknown map[string]int

	lastModel  string
	lastEffort string
	mode       string

	turns   []*turnState
	curTurn *turnState
	turnSeq int

	curStep        *stepState
	lastClosedStep *stepState
	compactionReq  *pendingCompaction

	reqs     []*model.Request
	tools    map[string]*model.ToolCall
	toolList []*model.ToolCall
	openTool map[string]bool
	edits    map[string]pendingEdit
	events   []*model.SessionEvent

	lastContextTokens int64
	compactionTrigger string
	postCompactTokens int64
}

// Parse implements model.StreamAdapter.
func (a *Adapter) Parse(ctx context.Context, f model.SourceFile, r io.Reader, since int64, emit func(model.Record)) (model.ParseResult, error) {
	ident := identify(f.Path)
	st := readSessionState(ident.sessionDir, ident.agentID, ident.sub)

	p := &parser{
		since: since,
		ident: ident,
		sess: model.Session{
			ID:       ident.sessionID,
			Agent:    model.AgentKimiCode,
			ParentID: ident.parentID,
			Cwd:      st.cwd,
			Title:    st.title,
			Client:   "cli",
			FilePath: f.Path,
		},
		unknown:  map[string]int{},
		tools:    map[string]*model.ToolCall{},
		openTool: map[string]bool{},
		edits:    map[string]pendingEdit{},
	}
	if st.createdAt > 0 {
		p.sess.StartedAt = st.createdAt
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
			long = append(long[:0], line...)
			for err == bufio.ErrBufferFull {
				line, err = br.ReadSlice('\n')
				long = append(long, line...)
			}
			line = long
		}
		if err == io.EOF {
			break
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

func (p *parser) noteTS(ts int64) {
	if ts <= 0 {
		return
	}
	p.haveTS = true
	if p.firstTS == 0 || ts < p.firstTS {
		p.firstTS = ts
	}
	if ts > p.lastTS {
		p.lastTS = ts
	}
	if p.curTurn != nil && ts > p.curTurn.lastTS {
		p.curTurn.lastTS = ts
	}
}

func (p *parser) currentOrigin() model.Origin {
	if p.ident.sub {
		return model.OriginSubagent
	}
	if p.curTurn != nil {
		return p.curTurn.rec.Origin
	}
	return model.OriginHuman
}

func (p *parser) line(b []byte, off int64) {
	b = trimSpaceBytes(b)
	if len(b) == 0 || b[0] != '{' {
		return
	}
	var env wireEnvelope
	if json.Unmarshal(b, &env) != nil || env.Type == "" {
		return
	}
	ts := parseTimestamp(env.Time)
	p.noteTS(ts)

	switch env.Type {
	case "profile.bind":
		var rec profileBindRec
		if json.Unmarshal(b, &rec) == nil {
			if m := normalizeModel(rec.ModelAlias); m != "" {
				p.lastModel = m
			}
			if rec.ThinkingEffort != "" {
				p.lastEffort = rec.ThinkingEffort
			}
			if p.ident.sub && p.sess.Title == "" && rec.ProfileName != "" {
				p.sess.Title = rec.ProfileName
			}
		}
	case "runtime.set_binding", "environment.set_binding":
		var rec runtimeBindingRec
		if json.Unmarshal(b, &rec) == nil {
			id := firstNonEmpty(rec.RuntimeID, rec.EnvironmentID)
			if strings.HasPrefix(id, "acp:") {
				p.sess.Client = "acp"
			}
		}
	case "permission.set_mode":
		var rec permissionModeRec
		if json.Unmarshal(b, &rec) == nil && rec.Mode != "" && rec.Mode != p.mode {
			p.mode = rec.Mode
			data, _ := json.Marshal(map[string]string{"mode": rec.Mode})
			p.addEvent(model.EventModeChange, data, ts, off)
		}
	case "turn.prompt":
		var rec turnPromptRec
		if json.Unmarshal(b, &rec) == nil {
			p.handleTurnPrompt(&rec, ts, off)
		}
	case "turn.ended":
		var rec turnEndedRec
		if json.Unmarshal(b, &rec) == nil {
			p.handleTurnEnded(&rec, ts, off)
		}
	case "agent.turn.ended":
		var rec agentTurnEndedRec
		if json.Unmarshal(b, &rec) == nil {
			p.handleAgentTurnEnded(&rec, ts, off)
		}
	case "turn.cancel", "turn.step.interrupted":
		p.handleInterrupt(ts, off)
	case "llm.request":
		var rec llmRequestRec
		if json.Unmarshal(b, &rec) == nil {
			p.handleLLMRequest(&rec, ts)
		}
	case "usage.record":
		var rec usageRecordRec
		if json.Unmarshal(b, &rec) == nil {
			p.handleUsageRecord(&rec, ts, off)
		}
	case "turn.step.retrying":
		var rec stepRetryingRec
		if json.Unmarshal(b, &rec) == nil {
			p.handleStepRetrying(&rec, ts, off)
		}
	case "token_counting.measured":
		var rec tokenCountRec
		if json.Unmarshal(b, &rec) == nil && rec.Tokens > 0 {
			p.lastContextTokens = rec.Tokens
		}
	case "full_compaction.begin":
		var rec compactionBeginRec
		if json.Unmarshal(b, &rec) == nil {
			p.compactionTrigger = rec.Source
		}
	case "token_counting.rebased":
		var rec tokenCountRec
		if json.Unmarshal(b, &rec) == nil && rec.Tokens > 0 {
			p.postCompactTokens = rec.Tokens
		}
	case "full_compaction.complete":
		trigger := p.compactionTrigger
		if trigger == "" {
			trigger = "auto"
		}
		data, _ := json.Marshal(struct {
			Trigger    string `json:"trigger"`
			PreTokens  int64  `json:"pre_tokens"`
			PostTokens int64  `json:"post_tokens"`
		}{trigger, p.lastContextTokens, p.postCompactTokens})
		p.addEvent(model.EventCompaction, data, ts, off)
		p.compactionTrigger = ""
		if p.postCompactTokens > 0 {
			p.lastContextTokens = p.postCompactTokens
			p.postCompactTokens = 0
		}
	case "context.append_loop_event":
		var wrap loopEnvelope
		if json.Unmarshal(b, &wrap) == nil && len(wrap.Event) > 0 {
			var ev loopEvent
			if json.Unmarshal(wrap.Event, &ev) == nil && ev.Type != "" {
				p.handleLoopEvent(&ev, ts, off)
			}
		}
	default:
		if !ignoredTypes[env.Type] {
			p.unknown[env.Type]++
		}
	}
}

func (p *parser) handleTurnPrompt(rec *turnPromptRec, ts, off int64) {
	if p.curTurn != nil && !p.curTurn.closed {
		p.closeTurnFallback(p.curTurn, off)
	}
	p.lastClosedStep = nil

	origin := model.OriginHuman
	switch {
	case p.ident.sub:
		origin = model.OriginSubagent
	case rec.Origin.Kind != "" && rec.Origin.Kind != "user":
		origin = model.OriginAutomation
	}

	text, hasImage := promptInput(rec.Input)
	seq := p.turnSeq
	p.turnSeq++

	t := &turnState{
		rec: model.Turn{
			ID:          fmt.Sprintf("km:t:%s:%d", p.ident.sessionKey, seq),
			SessionID:   p.sess.ID,
			Agent:       model.AgentKimiCode,
			StartedAt:   ts,
			Origin:      origin,
			Ended:       model.TurnOpen,
			PromptChars: utf8.RuneCountInString(text),
			PromptFlags: promptFlags(text, hasImage),
			SrcOff:      off,
		},
		lastTS: ts,
	}
	p.turns = append(p.turns, t)
	p.curTurn = t
}

func promptInput(raw json.RawMessage) (text string, hasImage bool) {
	raw = trimSpaceBytes(raw)
	if len(raw) == 0 {
		return "", false
	}
	if raw[0] == '"' {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s, false
	}
	if raw[0] != '[' {
		return "", false
	}
	var parts []promptPart
	if json.Unmarshal(raw, &parts) != nil {
		return "", false
	}
	var texts []string
	for _, part := range parts {
		switch part.Type {
		case "text":
			if part.Text != "" {
				texts = append(texts, part.Text)
			}
		case "image", "image_url":
			hasImage = true
		}
	}
	return strings.Join(texts, "\n"), hasImage
}

func (p *parser) handleTurnEnded(rec *turnEndedRec, ts, off int64) {
	if rec.Reason == "failed" && rec.Error != nil {
		status := rec.Error.Details.StatusCode
		errType := classifyError(rec.Error.Code, rec.Error.Name, status, rec.Error.Message)
		switch {
		case p.curStep != nil && p.curStep.req == nil && p.curStep.errReq == nil:
			r := p.newErrorRequest("km:err:"+p.curStep.uuid, p.curStep, errType, status, ts, off)
			p.curStep.errReq = r
			p.reqs = append(p.reqs, r)
		case p.lastClosedStep != nil && p.lastClosedStep.errReq != nil && p.lastClosedStep.errReq.ErrorType == model.ErrOther && p.lastClosedStep.errReq.ErrorStatus == 0:
			p.lastClosedStep.errReq.ErrorType = errType
			p.lastClosedStep.errReq.ErrorStatus = status
			p.lastClosedStep.errReq.SrcOff = off
		default:
			id := fmt.Sprintf("km:err:%s:@%d", p.ident.sessionKey, off)
			r := p.newErrorRequest(id, nil, errType, status, ts, off)
			p.reqs = append(p.reqs, r)
		}
		p.curStep = nil
	}

	if p.curTurn == nil {
		return
	}
	ended := model.TurnCompleted
	if rec.Reason == "cancelled" || rec.Reason == "aborted" || rec.Reason == "failed" {
		ended = model.TurnInterrupted
	}
	var dur *int64
	if rec.DurationMS != nil && *rec.DurationMS >= 0 {
		d := *rec.DurationMS
		dur = &d
	} else if ts > 0 && p.curTurn.rec.StartedAt > 0 && ts >= p.curTurn.rec.StartedAt {
		d := ts - p.curTurn.rec.StartedAt
		dur = &d
	}
	p.curTurn.rec.Ended = ended
	p.curTurn.rec.DurationMS = dur
	p.curTurn.rec.SrcOff = off
	p.curTurn.closed = true
}

func (p *parser) handleAgentTurnEnded(rec *agentTurnEndedRec, ts, off int64) {
	if p.curTurn == nil || p.curTurn.closed {
		return
	}
	ended := model.TurnCompleted
	if rec.Outcome == "aborted" || rec.Outcome == "cancelled" || rec.Outcome == "failed" {
		ended = model.TurnInterrupted
	}
	var dur *int64
	if ts > 0 && p.curTurn.rec.StartedAt > 0 && ts >= p.curTurn.rec.StartedAt {
		d := ts - p.curTurn.rec.StartedAt
		dur = &d
	}
	p.curTurn.rec.Ended = ended
	p.curTurn.rec.DurationMS = dur
	p.curTurn.rec.SrcOff = off
	p.curTurn.closed = true
}

func (p *parser) handleInterrupt(ts, off int64) {
	if p.curTurn != nil && p.curTurn.interruptSent {
		return
	}
	duringTool := len(p.openTool) > 0
	data, _ := json.Marshal(map[string]bool{"during_tool": duringTool})
	p.addEvent(model.EventInterrupt, data, ts, off)
	if p.curTurn != nil {
		p.curTurn.interrupted = true
		p.curTurn.interruptSent = true
		p.curTurn.rec.SrcOff = off
	}
}

func (p *parser) handleLLMRequest(rec *llmRequestRec, ts int64) {
	m := normalizeModel(firstNonEmpty(rec.Model, rec.ModelAlias))
	if m != "" {
		p.lastModel = m
	}
	if rec.ThinkingEffort != "" {
		p.lastEffort = rec.ThinkingEffort
	}
	if rec.Kind == "compaction" || p.curStep == nil {
		p.compactionReq = &pendingCompaction{
			ts:     ts,
			model:  m,
			effort: rec.ThinkingEffort,
		}
		return
	}
	p.lastClosedStep = nil
	if ts > 0 {
		p.curStep.llmReqTS = ts
	}
	if m != "" {
		p.curStep.model = m
	}
	if rec.ThinkingEffort != "" {
		p.curStep.effort = rec.ThinkingEffort
	}
}

func (p *parser) handleUsageRecord(rec *usageRecordRec, ts, off int64) {
	m := normalizeModel(rec.Model)
	if m != "" {
		p.lastModel = m
	}
	u := rec.Usage
	if !u.nonzero() {
		return
	}

	// Case 1: inside an active loop step (the most common ordering).
	if p.curStep != nil {
		st := p.curStep
		st.usage = u
		st.hasUsage = true
		st.sawUsageRec = true
		if ts > 0 {
			st.usageRecTS = ts
		}
		if st.model == "" && m != "" {
			st.model = m
		}
		req := p.ensureStepRequest(st, ts, off)
		applyUsage(req, u)
		if req.Model == "" && m != "" {
			req.Model = m
		}
		if ts > 0 {
			req.TS = ts
		}
		if started := firstPos(st.llmReqTS, st.beginTS); started > 0 {
			req.StartedAt = started
			if req.TS > started && req.DurationMS == nil {
				dur := req.TS - started
				req.DurationMS = &dur
			}
		}
		req.SrcOff = off
		p.noteTurnModel(st.turn, req.Model, off)
		return
	}

	// Case 2: trailing usage.record immediately after step.end for the same step.
	if st := p.lastClosedStep; st != nil && !st.sawUsageRec && st.hasUsage && st.usage == u && st.req != nil {
		st.sawUsageRec = true
		if m != "" && st.req.Model == "" {
			st.req.Model = m
		}
		st.req.SrcOff = off
		p.noteTurnModel(st.turn, st.req.Model, off)
		return
	}

	// Case 3: standalone usage.record (e.g., session compaction).
	modelName := m
	effort := p.lastEffort
	var startedAt int64
	if p.compactionReq != nil {
		modelName = firstNonEmpty(p.compactionReq.model, modelName)
		effort = firstNonEmpty(p.compactionReq.effort, effort)
		startedAt = p.compactionReq.ts
		p.compactionReq = nil
	}
	modelName = firstNonEmpty(modelName, p.lastModel)
	r := &model.Request{
		ID:        fmt.Sprintf("km:r:%s:@%d", p.ident.sessionKey, off),
		SessionID: p.sess.ID,
		Agent:     model.AgentKimiCode,
		TS:        ts,
		Model:     modelName,
		Effort:    effort,
		Origin:    p.currentOrigin(),
		Kind:      model.KindMessage,
		StartedAt: startedAt,
		SrcOff:    off,
	}
	if p.curTurn != nil {
		r.TurnID = p.curTurn.rec.ID
	}
	applyUsage(r, u)
	if startedAt > 0 && ts > startedAt {
		dur := ts - startedAt
		r.DurationMS = &dur
	}
	p.reqs = append(p.reqs, r)
}

func (p *parser) handleStepRetrying(rec *stepRetryingRec, ts, off int64) {
	errType := classifyError("", rec.ErrorName, rec.StatusCode, rec.ErrorMessage)
	// Enrich the error request emitted by the immediately preceding step.end(error).
	if st := p.lastClosedStep; st != nil && st.errReq != nil && (rec.StepID == "" || rec.StepID == st.uuid) {
		st.errReq.ErrorType = errType
		st.errReq.ErrorStatus = rec.StatusCode
		if ts > 0 {
			st.errReq.TS = ts
		}
		st.errReq.SrcOff = off
		return
	}
	if st := p.curStep; st != nil && st.errReq != nil && (rec.StepID == "" || rec.StepID == st.uuid) {
		st.errReq.ErrorType = errType
		st.errReq.ErrorStatus = rec.StatusCode
		if ts > 0 {
			st.errReq.TS = ts
		}
		st.errReq.SrcOff = off
		return
	}
	id := fmt.Sprintf("km:err:%s:@%d", p.ident.sessionKey, off)
	if rec.StepID != "" {
		id = fmt.Sprintf("km:err:retry:%s:%d", rec.StepID, rec.FailedAttempt)
	}
	r := p.newErrorRequest(id, p.curStep, errType, rec.StatusCode, ts, off)
	p.reqs = append(p.reqs, r)
}

func (p *parser) handleLoopEvent(ev *loopEvent, ts, off int64) {
	switch ev.Type {
	case "step.begin":
		uuid := ev.UUID
		if uuid == "" {
			uuid = fmt.Sprintf("%s:@%d", p.ident.sessionKey, off)
		}
		p.lastClosedStep = nil
		p.curStep = &stepState{
			uuid:    uuid,
			turn:    p.curTurn,
			beginTS: ts,
		}
	case "step.end":
		p.handleStepEnd(ev, ts, off)
	case "tool.call":
		p.handleToolCall(ev, ts, off)
	case "tool.result":
		p.handleToolResult(ev, ts, off)
	case "content.part":
		// Prompt/response text is never stored in the database.
	default:
		p.unknown["loop."+ev.Type]++
	}
}

func (p *parser) handleStepEnd(ev *loopEvent, ts, off int64) {
	st := p.curStep
	if st == nil {
		uuid := ev.UUID
		if uuid == "" {
			uuid = fmt.Sprintf("%s:@%d", p.ident.sessionKey, off)
		}
		st = &stepState{uuid: uuid, turn: p.curTurn}
	}

	if ev.Usage != nil && ev.Usage.nonzero() {
		u := *ev.Usage
		st.usage = u
		st.hasUsage = true
		req := p.ensureStepRequest(st, ts, off)
		applyUsage(req, u)

		ttft := ev.LLMFirstTokenLatencyMS
		stream := ev.LLMStreamDurationMS
		if ttft > 0 {
			t := ttft
			req.TTFTMS = &t
		}
		if stream > 0 && req.OutputTokens >= genMinTokens {
			gt := req.OutputTokens - 1
			gm := stream
			req.GenTokens = &gt
			req.GenMS = &gm
		}
		if ttft > 0 || stream > 0 {
			dur := ttft + stream
			req.DurationMS = &dur
		}

		// Preserve request end time before tool execution (usage.record TS when
		// seen before step.end, otherwise startedAt + dur, otherwise step.end TS).
		if st.usageRecTS > 0 {
			req.TS = st.usageRecTS
		} else if started := firstPos(st.llmReqTS, st.beginTS); started > 0 && req.DurationMS != nil && *req.DurationMS > 0 {
			req.TS = started + *req.DurationMS
		} else if ts > 0 {
			req.TS = ts
		}
		if st.llmReqTS > 0 {
			req.StartedAt = st.llmReqTS
		} else if req.DurationMS != nil && *req.DurationMS > 0 && req.TS > *req.DurationMS {
			req.StartedAt = req.TS - *req.DurationMS
		} else if st.beginTS > 0 {
			req.StartedAt = st.beginTS
		}
		req.SrcOff = off
		p.noteTurnModel(st.turn, req.Model, off)
	} else if ev.FinishReason == "error" && st.req == nil && st.errReq == nil {
		r := p.newErrorRequest("km:err:"+st.uuid, st, model.ErrOther, 0, ts, off)
		st.errReq = r
		p.reqs = append(p.reqs, r)
	}

	if st.turn != nil {
		switch ev.FinishReason {
		case "end_turn":
			if ts > 0 {
				st.turn.lastEndTurnTS = ts
			}
			st.turn.rec.SrcOff = off
		case "interrupted":
			st.turn.interrupted = true
			st.turn.rec.SrcOff = off
		}
	}
	p.lastClosedStep = st
	p.curStep = nil
}

func (p *parser) handleToolCall(ev *loopEvent, ts, off int64) {
	if ev.Name == "" {
		return
	}
	rawID := ev.ToolCallID
	if rawID == "" {
		rawID = fmt.Sprintf("%s:@%d", p.ident.sessionKey, off)
	}
	id := "km:tool:" + rawID
	kind := toolKind(ev.Name)
	var m string
	if p.curStep != nil {
		m = p.curStep.model
	}
	m = firstNonEmpty(m, p.lastModel)
	var inputHash string
	if len(ev.Args) > 0 {
		sum := sha256.Sum256(ev.Args)
		inputHash = hex.EncodeToString(sum[:])
	}
	cmd := execCommand(kind, ev.Args)
	tc := &model.ToolCall{
		ID:        id,
		SessionID: p.sess.ID,
		TS:        ts,
		Name:      ev.Name,
		Kind:      kind,
		Model:     m,
		Origin:    p.currentOrigin(),
		InputHash: inputHash,
		Verify:    verify(cmd),
		GitCommit: gitCommit(cmd),
		PRCreate:  prCreate(cmd),
		SrcOff:    off,
	}
	if p.curTurn != nil {
		tc.TurnID = p.curTurn.rec.ID
	}
	if added, removed, ok := editLines(ev.Name, ev.Args); ok {
		p.edits[rawID] = pendingEdit{added: added, removed: removed, has: true}
	}
	if kind == model.ToolEdit {
		tc.Exts = model.EditExts(ev.Args)
	}
	p.tools[rawID] = tc
	p.toolList = append(p.toolList, tc)
	p.openTool[rawID] = true
}

func (p *parser) handleToolResult(ev *loopEvent, ts, off int64) {
	if ev.ToolCallID == "" {
		return
	}
	delete(p.openTool, ev.ToolCallID)
	tc := p.tools[ev.ToolCallID]
	if tc == nil || ev.Result == nil {
		return
	}
	ok := !ev.Result.IsError
	tc.OK = &ok
	tc.ResultChars = utf8.RuneCountInString(ev.Result.Output)
	if ev.Result.DurationMS != nil && *ev.Result.DurationMS >= 0 {
		d := *ev.Result.DurationMS
		tc.DurationMS = &d
	} else if ts > 0 && tc.TS > 0 && ts >= tc.TS {
		d := ts - tc.TS
		tc.DurationMS = &d
	}
	if ok {
		if ed, has := p.edits[ev.ToolCallID]; has && ed.has {
			a, r := ed.added, ed.removed
			tc.LinesAdded = &a
			tc.LinesRemoved = &r
		}
	}
	tc.SrcOff = off
}

func (p *parser) ensureStepRequest(st *stepState, ts, off int64) *model.Request {
	if st.req != nil {
		return st.req
	}
	origin := p.currentOrigin()
	var turnID string
	if st.turn != nil {
		turnID = st.turn.rec.ID
		origin = st.turn.rec.Origin
	}
	r := &model.Request{
		ID:        "km:r:" + st.uuid,
		SessionID: p.sess.ID,
		TurnID:    turnID,
		Agent:     model.AgentKimiCode,
		TS:        ts,
		Model:     firstNonEmpty(st.model, p.lastModel),
		Effort:    firstNonEmpty(st.effort, p.lastEffort),
		Origin:    origin,
		Kind:      model.KindMessage,
		SrcOff:    off,
	}
	st.req = r
	p.reqs = append(p.reqs, r)
	return r
}

func (p *parser) newErrorRequest(id string, st *stepState, errType string, status int, ts, off int64) *model.Request {
	origin := p.currentOrigin()
	var turnID, m, effort string
	var startedAt int64
	if st != nil {
		if st.turn != nil {
			turnID = st.turn.rec.ID
			origin = st.turn.rec.Origin
		}
		m = st.model
		effort = st.effort
		startedAt = firstPos(st.llmReqTS, st.beginTS)
	} else if p.curTurn != nil {
		turnID = p.curTurn.rec.ID
		origin = p.curTurn.rec.Origin
	}
	r := &model.Request{
		ID:          id,
		SessionID:   p.sess.ID,
		TurnID:      turnID,
		Agent:       model.AgentKimiCode,
		TS:          ts,
		Model:       firstNonEmpty(m, p.lastModel),
		Effort:      firstNonEmpty(effort, p.lastEffort),
		Origin:      origin,
		Kind:        model.KindMessage,
		StartedAt:   startedAt,
		ErrorType:   errType,
		ErrorStatus: status,
		SrcOff:      off,
	}
	if startedAt > 0 && ts > startedAt {
		dur := ts - startedAt
		r.DurationMS = &dur
	}
	return r
}

func (p *parser) noteTurnModel(t *turnState, m string, off int64) {
	if t == nil || m == "" {
		return
	}
	t.rec.Model = m
	t.rec.SrcOff = off
}

func (p *parser) addEvent(kind string, data []byte, ts, off int64) {
	if ts == 0 {
		ts = p.lastTS
	}
	p.events = append(p.events, &model.SessionEvent{
		ID:        "km:ev:" + p.ident.sessionKey + ":@" + strconv.FormatInt(off, 10),
		SessionID: p.sess.ID,
		TS:        ts,
		Kind:      kind,
		Data:      string(data),
		SrcOff:    off,
	})
}

func (p *parser) closeTurnFallback(t *turnState, off int64) {
	if t.closed {
		return
	}
	switch {
	case t.interrupted:
		t.rec.Ended = model.TurnInterrupted
		if t.lastTS >= t.rec.StartedAt && t.rec.StartedAt > 0 {
			d := t.lastTS - t.rec.StartedAt
			t.rec.DurationMS = &d
		}
	case t.lastEndTurnTS > 0:
		t.rec.Ended = model.TurnCompleted
		if t.rec.StartedAt > 0 && t.lastEndTurnTS >= t.rec.StartedAt {
			d := t.lastEndTurnTS - t.rec.StartedAt
			t.rec.DurationMS = &d
		}
	case p.ident.sub && t.lastTS > 0:
		t.rec.Ended = model.TurnCompleted
		if t.rec.StartedAt > 0 && t.lastTS >= t.rec.StartedAt {
			d := t.lastTS - t.rec.StartedAt
			t.rec.DurationMS = &d
		}
	default:
		return
	}
	if off > t.rec.SrcOff {
		t.rec.SrcOff = off
	}
	t.closed = true
}

func (p *parser) finish(emit func(model.Record)) {
	if p.curTurn != nil && !p.curTurn.closed {
		p.closeTurnFallback(p.curTurn, p.curTurn.rec.SrcOff)
	}
	if p.firstTS > 0 && (p.sess.StartedAt == 0 || p.firstTS < p.sess.StartedAt) {
		p.sess.StartedAt = p.firstTS
	}
	if p.lastTS > p.sess.LastAt {
		p.sess.LastAt = p.lastTS
	}
	if p.sess.LastAt == 0 {
		p.sess.LastAt = p.sess.StartedAt
	}
	if p.sess.StartedAt == 0 || !p.anyNew {
		return
	}
	// Backfill any early events written before the first timestamp.
	for _, ev := range p.events {
		if ev.TS == 0 {
			ev.TS = p.sess.StartedAt
		}
	}

	emit(p.sess)
	for _, t := range p.turns {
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

func applyUsage(r *model.Request, u usageCounts) {
	r.InputTokens = u.InputOther
	r.OutputTokens = u.Output
	r.CacheReadTokens = u.InputCacheRead
	r.CacheWriteTokens = u.InputCacheCreation
}

func firstPos(values ...int64) int64 {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}
