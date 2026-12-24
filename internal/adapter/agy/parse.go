package agy

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/710leo/tokendot/internal/model"
)

const (
	userInput       = 14
	plannerResponse = 15
	statusDone      = 3
	statusCanceled  = 6
	statusError     = 7
	statusInterrupt = 12
	genMinTokens    = 200
)

type step struct {
	index                      int64
	typ, status                int
	key                        string
	created, started, finished int64
	completed, source          int64
	modelID                    int64
	promptChars                int
	toolID, tool               string
	inputHash                  string
	exts                       string // of the files an edit names
	added, removed             *int   // lines an edit changes, nil when unknown
	usage                      usage
	retries                    []usage
	turn                       *model.Turn
	label                      label
}

type generation struct {
	index, modelID      int64
	start, ttft, stream int64
	indices             []int64
	label               label
	usage               usage
	retries             []usage
}

type parser struct {
	session model.Session
	firstAt int64
	unknown map[string]int
	steps   []*step
	gens    []generation
	models  map[int64]label
}

func (p *parser) readTrajectory(m message) {
	p.session.StartedAt = m.sub(2).millis()
	p.session.Cwd = filePath(m.sub(1).text(1))
	if p.session.Cwd == "" {
		p.session.Cwd = filePath(m.text(7))
	}
	raw := strings.TrimPrefix(p.session.ID, "agy:")
	if parent := m.text(5); conversationID.MatchString(parent) && parent != raw {
		if root := m.text(6); conversationID.MatchString(root) && root != raw {
			parent = root
		}
		p.session.ParentID = "agy:" + parent
	}
	p.session.Title = m.sub(8).text(1) // name of a subagent, when present
}

// The source reference keeps the identity of a step copied into a fork.
func stepKey(sessionID string, index int64, metadata message) string {
	source := metadata.sub(20)
	if raw := source.text(4); conversationID.MatchString(raw) {
		sessionID, index = "agy:"+raw, source.integer(2)
	}
	return sessionID + ":" + strconv.FormatInt(index, 10)
}

