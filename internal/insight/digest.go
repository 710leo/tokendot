package insight

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/transcript"
)

// Digest limits, docs/implementation-plan.md §14.3.
const (
	maxPromptChars = 600
	maxLastChars   = 300
	maxTurnsListed = 24 // beyond this, keep the first and last 12
	maxDigestChars = 8000
	maxEventTurns  = 20 // turn numbers listed per event kind
)

// digest is what is sent to the model for one session.
type digest struct {
	text     string
	redacted int
	// prompts holds the user prompts exactly as they appear in text. The
	// model's quotes must come from these.
	prompts []string
}

// digestCache keeps built digests so that the status estimate, which reads
// raw files, does not rebuild them on every poll. An entry is valid while the
// session and its file are unchanged.
type digestCache struct {
	mu sync.Mutex
	m  map[string]digestEntry
}

type digestEntry struct {
	lastAt, size, mtime int64
	tz                  string
	d                   digest
}

const digestCacheMax = 256

func (c *digestCache) get(id string, k digestEntry) (digest, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[id]
	if !ok || e.lastAt != k.lastAt || e.size != k.size || e.mtime != k.mtime || e.tz != k.tz {
		return digest{}, false
	}
	return e.d, true
}

func (c *digestCache) put(id string, e digestEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil || len(c.m) >= digestCacheMax {
		c.m = map[string]digestEntry{}
	}
	c.m[id] = e
}

type digestTurn struct {
	id       string
	started  int64
	duration *int64
	origin   string
	ended    string
}

type toolStats struct {
	total, verify, failed int
	byKind                map[string]int
}

// toolKinds is the order kinds are listed in a digest line.
var toolKinds = []string{model.ToolRead, model.ToolSearch, model.ToolEdit, model.ToolExec, model.ToolWeb, model.ToolAgent, model.ToolMCP, model.ToolOther}

// buildDigest assembles the digest of one top-level session: its structure
// from the database, its text from the raw session file.
func (e *Engine) buildDigest(ctx context.Context, sessions map[string]*sessionRow, s *sessionRow, loc *time.Location) (digest, error) {
	key := digestEntry{lastAt: s.lastAt, size: -1, tz: loc.String()}
	if fi, err := os.Stat(s.filePath); err == nil {
		key.size, key.mtime = fi.Size(), fi.ModTime().UnixNano()
	}
	if d, ok := e.digests.get(s.id, key); ok {
		return d, nil
	}

	q := querier{e.store.Reader()}
	var turns []digestTurn
	err := q.each(ctx, `SELECT id, started_at, duration_ms, origin, ended FROM turns WHERE session_id = ? ORDER BY started_at, id`,
		[]any{s.id}, func(scan func(...any) error) error {
			var t digestTurn
			var dur sql.NullInt64
			if err := scan(&t.id, &t.started, &dur, &t.origin, &t.ended); err != nil {
				return err
			}
			if dur.Valid {
				t.duration = &dur.Int64
			}
			turns = append(turns, t)
			return nil
		})
	if err != nil {
		return digest{}, err
	}
	tools := map[string]*toolStats{}
	err = q.each(ctx, `SELECT turn_id, kind, COUNT(*), SUM(CASE WHEN ok = 0 THEN 1 ELSE 0 END), SUM(verify)
		FROM tool_calls WHERE session_id = ? AND turn_id IS NOT NULL GROUP BY turn_id, kind`,
		[]any{s.id}, func(scan func(...any) error) error {
			var turn, kind string
			var n, failed, verify int
			if err := scan(&turn, &kind, &n, &failed, &verify); err != nil {
				return err
			}
			ts := tools[turn]
			if ts == nil {
				ts = &toolStats{byKind: map[string]int{}}
				tools[turn] = ts
			}
			ts.total += n
			ts.failed += failed
			ts.verify += verify
			ts.byKind[kind] += n
			return nil
		})
	if err != nil {
		return digest{}, err
	}
	type event struct {
		ts   int64
		kind string
	}
	var events []event
	err = q.each(ctx, `SELECT ts, kind FROM session_events WHERE session_id = ? AND kind IN ('compaction', 'interrupt') ORDER BY ts, id`,
		[]any{s.id}, func(scan func(...any) error) error {
			var ev event
			if err := scan(&ev.ts, &ev.kind); err != nil {
				return err
			}
			events = append(events, ev)
			return nil
		})
	if err != nil {
		return digest{}, err
	}
	ids := family(sessions, s.id)
	var cost float64
	err = q.each(ctx, `SELECT COALESCE(SUM(cost_usd), 0) FROM requests WHERE session_id IN (?`+strings.Repeat(", ?", len(ids)-1)+`)`,
		anys(ids), func(scan func(...any) error) error { return scan(&cost) })
	if err != nil {
		return digest{}, err
	}

	turnIDs := make([]string, len(turns))
	for i, t := range turns {
		turnIDs[i] = t.id
	}
	texts, err := transcript.TurnTexts(s.agent, s.filePath, turnIDs)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		e.log.Debug("insight: reading session text", "session", s.id, "err", err)
	}

	d := assembleDigest(s, turns, tools, texts, loc, cost, func(add func(ts int64, kind string)) {
		for _, ev := range events {
			add(ev.ts, ev.kind)
		}
	})
	e.digests.put(s.id, digestEntry{lastAt: key.lastAt, size: key.size, mtime: key.mtime, tz: key.tz, d: d})
	return d, nil
}

