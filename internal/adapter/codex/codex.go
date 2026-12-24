// Package codex reads Codex rollout files (~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl).
// Codex compresses the older ones to .jsonl.zst.
//
// tools/fixtures/expected.py implements the same parsing rules independently
// and the tests compare the two.
package codex

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/710leo/tokendot/internal/model"
)

// Adapter implements model.Adapter for Codex. It is safe for concurrent use.
type Adapter struct {
	titles titleCache
}

// New returns a Codex adapter.
func New() *Adapter { return &Adapter{} }

var _ model.CompressedAdapter = (*Adapter)(nil)

func (*Adapter) Name() string { return model.AgentCodex }

// Version 2 added session titles from session_index.jsonl, version 3 the
// prompt flags and ToolCall.Verify, version 4 the durations of requests and
// tool calls, version 5 the line counts, commits and PRs of tool calls,
// version 6 the timed generation stretch of requests, version 7 every change
// of a plan-limit window rather than only the last reading, version 8 counts
// only the tokens after the first token of each reply stretch, version 9
// derives request-level TTFT, thinking duration and non-reasoning tool-call
// generation stretches when the items tell, and version 10 also takes Windows
// drive and UNC paths in a prompt as paths.
func (*Adapter) Version() int { return 11 }

// Roots returns $CODEX_HOME/sessions, or ~/.codex/sessions.
func (*Adapter) Roots() []string {
	if home := os.Getenv("CODEX_HOME"); home != "" {
		return []string{filepath.Join(home, "sessions")}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return []string{filepath.Join(home, ".codex", "sessions")}
}

// Match accepts <root>/YYYY/MM/DD/rollout-*.jsonl, compressed or not.
func (a *Adapter) Match(path string) bool {
	path = filepath.Clean(path)
	base := strings.TrimSuffix(filepath.Base(path), zstdSuffix)
	if !strings.HasPrefix(base, "rollout-") || !strings.HasSuffix(base, ".jsonl") {
		return false
	}
	day := filepath.Dir(path)
	month := filepath.Dir(day)
	year := filepath.Dir(month)
	if !digits(filepath.Base(day), 2) || !digits(filepath.Base(month), 2) || !digits(filepath.Base(year), 4) {
		return false
	}
	root := filepath.Dir(year)
	for _, r := range a.Roots() {
		if filepath.Clean(r) == root {
			return true
		}
	}
	return false
}

func digits(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// Parse implements model.Adapter.
func (a *Adapter) Parse(ctx context.Context, f model.SourceFile, r io.Reader, since int64, emit func(model.Record)) (model.ParseResult, error) {
	r, done, err := uncompressed(f.Path, r)
	if err != nil {
		return model.ParseResult{}, err
	}
	defer done()
	p := newParser(f.Path)
	p.titles = a.titles.get(a.indexPath())
	br := bufio.NewReaderSize(r, 1<<20)
	var off int64
	var long []byte // accumulates lines longer than the reader's buffer
	for n := 0; ; n++ {
		if n%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return model.ParseResult{}, err
			}
		}
		chunk, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			long = append(long, chunk...)
			continue
		}
		line := chunk
		if len(long) > 0 {
			long = append(long, chunk...)
			line = long
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				// A final line without a newline is still being written.
				break
			}
			return model.ParseResult{}, err
		}
		p.line(off, line)
		off += int64(len(line))
		long = long[:0]
	}
	p.finish(since, emit)
	return model.ParseResult{NextOffset: off, UnknownTypes: p.unknown}, nil
}

// Session origin by originator, for sessions that are not subagents.
var humanOriginators = map[string]bool{
	"codex-tui":     true,
	"Codex Desktop": true,
	"codex_vscode":  true,
	"codex_cli_rs":  true,
}

// Record types the spec lists as known but not used.
var (
	ignoredTop      = map[string]bool{"world_state": true, "inter_agent_communication_metadata": true}
	ignoredEvent    = map[string]bool{"thread_settings_applied": true, "thread_goal_updated": true}
	ignoredResponse = map[string]bool{"message": true, "reasoning": true, "additional_tools": true, "configuration_update": true, "agent_message": true}
)

// genMinTokens is the fewest tokens a reply item must have to time the
// output with. Codex replies are short, so it is lower than Claude Code's.
const genMinTokens = 50

// exitRe finds the exit code in a tool result; Codex has no success field.
var exitRe = regexp.MustCompile(`(?i)\bexit(?:ed with)? code:?\s*(-?\d+)|"exit_code\\?"\s*:\s*(-?\d+)`)

type usage struct {
	Input     int64 `json:"input_tokens"`
	Cached    int64 `json:"cached_input_tokens"`
	CacheW    int64 `json:"cache_write_input_tokens"`
	Output    int64 `json:"output_tokens"`
	Reasoning int64 `json:"reasoning_output_tokens"`
}