func (p *parser) readSteps(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT idx, step_type, status, metadata,
		CASE WHEN step_type = 14 AND step_format = 0 THEN step_payload END FROM steps ORDER BY idx`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var st step
		var meta, payload []byte
		if err := rows.Scan(&st.index, &st.typ, &st.status, &meta, &payload); err != nil {
			return err
		}
		m := decode(meta)
		if len(meta) > 0 && m == nil {
			p.unknown["malformed_step_metadata"]++
			continue
		}
		st.key = stepKey(p.session.ID, st.index, m)
		st.created, st.started = m.sub(1).millis(), m.sub(32).millis()
		st.finished, st.completed = m.sub(7).millis(), m.sub(8).millis()
		st.source = m.integer(3)
		st.modelID = m.integer(11)
		tool := m.sub(4)
		st.toolID, st.tool = tool.text(1), tool.text(2)
		if args := tool.bytes(3); len(args) > 0 {
			hash := sha256.Sum256(args)
			st.inputHash = hex.EncodeToString(hash[:])
			if toolKind(st.tool) == model.ToolEdit {
				st.exts = model.EditExts(args)
				st.added, st.removed = editLines(args)
			}
		}
		st.usage = readUsage(m.sub(9))
		st.retries = retries(m, 28, st.usage)
		info := m.sub(24)
		st.label = modelLabel(firstText(info.text(12), info.text(8)), info.text(20))
		if len(payload) > 0 {
			st.promptChars = utf8.RuneCountInString(promptText(decode(payload)))
		}
		p.steps = append(p.steps, &st)
	}
	return rows.Err()
}

func (p *parser) readGenerations(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "SELECT idx, data FROM gen_metadata ORDER BY idx")
	if err != nil {
		return err
	}
	defer rows.Close()
	p.models = map[int64]label{}
	for rows.Next() {
		var g generation
		var blob []byte
		if err := rows.Scan(&g.index, &blob); err != nil {
			return err
		}
		m := decode(blob)
		chat := m.sub(1)
		if chat == nil {
			if len(blob) > 0 {
				p.unknown["unknown_generation_metadata"]++
			}
			continue
		}
		g.indices = m.indices(2)
		g.usage = readUsage(chat.sub(4))
		g.retries = retries(chat, 17, g.usage)
		g.modelID = firstNumber(g.usage.modelID, chat.integer(3))
		g.label = modelLabel(chat.text(19), chat.text(21))
		g.start = chat.sub(9).sub(4).millis()
		g.ttft, g.stream = chat.sub(11).millis(), chat.sub(12).millis()
		if g.modelID != 0 && g.label.name != "" {
			p.models[g.modelID] = g.label
		}
		p.gens = append(p.gens, g)
	}
	return rows.Err()
}

func firstText(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func firstNumber(values ...int64) int64 {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}

func (p *parser) origin(st *step) model.Origin {
	if p.session.ParentID != "" {
		return model.OriginSubagent
	}
	if st != nil && st.turn != nil {
		return st.turn.Origin
	}
	if st != nil && st.source == 6 { // CORTEX_STEP_SOURCE_SYSTEM_SDK
		return model.OriginAutomation
	}
	return model.OriginHuman
}

func (p *parser) finish(ctx context.Context, emit func(model.Record)) {
	if len(p.steps) == 0 && len(p.gens) == 0 {
		return
	}
	steps, turns := p.linkTurns()
	stepsByRequest := map[string]*step{}
	for _, st := range p.steps {
		for _, key := range st.usage.keys() {
			stepsByRequest[key] = st
		}
	}
	var requests []model.Request
	seen := map[string]bool{}
	add := func(u usage, keys []string, st *step, g generation, retry bool) {
		if !u.nonzero() {
			return
		}
		duplicate := false
		for _, key := range keys {
			duplicate = duplicate || seen[key]
		}
		if !duplicate {
			req, ok := p.request(u, keys[0], st, g, retry)
			if !ok {
				return
			}
			requests = append(requests, req)
		}
		for _, key := range keys {
			seen[key] = true
		}
	}
	for _, g := range p.gens {
		st := g.linkedStep(steps, stepsByRequest)
		base := "agy:r:" + p.session.ID + ":gen:" + strconv.FormatInt(g.index, 10)
		keys := g.usage.keys()
		if st != nil && st.usage.nonzero() && st.usage.sameAttempt(g.usage) {
			base = "agy:r:" + st.key
			keys = append(keys, requestKeys(st.usage, base)...)
		}
		if len(keys) == 0 {
			keys = []string{base}
		}
		add(g.usage, keys, st, g, false)
		for i, u := range g.retries {
			key := fmt.Sprintf("%s:retry:%d", base, i)
			add(u, requestKeys(u, key), st, g, true)
		}
	}
	// Some generations, including checkpoint summaries, only have usage in
	// the step. Rows mirrored in gen_metadata share the same request ID.
	for _, st := range p.steps {
		base := "agy:r:" + st.key
		g := generation{modelID: st.usage.modelID, label: st.label}
		add(st.usage, requestKeys(st.usage, base), st, g, false)
		for i, u := range st.retries {
			key := fmt.Sprintf("%s:retry:%d", base, i)
			add(u, requestKeys(u, key), st, g, true)
		}
	}
	p.session.StartedAt = firstNumber(p.session.StartedAt, p.firstAt)
	if p.session.StartedAt == 0 {
		return
	}
	if title := sessionTitle(ctx, p.session.FilePath, strings.TrimPrefix(p.session.ID, "agy:")); title != "" {
		p.session.Title = title
	}
	emit(p.session)
	for _, t := range turns {
		emit(*t)
	}
	for _, r := range requests {
		emit(r)
	}
	for _, st := range p.steps {
		if t, ok := p.toolCall(st); ok {
			emit(t)
		}
	}
}

func requestKeys(u usage, fallback string) []string {
	keys := u.keys()
	if len(keys) == 0 {
		return []string{fallback}
	}
	return keys
}

func (g generation) linkedStep(steps map[int64]*step, byRequest map[string]*step) *step {
	for _, key := range g.usage.keys() {
		if match := byRequest[key]; match != nil {
			return match
		}
	}
	var fallback *step
	for _, index := range g.indices {
		st := steps[index]
		if st == nil {
			continue
		}
		if st.usage.nonzero() && g.usage.sameAttempt(st.usage) {
			return st
		}
		if fallback == nil || (fallback.typ != plannerResponse && st.typ == plannerResponse) {
			fallback = st
		}
	}
	return fallback
}

func (p *parser) request(u usage, id string, st *step, g generation, retry bool) (model.Request, bool) {
	l := p.labelFor(u, g.modelID, g.label)
	r := model.Request{
		ID: id, SessionID: p.session.ID, Agent: model.AgentAgy, Origin: p.origin(st),
		Kind: model.KindMessage, Model: l.name, Effort: l.effort,
		InputTokens: u.input, OutputTokens: u.output, CacheReadTokens: u.read,
		CacheWriteTokens: u.write, ReasoningTokens: u.think,
	}
	if st != nil {
		r.TS = firstNumber(st.finished, st.completed, st.created)
		if st.turn != nil {
			r.TurnID = st.turn.ID
			if st.typ == plannerResponse && !retry {
				st.turn.Model = l.name
			}
		}
	}
	dur := g.ttft + g.stream
	if r.TS == 0 && g.start > 0 {
		r.TS = g.start + dur
	}
	timed := r.TS != 0
	r.TS = firstNumber(r.TS, p.session.StartedAt, p.firstAt)
	if r.TS == 0 {
		p.unknown["undated_usage"]++
		return model.Request{}, false
	}
	p.noteTime(r.TS)
	if retry {
		return r, true
	}
	if g.ttft > 0 {
		r.TTFTMS = &g.ttft
	}
	if g.stream > 0 && u.output >= genMinTokens {
		tokens := u.output - 1
		r.GenTokens, r.GenMS = &tokens, &g.stream
	}
	if timed && g.ttft > 0 && g.stream > 0 && dur < r.TS {
		r.DurationMS = &dur
		r.StartedAt = r.TS - dur
	} else if timed && st != nil && st.usage.nonzero() && st.started > 0 && r.TS > st.started {
		dur := r.TS - st.started
		r.DurationMS, r.StartedAt = &dur, st.started
	}
	return r, true
}

func (p *parser) noteTime(ts int64) {
	if ts > 0 && (p.firstAt == 0 || ts < p.firstAt) {
		p.firstAt = ts
	}
	p.session.LastAt = max(p.session.LastAt, ts)
}
