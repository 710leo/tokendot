package evals

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/store"
	"github.com/710leo/tokendot/internal/transcript"
)

// Session returns one session with its turns, where their time and cost went,
// and whether it could become a task. A subagent's ID stands for the session
// that started it. Without full the texts of the turns are cut short: a long
// session would otherwise fill the context of the agent that asks.
func (e *Engine) Session(ctx context.Context, id string, full bool) (SessionDetail, error) {
	d := SessionDetail{SchemaVersion: SchemaVersion}
	s, err := e.session(ctx, id)
	if err != nil {
		return d, err
	}
	if s.out == "" {
		d.Candidate = e.candidate(ctx, s)
	} else {
		d.Candidate = Candidate{Session: s, Why: WhyNoTask}
	}
	turns, err := e.turns(ctx, s)
	if err != nil {
		e.log.Warn("evals: reading the session's prompts", "session", s.ID, "err", err)
	}
	d.Turns = orEmpty(turns)
	limit := briefPrompt
	if full {
		limit = maxPrompt
	}
	for i := range d.Turns {
		t := &d.Turns[i]
		var cutPrompt, cutReply bool
		t.Prompt, cutPrompt = masked(t.Prompt, limit)
		t.Reply, cutReply = masked(t.Reply, limit)
		t.Truncated = cutPrompt || cutReply
	}
	return d, ctx.Err()
}

func (e *Engine) session(ctx context.Context, id string) (Session, error) {
	top := id
	for range 10 { // subagents of subagents
		var parent string
		err := e.store.Reader().QueryRowContext(ctx, "SELECT COALESCE(parent_id, '') FROM sessions WHERE id = ?", top).Scan(&parent)
		if errors.Is(err, sql.ErrNoRows) {
			return Session{}, fmt.Errorf("%w: no session %q", ErrNotFound, id)
		}
		if err != nil {
			return Session{}, err
		}
		if parent == "" {
			break
		}
		top = parent
	}
	// The tier is the one of the last 30 days where the session is in them.
	now := e.now().UnixMilli() + 1
	for _, days := range []int64{tierDays, maxDays} {
		list, err := loadSessions(ctx, e.store.Reader(), now-days*dayMS, now)
		if err != nil {
			return Session{}, err
		}
		if i := slices.IndexFunc(list, func(s Session) bool { return s.ID == top }); i >= 0 {
			return list[i], nil
		}
	}
	return Session{}, fmt.Errorf("%w: session %q began more than %d days ago", ErrNotFound, id, maxDays)
}

// turns returns the user's own turns of a session, or all turns of one that a
// script drove, with their text as far as the agent's file still has it.
func (e *Engine) turns(ctx context.Context, s Session) ([]SessionTurn, error) {
	db := querier{e.store.Reader()}
	var out []SessionTurn
	var happened []spans
	var subs background
	index := map[string]int{}
	if err := db.each(ctx, "SELECT id, started_at, COALESCE(duration_ms, 0) FROM turns WHERE session_id = ? AND (origin = ? OR ?) ORDER BY started_at, id",
		[]any{s.ID, model.OriginHuman, s.HumanTurns == 0}, func(scan func(...any) error) error {
			var id string
			var t SessionTurn
			if err := scan(&id, &t.StartedAt, &t.DurationMS); err != nil {
				return err
			}
			index[id] = len(out)
			out = append(out, t)
			happened = append(happened, spans{})
			return nil
		}); err != nil {
		return nil, err
	}
	// The last turn that began by ts, for what a subagent did meanwhile.
	during := func(ts int64) int {
		i, _ := slices.BinarySearchFunc(out, ts, func(t SessionTurn, ts int64) int {
			if t.StartedAt <= ts {
				return -1
			}
			return 1
		})
		return i - 1
	}
	family := `(SELECT id FROM sessions WHERE id = ? OR parent_id = ?)`
	if err := db.each(ctx, `SELECT COALESCE(turn_id, ''), session_id, ts, kind, COALESCE(started_at, 0), COALESCE(duration_ms, 0),
			input_tokens + output_tokens + cache_read_tokens + cache_write_tokens, cost_usd
		FROM requests WHERE session_id IN `+family+` AND error_type IS NULL`, []any{s.ID, s.ID}, func(scan func(...any) error) error {
		var turn, sid, kind string
		var ts, started, ms, tokens int64
		var cost sql.NullFloat64
		if err := scan(&turn, &sid, &ts, &kind, &started, &ms, &tokens, &cost); err != nil {
			return err
		}
		if i, ok := index[turn]; ok && sid == s.ID && kind == string(model.KindMessage) {
			happened[i].reply(started, ms)
		} else if sid != s.ID {
			subs.add(started, ms)
		}
		if i := during(ts); i >= 0 {
			out[i].Tokens += tokens
			if cost.Valid {
				if out[i].CostUSD == nil {
					out[i].CostUSD = new(float64)
				}
				*out[i].CostUSD += cost.Float64
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := db.each(ctx, "SELECT COALESCE(turn_id, ''), session_id, name, kind, ts, COALESCE(duration_ms, 0) FROM tool_calls WHERE session_id IN "+family, []any{s.ID, s.ID},
		func(scan func(...any) error) error {
			var turn, sid, name, kind string
			var ts, ms int64
			if err := scan(&turn, &sid, &name, &kind, &ts, &ms); err != nil {
				return err
			}
			if sid != s.ID {
				subs.add(ts, ms)
			} else if i, ok := index[turn]; ok {
				out[i].ToolCalls++
				happened[i].call(name, kind, ts, ms)
			}
			return nil
		}); err != nil {
		return nil, err
	}
	subs.sort()
	for i := range out {
		out[i].Time = happened[i].split(out[i].StartedAt, out[i].StartedAt+out[i].DurationMS, subs)
	}
	files, err := e.store.SessionFiles(ctx, s.ID)
	if errors.Is(err, store.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	var failed error
	for _, f := range files {
		if f.SessionID != s.ID || f.Missing {
			continue
		}
		texts, err := transcript.TurnTexts(f.Agent, f.Path, f.TurnIDs)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			failed = err
		}
		for id, text := range texts {
			if i, ok := index[id]; ok {
				out[i].Prompt, out[i].Reply = strings.TrimSpace(text.Prompt), strings.TrimSpace(text.Last)
			}
		}
	}
	return out, failed
}