type ctxEntry struct {
	off                 int64
	turn, model, effort string
}

type reqState struct {
	id   string
	turn string // raw turn id, may be empty
	ts   int64
	off  int64
	u    usage
	// start is when the request is taken to have been sent, 0 when unknown.
	start int64
	// gen is the timed part of the response's output.
	gen genStretch
	// timing holds item timestamps collected before this token_usage_record.
	timing reqTiming
}

// genStretch sums post-first-token counts and durations for timed replies.
// tokens is 0 when there are none.
type genStretch struct {
	tokens, ms int64
}

// reqTiming tracks item timestamps between the previous request (or turn
// start) and the next token_usage_record, used to derive request TTFT,
// thinking duration and non-reasoning generation stretches.
type reqTiming struct {
	firstAgentStart int64
	hasAgentStart   bool
	lastAgentEnd    int64
	hasAgentEnd     bool
	firstToolStart  int64
	hasToolStart    bool
	lastToolEnd     int64
	hasToolEnd      bool
	firstMsgStart   int64
	hasMsgStart     bool
	lastMsgEnd      int64
	hasMsgEnd       bool
	sawVisible      bool

	hasFirstReas   bool
	firstReasStart int64
	firstReasValid bool
	reasDurSum     int64
}

func (t *reqTiming) recordAgentMessage(start, end int64, hasStart, hasEnd bool) {
	t.sawVisible = true
	if hasStart && (!t.hasAgentStart || start < t.firstAgentStart) {
		t.firstAgentStart, t.hasAgentStart = start, true
	}
	if hasEnd && (!t.hasAgentEnd || end > t.lastAgentEnd) {
		t.lastAgentEnd, t.hasAgentEnd = end, true
	}
}

func (t *reqTiming) recordTool(start int64, hasStart bool, end int64, hasEnd bool) {
	t.sawVisible = true
	if hasStart && (!t.hasToolStart || start < t.firstToolStart) {
		t.firstToolStart, t.hasToolStart = start, true
	}
	if hasEnd && (!t.hasToolEnd || end > t.lastToolEnd) {
		t.lastToolEnd, t.hasToolEnd = end, true
	}
}

func (t *reqTiming) recordAssistantMessage(start int64, hasStart bool, end int64, hasEnd bool) {
	t.sawVisible = true
	if hasStart && (!t.hasMsgStart || start < t.firstMsgStart) {
		t.firstMsgStart, t.hasMsgStart = start, true
	}
	if hasEnd && (!t.hasMsgEnd || end > t.lastMsgEnd) {
		t.lastMsgEnd, t.hasMsgEnd = end, true
	}
}

func (t *reqTiming) recordReasoning(start, end int64, hasStart, hasEnd, hasSummary bool) {
	timed := hasStart && hasEnd && end > start
	if !t.hasFirstReas {
		t.hasFirstReas = true
		t.firstReasStart = start
		t.firstReasValid = !t.sawVisible && hasSummary && timed
	}
	if timed {
		t.reasDurSum += end - start
	}
}

func (t reqTiming) firstVisible() (int64, bool) {
	var first int64
	var hasFirst bool
	if t.hasAgentStart {
		first, hasFirst = t.firstAgentStart, true
	} else if t.hasMsgStart {
		first, hasFirst = t.firstMsgStart, true
	}
	if t.hasToolStart && (!hasFirst || t.firstToolStart < first) {
		first, hasFirst = t.firstToolStart, true
	}
	return first, hasFirst
}

func (t reqTiming) lastVisible() (int64, bool) {
	var last int64
	var hasLast bool
	if t.hasAgentEnd {
		last, hasLast = t.lastAgentEnd, true
	} else if t.hasMsgEnd {
		last, hasLast = t.lastMsgEnd, true
	}
	if t.hasToolEnd && (!hasLast || t.lastToolEnd > last) {
		last, hasLast = t.lastToolEnd, true
	}
	return last, hasLast
}

func (t reqTiming) resolve(start, ts, reasoningTokens int64) (ttft, thinking *int64) {
	if reasoningTokens == 0 {
		first, hasFirst := t.firstVisible()
		if start > 0 && hasFirst && start <= first && first <= ts {
			ttft = ptr(first - start)
		}
		return ttft, nil
	}
	if !t.firstReasValid {
		return nil, nil
	}
	if start > 0 && start <= t.firstReasStart && t.firstReasStart <= ts {
		ttft = ptr(t.firstReasStart - start)
	}
	if t.reasDurSum > 0 {
		thinking = ptr(t.reasDurSum)
	}
	return ttft, thinking
}

