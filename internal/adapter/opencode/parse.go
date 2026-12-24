package opencode

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/710leo/tokendot/internal/model"
)

// genMinTokens is the fewest output tokens a request needs to count toward
// generation speed, as for the other agents with recorded stream times.
const genMinTokens = 200

// reader reads the sessions of one database snapshot.
type reader struct {
	ctx     context.Context
	tx      *sql.Tx
	schema  schema
	path    string
	horizon int64 // 0 reads everything
	emit    func(model.Record)
	unknown map[string]int
}

type sessionRow struct {
	id, parent, dir, title, version string
	created, activity               int64
	model                           modelRef // the session's current model
}

func (r *reader) sessions() error {
	sc := r.schema
	q := `SELECT id, COALESCE(parent_id, ''), COALESCE(directory, ''), COALESCE(title, ''), COALESCE(version, ''),
		time_created, ` + sc.activity() + `, COALESCE(` + sc.col("model") + `, '') FROM session_v2`
	var args []any
	if r.horizon > 0 {
		q += " WHERE " + sc.activity() + " >= ?"
		args = append(args, r.horizon)
	}
	rows, err := r.tx.QueryContext(r.ctx, q+" ORDER BY time_created, id", args...)
	if err != nil {
		return fmt.Errorf("sessions: %w", err)
	}
	var list []sessionRow
	for rows.Next() {
		var s sessionRow
		var ref string
		if err := rows.Scan(&s.id, &s.parent, &s.dir, &s.title, &s.version, &s.created, &s.activity, &ref); err != nil {
			rows.Close()
			return fmt.Errorf("sessions: %w", err)
		}
		_ = json.Unmarshal([]byte(ref), &s.model)
		list = append(list, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("sessions: %w", err)
	}
	for _, s := range list {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if err := r.session(s); err != nil {
			return fmt.Errorf("session %s: %w", s.id, err)
		}
	}
	return nil
}

func (r *reader) session(s sessionRow) error {
	after := int64(-1)
	if r.horizon > 0 {
		first, ok, err := r.firstChanged(s.id)
		if err != nil {
			return err
		}
		if !ok {
			r.emit(sessionRecord(s, r.path, s.created))
			return nil
		}
		// A turn ends at an idle message, so reading from the last one
		// before the change rebuilds the turns it touched.
		var idle sql.NullInt64
		err = r.tx.QueryRowContext(r.ctx, `SELECT MAX(seq) FROM session_message
			WHERE session_id = ? AND type = 'idle' AND seq < ?`, s.id, first).Scan(&idle)
		if err != nil {
			return err
		}
		if idle.Valid {
			after = idle.Int64
		}
	}
	msgs, err := readMessages(r.ctx, r.tx, r.schema, s.id, after, false)
	if err != nil {
		return err
	}
	setBounds(msgs, s.activity)
	p := newParser(s, r.path, r.emit, r.unknown)
	for _, m := range msgs {
		p.message(m)
	}
	p.finish()
	return nil
}

// firstChanged returns the seq of the session's first message that changed
// since the horizon.
func (r *reader) firstChanged(id string) (int64, bool, error) {
	var first sql.NullInt64
	err := r.tx.QueryRowContext(r.ctx, `SELECT MIN(seq) FROM session_message
		WHERE session_id = ?1 AND (time_updated >= ?2 OR time_created >= ?2)`, id, r.horizon).Scan(&first)
	if err != nil {
		return 0, false, err
	}
	if r.schema.parts {
		var part sql.NullInt64
		err := r.tx.QueryRowContext(r.ctx, `SELECT MIN(m.seq) FROM session_part p
			JOIN session_message m ON m.id = p.message_id
			WHERE p.session_id = ?1 AND p.time_updated >= ?2`, id, r.horizon).Scan(&part)
		if err != nil {
			return 0, false, err
		}
		if part.Valid && (!first.Valid || part.Int64 < first.Int64) {
			first = part
		}
	}
	return first.Int64, first.Valid, nil
}

// readMessages reads a session's messages after seq, in order, with the
// content of their session_part rows.
func readMessages(ctx context.Context, tx *sql.Tx, sc schema, sessionID string, after int64, keepText bool) ([]*message, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, type, seq, time_created, time_updated, data FROM session_message
		WHERE session_id = ? AND seq > ? ORDER BY seq`, sessionID, after)
	if err != nil {
		return nil, fmt.Errorf("messages: %w", err)
	}
	var msgs []*message
	byID := map[string]*message{}
	for rows.Next() {
		var id, typ string
		var seq, created, updated int64
		var data []byte
		if err := rows.Scan(&id, &typ, &seq, &created, &updated, &data); err != nil {
			rows.Close()
			return nil, fmt.Errorf("messages: %w", err)
		}
		m := decodeMessage(id, typ, seq, created, updated, data, keepText)
		msgs = append(msgs, m)
		byID[id] = m
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("messages: %w", err)
	}
	if !sc.parts {
		return msgs, nil
	}
	rows, err = tx.QueryContext(ctx, `SELECT message_id, time_created, data FROM session_part
		WHERE session_id = ?1 AND message_id IN (
			SELECT id FROM session_message WHERE session_id = ?1 AND seq > ?2 AND type = 'assistant')
		ORDER BY message_id, ordinal`, sessionID, after)
	if err != nil {
		return nil, fmt.Errorf("parts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var created int64
		var data []byte
		if err := rows.Scan(&id, &created, &data); err != nil {
			return nil, fmt.Errorf("parts: %w", err)
		}
		if m := byID[id]; m != nil {
			m.parts.add(data, created, keepText)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("parts: %w", err)
	}
	return msgs, nil
}

// defaultTitle is the placeholder OpenCode 1.x gave a session until it named it.
var defaultTitle = regexp.MustCompile(`^(New|Child) session - \d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z$`)

func sessionRecord(s sessionRow, path string, lastAt int64) model.Session {
	sess := model.Session{
		ID:         sessionID(s.id),
		Agent:      model.AgentOpenCode,
		Cwd:        filepath.FromSlash(s.dir),
		CLIVersion: s.version,
		StartedAt:  s.created,
		LastAt:     max(lastAt, s.created),
		FilePath:   path,
	}
	if s.parent != "" {
		sess.ParentID = sessionID(s.parent)
	}
	if !defaultTitle.MatchString(s.title) {
		sess.Title = s.title
	}
	return sess
}

func sessionID(raw string) string        { return model.AgentOpenCode + ":" + raw }
func turnID(msgID string) string         { return "oc:t:" + msgID }
func requestID(msgID string) string      { return "oc:r:" + msgID }
func toolID(msgID, callID string) string { return "oc:tool:" + msgID + "/" + callID }

// ---------------------------------------------------------------- parser

type turnState struct {
	rec      model.Turn
	lastStep *message // the turn's last assistant message
	lastAt   int64
	legacy   bool // in a session that OpenCode 1.x started
	// interrupted is set once an interrupt event was emitted for the turn.
	interrupted bool
}

// takes reports whether a prompt joins the turn: OpenCode 2 adds a prompt
// sent while the agent is busy to the running turn. That is before the
// turn's last step ended, or after a step that called tools, when the loop
// goes on. Sessions moved from 1.x have no such prompts.
func (t *turnState) takes(m *message) bool {
	s := t.lastStep
	if s == nil {
		return !t.legacy
	}
	done := s.done()
	if done == 0 || int64(m.env.Time.Created) < done {
		return true
	}
	return s.streams() && s.env.Error == nil && s.env.Finish == "tool-calls"
}

// loopDone reports whether the agent loop had stopped after the turn's last
// step.
func (t *turnState) loopDone() bool {
	s := t.lastStep
	switch {
	case s == nil:
		return t.legacy
	case s.env.Error != nil:
		return true
	case s.done() == 0:
		return false
	}
	return s.env.Finish != "tool-calls" || !s.streams()
}

func (t *turnState) lastAborted() bool {
	return t.lastStep != nil && t.lastStep.env.Error != nil && t.lastStep.env.Error.Type == "aborted"
}

// parser turns one session's messages into records. It keeps no text.
type parser struct {
	sess      sessionRow
	sid       string
	path      string
	sub       bool
	oldTokens bool // started by OpenCode before 1.3.16
	legacy    bool // started by OpenCode 1.x
	emit      func(model.Record)
	unknown   map[string]int

	turn   *turnState
	turns  []*turnState
	lastAt int64
	// waking is a synthetic message outside a turn. It starts the turn of
	// the step it wakes; a fork's notice wakes none, and a prompt after it
	// starts its own turn.
	waking *message
	// texts collects each turn's prompt and reply when reading for display.
	texts map[string]TurnText
}

func newParser(s sessionRow, path string, emit func(model.Record), unknown map[string]int) *parser {
	return &parser{
		sess: s, sid: sessionID(s.id), path: path, sub: s.parent != "",
		oldTokens: versionBefore(s.version, 1, 3, 16),
		legacy:    versionBefore(s.version, 2, 0, 0),
		emit:      emit, unknown: unknown,
	}
}

func (p *parser) message(m *message) {
	if m.forkCopy() {
		return // the parent session's history, stored there
	}
	if m.parseErr {
		p.unknown["invalid-json"]++
		return
	}
	p.lastAt = max(p.lastAt, m.end())
	switch m.typ {
	case "user":
		p.waking = nil
		if p.turn == nil || !p.turn.takes(m) {
			p.closeTurn()
			p.openTurn(m, p.promptOrigin())
			p.turn.rec.PromptChars = utf8.RuneCountInString(m.env.Text)
			p.turn.rec.PromptFlags = userFlags(m.env)
		}
	case "synthetic":
		if p.turn == nil && p.waking == nil {
			p.waking = m
		}
	case "assistant":
		if p.turn == nil {
			start := m
			if p.waking != nil {
				start = p.waking
			}
			p.openTurn(start, p.otherOrigin())
		}
		p.waking = nil
		p.step(m)
	case "compaction":
		p.compaction(m)
	case "idle":
		p.waking = nil
		p.idle(m)
	case "system", "skill", "shell", "agent-switched", "model-switched", "location-switched":
	default:
		p.unknown[m.typ]++
		return
	}
	if p.turn != nil {
		p.turn.lastAt = max(p.turn.lastAt, m.end())
		p.turn.rec.SrcOff = max(p.turn.rec.SrcOff, m.seq)
		if p.texts != nil {
			p.keepText(m)
		}
	}
}

func (p *parser) keepText(m *message) {
	id := p.turn.rec.ID
	text := p.texts[id]
	switch m.typ {
	case "user":
		if id == turnID(m.id) {
			text.Prompt = m.prompt
		}
	case "assistant":
		if reply := m.content().text; reply != "" {
			text.Reply = reply
		}
	}
	p.texts[id] = text
}

func (p *parser) promptOrigin() model.Origin {
	if p.sub {
		return model.OriginSubagent
	}
	return model.OriginHuman
}

// otherOrigin is the origin of work that no prompt started: background
// jobs reporting back, or a loop resumed without one.
func (p *parser) otherOrigin() model.Origin {
	if p.sub {
		return model.OriginSubagent
	}
	return model.OriginAutomation
}

func (p *parser) origin() model.Origin {
	if p.turn != nil {
		return p.turn.rec.Origin
	}
	return p.promptOrigin()
}

func (p *parser) turnID() string {
	if p.turn != nil {
		return p.turn.rec.ID
	}
	return ""
}

func (p *parser) openTurn(m *message, origin model.Origin) {
	start := int64(m.env.Time.Created)
	t := &turnState{rec: model.Turn{
		ID: turnID(m.id), SessionID: p.sid, Agent: model.AgentOpenCode,
		StartedAt: start, Origin: origin, Ended: model.TurnOpen, SrcOff: m.seq,
	}, lastAt: start, legacy: p.legacy}
	p.turn = t
	p.turns = append(p.turns, t)
}

// closeTurn ends the open turn without an idle message: data moved from
// OpenCode 1.x, or a new prompt after the loop stopped.
func (p *parser) closeTurn() {
	t := p.turn
	if t == nil {
		return
	}
	p.turn = nil
	if !t.loopDone() {
		return // never finished; it stays open
	}
	t.rec.Ended = model.TurnCompleted
	if t.lastAborted() {
		t.rec.Ended = model.TurnInterrupted
	}
	if t.lastAt >= t.rec.StartedAt {
		d := t.lastAt - t.rec.StartedAt
		t.rec.DurationMS = &d
	}
}

func (p *parser) idle(m *message) {
	t := p.turn
	if t == nil {
		return
	}
	p.turn = nil
	end := int64(m.env.Time.Created)
	t.rec.Ended = model.TurnCompleted
	if m.env.Outcome == "interrupted" {
		t.rec.Ended = model.TurnInterrupted
		if !t.interrupted {
			p.interrupt("oc:ev:"+m.id, end, m.seq, t.lastStep != nil && duringTool(t.lastStep))
			t.interrupted = true
		}
	}
	if end >= t.rec.StartedAt {
		d := end - t.rec.StartedAt
		t.rec.DurationMS = &d
	}
	t.rec.SrcOff = max(t.rec.SrcOff, m.seq)
}

func (p *parser) interrupt(id string, ts, seq int64, tool bool) {
	data, _ := json.Marshal(map[string]bool{"during_tool": tool})
	p.emit(model.SessionEvent{ID: id, SessionID: p.sid, TS: ts, Kind: model.EventInterrupt, Data: string(data), SrcOff: seq})
}

// duringTool reports whether a step was stopped while one of its tools ran.
func duringTool(m *message) bool {
	c := m.content()
	for _, t := range c.tools {
		if t.status == "running" || t.status == "streaming" || t.stopped() {
			return true
		}
	}
	return false
}

func (p *parser) step(m *message) {
	t := p.turn
	t.lastStep = m
	ref := modelRef{}
	if m.env.Model != nil {
		ref = *m.env.Model
	}
	name := normModel(ref.ID)
	if t.rec.Model == "" {
		t.rec.Model = name
	}
	aborted := m.env.Error != nil && m.env.Error.Type == "aborted"
	c := m.content()
	if aborted && !t.interrupted {
		ts := m.end()
		p.interrupt("oc:ev:"+m.id+":int", ts, m.seq, duringTool(m))
		t.interrupted = true
	}
	if m.env.Tokens != nil || (m.env.Error != nil && !aborted) {
		p.emit(p.request(m, ref, c))
	}
	for _, tl := range c.tools {
		if tc, ok := p.toolCall(m, tl, name); ok {
			p.emit(tc)
		}
	}
}

func (p *parser) request(m *message, ref modelRef, c content) model.Request {
	e := m.env
	r := model.Request{
		ID: requestID(m.id), SessionID: p.sid, TurnID: p.turnID(), Agent: model.AgentOpenCode,
		Model: normModel(ref.ID), Origin: p.origin(), Kind: model.KindMessage, SrcOff: m.seq,
	}
	if ref.Variant != "" && ref.Variant != "default" {
		r.Effort = ref.Variant
	}
	if u := e.Tokens; u != nil {
		r.InputTokens = int64(u.Input)
		r.CacheReadTokens = int64(u.Cache.Read)
		r.CacheWriteTokens = int64(u.Cache.Write)
		r.ReasoningTokens = int64(u.Reasoning)
		r.OutputTokens = int64(u.Output)
		if !p.outputHasReasoning(m, ref) {
			r.OutputTokens += r.ReasoningTokens
		}
	}
	if e.Error != nil && e.Error.Type != "aborted" {
		r.ErrorType = classify(e.Error)
		r.ErrorStatus = e.Error.Status
	}

	created := int64(e.Time.Created)
	end := int64(e.Time.Streamed)
	if end == 0 {
		// Before OpenCode recorded when the response ended: a step's tools
		// were called as the response streamed, and completed waits for them.
		for _, t := range c.tools {
			end = max(end, t.created)
		}
		if done := m.done(); end == 0 || (done > 0 && end > done) {
			end = done
		}
	}
	if end < created {
		end = created
	}
	r.TS = end
	r.StartedAt = created
	if created > 0 {
		d := end - created
		r.DurationMS = &d
	}
	if first := int64(e.Time.FirstToken); first >= created && created > 0 {
		ttft := first - created
		r.TTFTMS = &ttft
		if streamed := int64(e.Time.Streamed); streamed > first && r.OutputTokens >= genMinTokens {
			gt, gm := r.OutputTokens-1, streamed-first
			r.GenTokens, r.GenMS = &gt, &gm
		}
	}
	r.ThinkingMS = c.thinking()
	return r
}

// outputHasReasoning reports whether a message's output count already
// includes its reasoning tokens. OpenCode counts them apart since 1.3.16;
// before that, OpenAI models' output included them and Google's did not.
// Sessions moved from 1.x keep their counts as recorded.
func (p *parser) outputHasReasoning(m *message, ref modelRef) bool {
	u := m.env.Tokens
	switch {
	case !p.oldTokens, u.Reasoning == 0, m.env.Time.FirstToken > 0, m.env.Time.Streamed > 0:
		return false
	case u.Reasoning > u.Output, strings.HasPrefix(ref.ProviderID, "google"):
		return false
	}
	return true
}

func (p *parser) compaction(m *message) {
	e := m.env
	ts := m.end()
	if e.Status == "completed" {
		data := map[string]any{"trigger": e.Reason}
		if e.Tokens != nil {
			data["pre_tokens"] = int64(e.Tokens.Input) + int64(e.Tokens.Cache.Read) + int64(e.Tokens.Cache.Write)
		}
		raw, _ := json.Marshal(data)
		p.emit(model.SessionEvent{ID: "oc:ev:" + m.id, SessionID: p.sid, TS: ts, Kind: model.EventCompaction, Data: string(raw), SrcOff: m.seq})
	}
	if e.Tokens == nil || e.Status == "running" {
		return
	}
	// Compactions before OpenCode recorded their model used the session's.
	ref := p.sess.model
	if e.Model != nil {
		ref = *e.Model
	}
	r := model.Request{
		ID: requestID(m.id), SessionID: p.sid, TurnID: p.turnID(), Agent: model.AgentOpenCode, TS: ts,
		Model: normModel(ref.ID), Origin: p.origin(), Kind: model.KindMessage, SrcOff: m.seq,
		InputTokens: int64(e.Tokens.Input), CacheReadTokens: int64(e.Tokens.Cache.Read),
		CacheWriteTokens: int64(e.Tokens.Cache.Write), ReasoningTokens: int64(e.Tokens.Reasoning),
		OutputTokens: int64(e.Tokens.Output) + int64(e.Tokens.Reasoning),
	}
	if ref.Variant != "" && ref.Variant != "default" {
		r.Effort = ref.Variant
	}
	if created := int64(e.Time.Created); created > 0 && ts >= created {
		r.StartedAt = created
		d := ts - created
		r.DurationMS = &d
	}
	if e.Error != nil {
		r.ErrorType = classify(e.Error)
		r.ErrorStatus = e.Error.Status
	}
	p.emit(r)
}

func (p *parser) toolCall(m *message, t tool, modelName string) (model.ToolCall, bool) {
	switch t.status {
	case "running", "completed", "error":
	default:
		return model.ToolCall{}, false // still streaming its input
	}
	tc := model.ToolCall{
		ID: toolID(m.id, t.id), SessionID: p.sid, TurnID: p.turnID(), TS: t.created,
		Name: t.name, Kind: toolKind(t.name), Model: modelName, Origin: p.origin(),
		ResultChars: t.resultChars, SrcOff: m.seq,
	}
	if t.ran > 0 {
		tc.TS = t.ran
	}
	if tc.TS == 0 {
		tc.TS = int64(m.env.Time.Created)
	}
	switch t.status {
	case "completed":
		// A shell command that exits non-zero still completes its call.
		ok := tc.Kind != model.ToolExec || t.meta.exit == nil || *t.meta.exit == 0
		tc.OK = &ok
	case "error":
		if !t.stopped() {
			ok := false
			tc.OK = &ok
		}
	}
	if t.status != "running" && t.completed >= tc.TS && tc.TS > 0 {
		d := t.completed - tc.TS
		tc.DurationMS = &d
	}
	if len(t.input) > 0 {
		tc.InputHash = inputHash(t.name, t.input)
	}
	if cmd := execCommand(tc.Kind, t.input); cmd != "" {
		tc.Verify, tc.GitCommit, tc.PRCreate = verify(cmd), gitCommit(cmd), prCreate(cmd)
	}
	if tc.Kind == model.ToolEdit {
		tc.Exts = model.EditExts(t.input)
	}
	if t.status == "completed" {
		if added, removed, ok := editLines(t.name, t.input); ok && added+removed > 0 {
			tc.LinesAdded, tc.LinesRemoved = &added, &removed
		}
	}
	return tc, true
}

func (p *parser) finish() {
	if t := p.turn; t != nil && t.loopDone() {
		p.closeTurn()
	}
	for _, t := range p.turns {
		p.emit(t.rec)
	}
	p.emit(sessionRecord(p.sess, p.path, p.lastAt))
}

// ---------------------------------------------------------------- helpers

func userFlags(e envelope) int {
	image, file := false, false
	for _, f := range e.Files {
		if strings.HasPrefix(f.Mime, "image/") {
			image = true
		} else {
			file = true
		}
	}
	flags := promptFlags(e.Text, image)
	if file {
		flags |= model.PromptHasPath
	}
	if len(e.Skills) > 0 {
		flags |= model.PromptIsCommand
	}
	return flags
}

// classify maps OpenCode's error types to the store's.
func classify(e *failure) string {
	t := e.Type
	switch {
	case strings.Contains(t, "limit") || strings.HasSuffix(t, ".quota"):
		return model.ErrRateLimit
	case strings.HasSuffix(t, ".auth") || t == "provider.go-access":
		return model.ErrAuth
	case t == "provider.internal" || t == "provider.transport" || t == "provider.timeout":
		return model.ErrServerError
	}
	switch s := e.Status; {
	case s == 429:
		return model.ErrRateLimit
	case s == 401 || s == 403:
		return model.ErrAuth
	case s >= 500:
		return model.ErrServerError
	}
	return model.ErrOther
}

var (
	bedrockSuffix = regexp.MustCompile(`-v\d+(:\d+)?$`)
	dottedVersion = regexp.MustCompile(`(\d)\.(\d)`)
)

// normModel gives a model the name the price list and the other agents use:
// without a provider prefix ("anthropic/claude-sonnet-4.5" on OpenRouter),
// a Bedrock region and suffix, or a Vertex "@" date, and with Claude's
// version written with dashes.
func normModel(id string) string {
	name := id
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	if i := strings.Index(name, "anthropic.claude-"); i >= 0 {
		name = bedrockSuffix.ReplaceAllString(name[i+len("anthropic."):], "")
	}
	if strings.HasPrefix(name, "claude-") {
		name = strings.Replace(name, "@", "-", 1)
		name = dottedVersion.ReplaceAllString(name, "$1-$2")
	}
	return name
}

// versionBefore reports whether an OpenCode version is older than
// major.minor.patch. A version it cannot read counts as new.
func versionBefore(v string, major, minor, patch int) bool {
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return false
	}
	var n [3]int
	for i, s := range parts {
		x, err := strconv.Atoi(s)
		if err != nil {
			return false
		}
		n[i] = x
	}
	want := [3]int{major, minor, patch}
	for i := range n {
		if n[i] != want[i] {
			return n[i] < want[i]
		}
	}
	return false
}