func anys(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// assembleDigest renders the digest text. Only human turns are listed; the
// automation turns between them are merged into a count.
func assembleDigest(s *sessionRow, turns []digestTurn, tools map[string]*toolStats, texts map[string]transcript.TurnText,
	loc *time.Location, cost float64, events func(add func(ts int64, kind string))) digest {
	d := digest{}
	clean := func(text string, limit int) string {
		text, n := transcript.Redact(text)
		d.redacted += n
		return truncate(strings.Join(strings.Fields(text), " "), limit)
	}

	type block struct {
		lines  []string
		prompt string
	}
	var blocks []block
	var humanStarts []int64
	var lead []string // automation before the first human turn
	autoTurns, autoTools := 0, 0
	flushAuto := func() {
		if autoTurns == 0 {
			return
		}
		noun := "turns"
		if autoTurns == 1 {
			noun = "turn"
		}
		line := fmt.Sprintf("    (+%d automation %s, %s)", autoTurns, noun, plural(autoTools, "tool call"))
		if len(blocks) == 0 {
			lead = append(lead, line)
		} else {
			blocks[len(blocks)-1].lines = append(blocks[len(blocks)-1].lines, line)
		}
		autoTurns, autoTools = 0, 0
	}
	for _, t := range turns {
		ts := tools[t.id]
		if t.origin != string(model.OriginHuman) {
			autoTurns++
			if ts != nil {
				autoTools += ts.total
			}
			continue
		}
		flushAuto()
		n := len(blocks) + 1
		b := block{}
		head := fmt.Sprintf("[%d] user (%s)", n, time.UnixMilli(t.started).In(loc).Format("15:04"))
		tt := texts[t.id]
		if tt.Prompt != "" {
			b.prompt = clean(tt.Prompt, maxPromptChars)
			head += ": " + b.prompt
		}
		b.lines = append(b.lines, head, "    agent: "+agentLine(ts, t))
		if tt.Last != "" {
			b.lines = append(b.lines, "    agent said last: "+clean(tt.Last, maxLastChars))
		}
		blocks = append(blocks, b)
		humanStarts = append(humanStarts, t.started)
	}
	flushAuto()

	project := s.project
	if project == "" {
		project = "(none)"
	}
	header := fmt.Sprintf("Session: agent=%s project=%s started=%s turns=%d cost=$%.2f",
		s.agent, project, time.UnixMilli(s.started).In(loc).Format("2006-01-02 15:04"), len(blocks), cost)
	if len(lead) > 0 {
		header += "\n" + strings.Join(lead, "\n")
	}

	// Events point at the human turn they happened in, or the one before.
	byKind := map[string][]int{}
	events(func(ts int64, kind string) {
		idx := 0
		for i, st := range humanStarts {
			if st <= ts {
				idx = i + 1
			}
		}
		list := byKind[kind]
		if idx > 0 && (len(list) == 0 || list[len(list)-1] != idx) && len(list) < maxEventTurns {
			byKind[kind] = append(list, idx)
		}
	})
	var evParts []string
	for _, k := range []struct{ kind, label string }{{model.EventCompaction, "compaction"}, {model.EventInterrupt, "interrupted"}} {
		list := byKind[k.kind]
		if len(list) == 0 {
			continue
		}
		nums := make([]string, len(list))
		for i, n := range list {
			nums[i] = fmt.Sprint(n)
		}
		word := "turn"
		if len(list) > 1 {
			word = "turns"
		}
		evParts = append(evParts, fmt.Sprintf("%s at %s %s", k.label, word, strings.Join(nums, ", ")))
	}
	footer := ""
	if len(evParts) > 0 {
		footer = "events: " + strings.Join(evParts, "; ")
	}

	// Keep the first and last turns, dropping from the middle: first to the
	// turn limit, then until the text fits.
	head := min((len(blocks)+1)/2, maxTurnsListed/2)
	tail := min(len(blocks)-head, maxTurnsListed/2)
	render := func() string {
		var sb strings.Builder
		sb.WriteString(header)
		for i := range head {
			sb.WriteString("\n" + strings.Join(blocks[i].lines, "\n"))
		}
		if omitted := len(blocks) - head - tail; omitted > 0 {
			fmt.Fprintf(&sb, "\n... %s omitted ...", plural(omitted, "turn"))
		}
		for i := len(blocks) - tail; i < len(blocks); i++ {
			sb.WriteString("\n" + strings.Join(blocks[i].lines, "\n"))
		}
		if footer != "" {
			sb.WriteString("\n" + footer)
		}
		return sb.String()
	}
	text := render()
	for utf8.RuneCountInString(text) > maxDigestChars && head+tail > 2 {
		if head > tail {
			head--
		} else {
			tail--
		}
		text = render()
	}
	text = truncate(text, maxDigestChars)
	text, n := transcript.Redact(text)
	d.redacted += n
	d.text = text
	for i, b := range blocks {
		if (i < head || i >= len(blocks)-tail) && b.prompt != "" {
			d.prompts = append(d.prompts, b.prompt)
		}
	}
	return d
}

// agentLine summarizes what the agent did in a turn.
func agentLine(ts *toolStats, t digestTurn) string {
	var parts []string
	if ts == nil || ts.total == 0 {
		parts = append(parts, "no tool calls")
	} else {
		var kinds []string
		for _, k := range toolKinds {
			if n := ts.byKind[k]; n > 0 {
				kinds = append(kinds, fmt.Sprintf("%s %d", k, n))
			}
		}
		parts = append(parts, fmt.Sprintf("%s (%s; verify %d; failed %d)", plural(ts.total, "tool call"), strings.Join(kinds, ", "), ts.verify, ts.failed))
	}
	if t.duration != nil {
		parts = append(parts, formatDuration(*t.duration))
	}
	parts = append(parts, t.ended)
	return strings.Join(parts, ", ")
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// formatDuration writes 45s, 3m12s or 1h05m.
func formatDuration(ms int64) string {
	s := ms / 1000
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm%02ds", s/60, s%60)
	default:
		return fmt.Sprintf("%dh%02dm", s/3600, s%3600/60)
	}
}

// truncate cuts s to at most limit characters, marking the cut with an
// ellipsis.
func truncate(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	r := []rune(s)
	return string(r[:limit-1]) + "…"
}