// resolveGen falls back to the full visible output stretch for non-reasoning
// responses (such as tool-call responses) when AgentMessage stretches did not
// yield a sample.
func (t reqTiming) resolveGen(start, ts, outputTokens, reasoningTokens int64) (tokens, ms int64, ok bool) {
	if reasoningTokens != 0 || outputTokens < genMinTokens {
		return 0, 0, false
	}
	first, hasFirst := t.firstVisible()
	last, hasLast := t.lastVisible()
	if !hasFirst || !hasLast || last <= first {
		return 0, 0, false
	}
	if start > 0 && first < start {
		return 0, 0, false
	}
	if ts > 0 && last > ts {
		return 0, 0, false
	}
	return outputTokens - 1, last - first, true
}

type turnState struct {
	id        string
	startedAt int64
	startOff  int64
	endOff    int64
	ended     string
	dur, ttft *int64

	// ctxSeen is set once this turn's turn_context follows its latest
	// task_started; user messages before it are context Codex injects
	// (AGENTS.md, environment_context), not the prompt.
	ctxSeen     bool
	hasPrompt   bool
	promptChars int
	promptFlags int
	promptOff   int64
}

type toolState struct {
	callID      string
	turn        string
	ts          int64
	name, kind  string
	hash        string
	off, outOff int64
	ok          *bool
	dur         *int64
	chars       int
	verify      bool
	// added and removed count the lines of the patches the call applies, in
	// its input or in its script, nil for other calls; exts are the
	// extensions of the files in them. commit and pr mark a command that
	// commits or opens a pull request.
	added, removed *int
	exts           string
	commit, pr     bool
}

// patched records the patches the call applies.
func (t *toolState) patched(patches ...string) {
	var files []string
	for _, p := range patches {
		added, removed := patchLines(p)
		if t.added == nil {
			t.added, t.removed = new(int), new(int)
		}
		*t.added, *t.removed = *t.added+added, *t.removed+removed
		files = append(files, model.PatchFiles(p)...)
	}
	t.exts = model.FileExts(files...)
}

type eventState struct {
	key  string // ordinal, or the byte offset when the line has none
	ts   int64
	kind string
	data string
	off  int64
}

type rateState struct {
	rl  model.RateLimit
	off int64
}

type metaInfo struct {
	ID         string          `json:"id"`
	Cwd        string          `json:"cwd"`
	Originator string          `json:"originator"`
	CLIVersion string          `json:"cli_version"`
	Source     json.RawMessage `json:"source"`
}

type parser struct {
	path    string
	titles  map[string]string // thread names by raw session ID
	unknown map[string]int

	firstTS, lastTS int64
	haveTS          bool
	lastLineOff     int64 // offset of the last complete line, -1 when none

	// stepEnd is when the latest step of the turn ended: the turn starting,
	// its context or prompt being written, a tool returning, a compaction or
	// the previous response completing. Codex sends the next request right
	// after, and records no start time for it, so this stands in. 0 when no
	// such record with a timestamp has been seen.
	stepEnd int64

	meta    *metaInfo
	metaOff int64

	ctxs      []ctxEntry
	ctxByTurn map[string][]int

	curTurn   string
	turns     map[string]*turnState
	turnOrder []string

	hasRecords bool
	// gen and timing collect the items completed since the latest
	// token_usage_record or task_started; the next record takes them.
	gen      genStretch
	timing   reqTiming
	reqs     map[string]*reqState // token_usage_record, by response_id
	reqOrder []string
	fallback map[string]*reqState // token_count, by ordinal key
	fbOrder  []string

	tools     map[string]*toolState
	toolOrder []string

	events []eventState
	// rate is the newest reading of each window. rates are the readings that
	// differ from the one kept before them for the same window, in file
	// order; kept indexes the last of them per window.
	rate  map[string]*rateState
	rates []rateState
	kept  map[string]int
}

func newParser(path string) *parser {
	return &parser{
		path:        path,
		unknown:     map[string]int{},
		lastLineOff: -1,
		ctxByTurn:   map[string][]int{},
		turns:       map[string]*turnState{},
		reqs:        map[string]*reqState{},
		fallback:    map[string]*reqState{},
		tools:       map[string]*toolState{},
		rate:        map[string]*rateState{},
		kept:        map[string]int{},
	}
}

func (p *parser) unknownType(t string) { p.unknown[t]++ }

// line handles one complete line, newline included.
func (p *parser) line(off int64, b []byte) {
	p.lastLineOff = off
	if !valid(b) {
		return
	}
	h, ok := readHeader(b)
	if !ok {
		return
	}
	if h.hasTS {
		if !p.haveTS {
			p.firstTS, p.haveTS = h.ts, true
		}
		p.lastTS = h.ts
	}
	switch h.typ {
	case "session_meta":
		// Forked subagent files copy the parent's history, including its
		// session_meta, after their own. The first one describes this file.
		if p.meta == nil {
			var m metaInfo
			decode(h.payload, &m)
			p.meta, p.metaOff = &m, off
		}
	case "turn_context":
		p.step(&h)
		var c struct {
			TurnID string `json:"turn_id"`
			Model  string `json:"model"`
			Effort string `json:"effort"`
		}
		decode(h.payload, &c)
		if c.Model == "" {
			c.Model = "unknown"
		}
		p.ctxs = append(p.ctxs, ctxEntry{off: off, turn: c.TurnID, model: c.Model, effort: c.Effort})
		if c.TurnID != "" {
			p.ctxByTurn[c.TurnID] = append(p.ctxByTurn[c.TurnID], len(p.ctxs)-1)
			if t := p.turns[c.TurnID]; t != nil {
				t.ctxSeen = true
			}
		}
	case "compacted":
		p.step(&h)
		p.events = append(p.events, eventState{key: h.eventKey(off), ts: h.ts, kind: model.EventCompaction, data: "{}", off: off})
	case "token_usage_record":
		p.hasRecords = true
		// Every record ends a response, so the items before it are its own.
		// A repeated record takes them out of the count with it, which keeps
		// copied history from being counted twice.
		gen := p.gen
		p.gen = genStretch{}
		timing := p.timing
		p.timing = reqTiming{}
		var rec struct {
			TurnID     string `json:"turn_id"`
			ResponseID string `json:"response_id"`
			Usage      usage  `json:"usage"`
		}
		decode(h.payload, &rec)
		if rec.ResponseID == "" {
			return
		}
		if _, dup := p.reqs[rec.ResponseID]; dup {
			return
		}
		r := &reqState{id: "cx:" + rec.ResponseID, turn: rec.TurnID, ts: h.ts, off: off, u: rec.Usage, gen: gen, timing: timing}
		if h.hasTS && p.stepEnd > 0 && p.stepEnd <= h.ts {
			r.start = p.stepEnd
		}
		p.step(&h)
		p.reqs[rec.ResponseID] = r
		p.reqOrder = append(p.reqOrder, rec.ResponseID)
	case "event_msg":
		p.eventMsg(off, &h)
	case "response_item":
		p.responseItem(off, &h)
	default:
		if !ignoredTop[h.typ] {
			p.unknownType(h.typ)
		}
	}
}

// step records that a step of the turn ended at this line.
func (p *parser) step(h *header) {
	if h.hasTS {
		p.stepEnd = h.ts
	}
}

func (p *parser) eventMsg(off int64, h *header) {
	switch h.ptype {
	case "task_started":
		p.step(h)
		var e struct {
			TurnID    string   `json:"turn_id"`
			StartedAt *float64 `json:"started_at"`
		}
		decode(h.payload, &e)
		p.curTurn = e.TurnID
		p.gen = genStretch{}
		p.timing = reqTiming{}
		if e.TurnID == "" {
			return
		}
		start := h.ts
		if e.StartedAt != nil {
			start = int64(*e.StartedAt * 1000)
		}
		if _, seen := p.turns[e.TurnID]; !seen {
			p.turnOrder = append(p.turnOrder, e.TurnID)
		}
		// A repeated task_started restarts the turn, as in the reference.
		p.turns[e.TurnID] = &turnState{id: e.TurnID, startedAt: start, startOff: off, ended: model.TurnOpen}
	case "task_complete", "turn_aborted":
		var e struct {
			TurnID     string `json:"turn_id"`
			DurationMS *int64 `json:"duration_ms"`
			TTFTMS     *int64 `json:"time_to_first_token_ms"`
		}
		decode(h.payload, &e)
		t := p.turns[e.TurnID]
		if h.ptype == "turn_aborted" {
			p.events = append(p.events, eventState{key: h.eventKey(off), ts: h.ts, kind: model.EventInterrupt, data: `{"during_tool":false}`, off: off})
			if t != nil {
				t.ended, t.dur, t.endOff = model.TurnInterrupted, e.DurationMS, off
			}
			return
		}
		if t != nil {
			t.ended, t.dur, t.ttft, t.endOff = model.TurnCompleted, e.DurationMS, e.TTFTMS, off
		}
	case "token_count":
		p.tokenCount(off, h)
	case "item_completed":
		p.itemCompleted(h)
	default:
		if !ignoredEvent[h.ptype] {
			p.unknownType("event_msg:" + h.ptype)
		}
	}
}

// itemCompleted tracks timing from finished reply and reasoning items for
// the response being generated. An AgentMessage's start to
// completion times streamed replies and marks the first visible token when
// there is no reasoning. A Reasoning item with non-empty summary_text starts
// when reasoning begins; without summary_text, thinking is written in one go
// at the end and tells nothing about TTFT or thinking duration. A reply item
// can be long; walk the payload instead of decoding it.
func (p *parser) itemCompleted(h *header) {
	var typ string
	var start, end, count int64
	var hasStart, hasEnd, hasCount, hasSummary bool
	members(h.payload, func(key, val []byte) {
		switch string(key) {
		case "item":
			members(val, func(key, val []byte) {
				switch string(key) {
				case "type":
					typ = stringValue(val)
				case "summary_text":
					elements(val, func(el []byte) {
						if strings.TrimSpace(stringValue(el)) != "" {
							hasSummary = true
						}
					})
				}
			})
		case "started_at_ms":
			start, hasStart = intValue(val)
		case "completed_at_ms":
			end, hasEnd = intValue(val)
		case "content_token_count":
			count, hasCount = intValue(val)
		}
	})
	switch typ {
	case "AgentMessage":
		p.timing.recordAgentMessage(start, end, hasStart, hasEnd)
		if !hasCount || count < genMinTokens || !hasStart || !hasEnd || end <= start {
			return
		}
		p.gen.tokens += count - 1
		p.gen.ms += end - start
	case "Reasoning":
		p.timing.recordReasoning(start, end, hasStart, hasEnd, hasSummary)
	}
}

// metaCreateTimeMS reads create_time (Unix seconds) from a response_item's
// internal_chat_message_metadata_passthrough object and rounds to milliseconds.
func metaCreateTimeMS(val []byte) (int64, bool) {
	if len(val) == 0 || val[0] != '{' {
		return 0, false
	}
	var sec float64
	var ok bool
	members(val, func(key, v []byte) {
		if string(key) == "create_time" {
			sec, ok = floatValue(v)
		}
	})
	if !ok || sec <= 0 {
		return 0, false
	}
	return int64(math.Round(sec * 1000)), true
}

type rateWindow struct {
	UsedPercent   *float64 `json:"used_percent"`
	WindowMinutes *float64 `json:"window_minutes"`
	ResetsAt      *float64 `json:"resets_at"`
}

func (p *parser) tokenCount(off int64, h *header) {
	var e struct {
		Info *struct {
			Last json.RawMessage `json:"last_token_usage"`
		} `json:"info"`
		RateLimits *struct {
			Primary   *rateWindow `json:"primary"`
			Secondary *rateWindow `json:"secondary"`
			PlanType  string      `json:"plan_type"`
		} `json:"rate_limits"`
	}
	decode(h.payload, &e)
	// Kept even when the file turns out to have token_usage_record lines;
	// finish decides which source to use once the whole file is known.
	if e.Info != nil && isObject(e.Info.Last) {
		var u usage
		decode(e.Info.Last, &u)
		key := h.eventKey(off)
		if _, seen := p.fallback[key]; !seen {
			p.fbOrder = append(p.fbOrder, key)
		}
		p.fallback[key] = &reqState{turn: p.curTurn, ts: h.ts, off: off, u: u}
	}
	if rl := e.RateLimits; rl != nil {
		for _, w := range []struct {
			name string
			w    *rateWindow
		}{{"primary", rl.Primary}, {"secondary", rl.Secondary}} {
			if w.w == nil || w.w.UsedPercent == nil {
				continue
			}
			r := model.RateLimit{Agent: model.AgentCodex, Name: w.name, TS: h.ts, UsedPercent: *w.w.UsedPercent, PlanType: rl.PlanType}
			if w.w.WindowMinutes != nil {
				r.WindowMinutes = int64(*w.w.WindowMinutes)
			}
			if w.w.ResetsAt != nil {
				r.ResetsAt = int64(*w.w.ResetsAt * 1000)
			}
			p.rate[w.name] = &rateState{rl: r, off: off}
			if k, ok := p.kept[w.name]; !ok || changed(p.rates[k].rl, r) {
				p.kept[w.name] = len(p.rates)
				p.rates = append(p.rates, rateState{rl: r, off: off})
			}
		}
	}
}

func (p *parser) responseItem(off int64, h *header) {
	// Tool inputs and outputs can be megabytes; walk the payload once instead
	// of decoding it with encoding/json, which would validate it again.
	switch h.ptype {
	case "custom_tool_call", "function_call":
		var callID, name, ns string
		var input, meta []byte
		inputKey := "input"
		if h.ptype == "function_call" {
			inputKey = "arguments"
		}
		members(h.payload, func(key, val []byte) {
			switch string(key) {
			case "call_id":
				callID = stringValue(val)
			case "name":
				name = stringValue(val)
			case "namespace":
				ns = stringValue(val)
			case inputKey:
				input = val
			case "internal_chat_message_metadata_passthrough":
				meta = val
			}
		})
		if callID == "" {
			return
		}
		if _, dup := p.tools[callID]; dup {
			return
		}
		ct, hasCT := metaCreateTimeMS(meta)
		p.timing.recordTool(ct, hasCT, h.ts, h.hasTS)
		full, kind := toolName(name, ns)
		t := &toolState{
			callID: callID, turn: p.curTurn, ts: h.ts, name: full, kind: kind,
			hash: inputHash(full, input), off: off,
		}
		// Only the calls a rule reads have their input decoded, as it can run
		// to megabytes.
		switch kind {
		case model.ToolExec:
			text := inputText(input)
			t.verify = isVerify(text)
			t.commit, t.pr = commandFlags(text)
			t.patched(scriptPatches(text)...)
		case model.ToolEdit:
			if patch, ok := patchText(inputText(input)); ok {
				t.patched(patch)
			}
		}
		p.tools[callID] = t
		p.toolOrder = append(p.toolOrder, callID)
	case "message":
		switch h.role {
		case "user":
			p.step(h)
			p.userMessage(off, h)
		case "assistant":
			var meta []byte
			members(h.payload, func(key, val []byte) {
				if string(key) == "internal_chat_message_metadata_passthrough" {
					meta = val
				}
			})
			ct, hasCT := metaCreateTimeMS(meta)
			p.timing.recordAssistantMessage(ct, hasCT, h.ts, h.hasTS)
		}
	case "custom_tool_call_output", "function_call_output":
		var callID string
		var output []byte
		members(h.payload, func(key, val []byte) {
			switch string(key) {
			case "call_id":
				callID = stringValue(val)
			case "output":
				output = val
			}
		})
		p.step(h)
		t := p.tools[callID]
		if t == nil {
			return
		}
		if h.hasTS && t.ts > 0 && t.dur == nil {
			t.dur = ptr(max(h.ts-t.ts, 0))
		}
		text := outputText(output)
		t.chars = utf8.RuneCountInString(text)
		t.outOff = off
		if ok, found := exitStatus(text); found {
			t.ok = &ok
		} else if t.added != nil && strings.HasPrefix(text, "Script failed") {
			// The script threw, most often because the patch was refused.
			t.ok = new(bool)
		}
	default:
		if !ignoredResponse[h.ptype] {
			p.unknownType("response_item:" + h.ptype)
		}
	}
}

// userMessage takes the first user message of the current turn as its
// prompt. It must come after the turn's turn_context and before the turn
// ends, and it must not be injected context such as <heartbeat>. A repeated task_started restarts the turn and its prompt, which is
// what drops the copied history at the top of a forked thread: that history
// replays the parent's turn and ends with a task_started for the fork's own
// work, whose task arrives as an agent message rather than a user message.
func (p *parser) userMessage(off int64, h *header) {
	t := p.turns[p.curTurn]
	if t == nil || t.ended != model.TurnOpen || !t.ctxSeen || t.hasPrompt {
		return
	}
	var content []byte
	members(h.payload, func(key, val []byte) {
		if string(key) == "content" {
			content = val
		}
	})
	chars, flags, injected := userPrompt(content)
	if injected {
		return // wait for the next user message of the turn
	}
	t.hasPrompt, t.promptOff = true, off
	t.promptChars, t.promptFlags = chars, flags
}

// inputText is a tool call's whole input as text: the decoded string, or the
// raw JSON when the input is not a string.
func inputText(input []byte) string {
	if len(input) > 0 && input[0] == '"' {
		return unquote(input)
	}
	return string(input)
}

// exitStatus reads the exit code from a tool result. Like the reference it
// compares the captured text with "0", so "-0" and "00" are failures.
func exitStatus(text string) (ok, found bool) {
	// Both alternatives of exitRe contain "exit"; most results do not, and
	// skipping the regex for them matters on large outputs.
	if !containsFoldASCII(text, "exit") {
		return false, false
	}
	m := exitRe.FindStringSubmatch(text)
	if m == nil {
		return false, false
	}
	code := m[1]
	if code == "" {
		code = m[2]
	}
	return code == "0", true
}

// containsFoldASCII reports whether s contains lower, a lowercase ASCII
// word, in any letter case.
func containsFoldASCII(s, lower string) bool {
	n := len(lower)
	for i := 0; i+n <= len(s); i++ {
		if s[i]|0x20 != lower[0] {
			continue
		}
		j := 1
		for j < n && s[i+j]|0x20 == lower[j] {
			j++
		}
		if j == n {
			return true
		}
	}
	return false
}

func toolName(name, ns string) (string, string) {
	full := name
	if ns != "" && ns != "functions" {
		full = ns + "." + name
	}
	switch {
	case strings.HasPrefix(ns, "mcp__"):
		return full, model.ToolMCP
	case name == "exec" || name == "exec_command" || name == "shell":
		return full, model.ToolExec
	case name == "apply_patch":
		return full, model.ToolEdit
	}
	return full, model.ToolOther
}

// inputHash hashes the tool name and the raw JSON of its input.
func inputHash(name string, input []byte) string {
	h := sha256.New()
	h.Write([]byte(name))
	h.Write([]byte{0})
	h.Write(input)
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// outputText is the result body: a string as is, or the text of each list
// item joined by newlines.
func outputText(raw []byte) string {
	raw = trimSpace(raw)
	if len(raw) == 0 {
		return ""
	}
	switch raw[0] {
	case '"':
		return unquote(raw)
	case '[':
		var parts []string
		elements(raw, func(item []byte) {
			if len(item) == 0 || item[0] != '{' {
				return
			}
			var text []byte
			members(item, func(key, val []byte) {
				if string(key) == "text" {
					text = val
				}
			})
			parts = append(parts, pyStr(text))
		})
		return strings.Join(parts, "\n")
	}
	return ""
}

// pyStr mirrors the reference's str(item.get("text", "")) for scalar values.
func pyStr(raw []byte) string {
	switch {
	case len(raw) == 0:
		return ""
	case raw[0] == '"':
		return unquote(raw)
	case string(raw) == "null":
		return "None"
	case string(raw) == "true":
		return "True"
	case string(raw) == "false":
		return "False"
	}
	return string(raw)
}

// finish resolves models and origins now that the whole file is known, and
// emits the records that lines at or after since created or changed.
func (p *parser) finish(since int64, emit func(model.Record)) {
	if p.lastLineOff < since {
		return
	}
	raw := p.rawID()
	sid := "codex:" + raw
	origin, parent := model.OriginAutomation, ""
	sess := model.Session{ID: sid, Agent: model.AgentCodex, Title: p.titles[raw], StartedAt: p.firstTS, LastAt: p.lastTS, FilePath: p.path}
	if m := p.meta; m != nil {
		sess.Cwd, sess.Client, sess.CLIVersion = m.Cwd, m.Originator, m.CLIVersion
		if sub, ok := subagentOf(m.Source); ok {
			origin = model.OriginSubagent
			if sub != "" {
				parent = "codex:" + sub
			}
		} else if humanOriginators[m.Originator] {
			origin = model.OriginHuman
		}
	}
	sess.ParentID = parent
	emit(sess)

	// Every record carries the session ID and origin from session_meta.
	base := p.metaOff
	turnID := func(t string) string {
		if t == "" {
			return ""
		}
		return "cx:" + t
	}
	request := func(id string, r *reqState) {
		m, effort, ctxOff := p.resolve(r.turn, r.off)
		src := max(r.off, ctxOff, base)
		if src < since {
			return
		}
		cached := r.u.Cached
		var dur, genTokens, genMS *int64
		if r.start > 0 {
			dur = ptr(r.ts - r.start)
		}
		ttft, thinking := r.timing.resolve(r.start, r.ts, r.u.Reasoning)
		if r.gen.tokens > 0 {
			genTokens, genMS = ptr(r.gen.tokens), ptr(r.gen.ms)
		} else if tok, ms, ok := r.timing.resolveGen(r.start, r.ts, r.u.Output, r.u.Reasoning); ok {
			genTokens, genMS = ptr(tok), ptr(ms)
		}
		emit(model.Request{
			ID: id, SessionID: sid, TurnID: turnID(r.turn), Agent: model.AgentCodex,
			TS: r.ts, Model: m, Effort: effort, Origin: origin, Kind: model.KindMessage,
			StartedAt: r.start, DurationMS: dur, TTFTMS: ttft, ThinkingMS: thinking,
			GenTokens: genTokens, GenMS: genMS,
			InputTokens:      max(0, r.u.Input-cached),
			OutputTokens:     r.u.Output,
			CacheReadTokens:  cached,
			CacheWriteTokens: r.u.CacheW,
			ReasoningTokens:  r.u.Reasoning,
			SrcOff:           src,
		})
	}
	if p.hasRecords {
		for _, rid := range p.reqOrder {
			r := p.reqs[rid]
			request(r.id, r)
		}
	} else {
		for _, key := range p.fbOrder {
			request("cx:"+raw+":"+key, p.fallback[key])
		}
	}

	for _, id := range p.turnOrder {
		t := p.turns[id]
		m, _, ctxOff := p.resolve(t.id, t.startOff)
		src := max(t.startOff, t.endOff, ctxOff, t.promptOff, base)
		if src < since {
			continue
		}
		emit(model.Turn{
			ID: "cx:" + t.id, SessionID: sid, Agent: model.AgentCodex, StartedAt: t.startedAt,
			DurationMS: t.dur, TTFTMS: t.ttft, Model: m, Origin: origin, Ended: t.ended,
			PromptChars: t.promptChars, PromptFlags: t.promptFlags, SrcOff: src,
		})
	}

	for _, id := range p.toolOrder {
		t := p.tools[id]
		m, _, ctxOff := p.resolve(t.turn, t.off)
		src := max(t.off, t.outOff, ctxOff, base)
		if src < since {
			continue
		}
		emit(model.ToolCall{
			ID: "cx:tool:" + t.callID, SessionID: sid, TurnID: turnID(t.turn), TS: t.ts,
			Name: t.name, Kind: t.kind, Model: m, Origin: origin, OK: t.ok, DurationMS: t.dur,
			ResultChars: t.chars, InputHash: t.hash, Verify: t.verify,
			LinesAdded: t.added, LinesRemoved: t.removed, Exts: t.exts, GitCommit: t.commit, PRCreate: t.pr, SrcOff: src,
		})
	}

	for _, e := range p.events {
		src := max(e.off, base)
		if src < since {
			continue
		}
		emit(model.SessionEvent{ID: "cx:evt:" + raw + ":" + e.key, SessionID: sid, TS: e.ts, Kind: e.kind, Data: e.data, SrcOff: src})
	}

	// The changes build the history; the newest reading, when it repeats
	// the last change, still moves the snapshot's time forward.
	for _, r := range p.rates {
		if r.off >= since {
			emit(r.rl)
		}
	}
	for _, name := range []string{"primary", "secondary"} {
		if r := p.rate[name]; r != nil && r.off >= since && r.off != p.rates[p.kept[name]].off {
			emit(r.rl)
		}
	}
}

// changed reports whether reading b of a window says something a, the one
// kept before it, did not. Reset times within model.ResetSlack are the same.
func changed(a, b model.RateLimit) bool {
	d := a.ResetsAt - b.ResetsAt
	return a.UsedPercent != b.UsedPercent || a.WindowMinutes != b.WindowMinutes || d > model.ResetSlack || d < -model.ResetSlack
}

// resolve picks the turn_context that gives a record at pos its model: the
// latest one of the same turn at or before pos, else the first one of the
// same turn after pos, else the latest one of any turn before pos. ctxOff is
// the offset of the context used, so a record whose model comes from a later
// line is re-emitted when that line is new.
func (p *parser) resolve(turn string, pos int64) (mdl, effort string, ctxOff int64) {
	if idx := p.ctxByTurn[turn]; turn != "" && len(idx) > 0 {
		k := sort.Search(len(idx), func(i int) bool { return p.ctxs[idx[i]].off > pos })
		c := p.ctxs[idx[0]]
		if k > 0 {
			c = p.ctxs[idx[k-1]]
		}
		return c.model, c.effort, c.off
	}
	k := sort.Search(len(p.ctxs), func(i int) bool { return p.ctxs[i].off > pos })
	if k == 0 {
		return "unknown", "", 0
	}
	c := p.ctxs[k-1]
	return c.model, c.effort, c.off
}

// rawID is the session's raw ID, from session_meta or, failing that, from
// the file name rollout-YYYY-MM-DDTHH-MM-SS-<id>.jsonl.
func (p *parser) rawID() string {
	if p.meta != nil && p.meta.ID != "" {
		return p.meta.ID
	}
	stem := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(p.path), "rollout-"), zstdSuffix), ".jsonl")
	if len(stem) > 20 && stem[19] == '-' {
		return stem[20:]
	}
	return stem
}

// subagentOf reports whether source marks a subagent and returns its parent
// thread ID, which may be empty.
func subagentOf(source json.RawMessage) (string, bool) {
	if !isObject(source) {
		return "", false
	}
	var s map[string]json.RawMessage
	decode(source, &s)
	sub, ok := s["subagent"]
	if !ok {
		return "", false
	}
	var v struct {
		ThreadSpawn struct {
			ParentThreadID string `json:"parent_thread_id"`
		} `json:"thread_spawn"`
	}
	decode(sub, &v)
	return v.ThreadSpawn.ParentThreadID, true
}

// decode fills v from raw JSON that is known to be valid. A field whose JSON
// type does not match is left at its zero value, like a missing key.
func decode(raw []byte, v any) {
	if len(raw) == 0 {
		return
	}
	_ = json.Unmarshal(raw, v)
}

func isObject(raw []byte) bool {
	raw = trimSpace(raw)
	return len(raw) > 0 && raw[0] == '{'
}

func ptr[T any](v T) *T { return &v }
