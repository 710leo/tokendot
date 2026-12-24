package evals

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/710leo/tokendot/internal/model"
)

// querier runs read-only queries row by row.
type querier struct{ db *sql.DB }

func (q querier) each(ctx context.Context, query string, args []any, row func(scan func(...any) error) error) error {
	rows, err := q.db.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("evals: query: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		if err := row(rows.Scan); err != nil {
			return fmt.Errorf("evals: scan: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("evals: query: %w", err)
	}
	return nil
}

// Reasons why a session is not one of the tasks that are compared.
const (
	outAutomated = "automated"  // a script or a schedule drove it, not a person
	outNoChange  = "no_changes" // a question: it changed no files
	outEmpty     = "empty"      // no request to a model succeeded in it
	outFiltered  = "filtered"   // the language or size asked for leaves it out
)

// loadSessions reads the top-level sessions that started in [from, to), newest
// first. Those with an empty out are the tasks: a person drove them and they
// changed files. A session that changed nothing is a question and not a task,
// so it has no difficulty.
//
// The requests and tool calls of the period are read row by row and added up
// here: over this many rows that is faster than GROUP BY in SQL.
func loadSessions(ctx context.Context, db *sql.DB, from, to int64) ([]Session, error) {
	q := querier{db}
	type agg struct {
		s        *Session
		models   map[string]float64 // of the main thread, by cost
		counts   map[string]int
		efforts  map[string]int
		origins  map[string]int
		turnEdit map[string]bool // main-thread turns that changed files
		edits    int
		exts     map[string]int    // file extension -> edits
		spans    map[string]*spans // main-thread turn -> what happened in it
		subs     background
	}
	turnSpans := func(a *agg, turn string) *spans {
		s := a.spans[turn]
		if s == nil {
			s = &spans{}
			a.spans[turn] = s
		}
		return s
	}
	byID := map[string]*agg{}
	owner := map[string]string{} // session or subagent -> top-level session
	parents := map[string]string{}
	err := q.each(ctx, `SELECT s.id, COALESCE(s.parent_id, ''), s.agent, COALESCE(s.title, ''), COALESCE(s.project_id, 0),
			COALESCE(p.name, ''), COALESCE(p.kind, ''), COALESCE(p.root, ''), COALESCE(s.cwd, ''), s.file_path, s.started_at, s.last_at
		FROM sessions s LEFT JOIN projects p ON p.id = s.project_id WHERE s.last_at >= ?`, []any{from},
		func(scan func(...any) error) error {
			s := &Session{}
			var parent string
			if err := scan(&s.ID, &parent, &s.Agent, &s.Title, &s.ProjectID, &s.Project, &s.kind, &s.root, &s.cwd,
				&s.file, &s.StartedAt, &s.LastAt); err != nil {
				return err
			}
			if parent != "" {
				parents[s.ID] = parent
				return nil
			}
			if s.StartedAt < from || s.StartedAt >= to {
				return nil
			}
			owner[s.ID] = s.ID
			byID[s.ID] = &agg{s: s, models: map[string]float64{}, counts: map[string]int{}, efforts: map[string]int{},
				origins: map[string]int{}, turnEdit: map[string]bool{}, exts: map[string]int{}, spans: map[string]*spans{}}
			return nil
		})
	if err != nil {
		return nil, err
	}
	for id := range parents {
		top, seen := id, map[string]bool{}
		for parents[top] != "" && !seen[top] {
			seen[top] = true
			top = parents[top]
		}
		if byID[top] != nil {
			owner[id] = top
		}
	}

	err = q.each(ctx, `SELECT session_id, model, COALESCE(effort, ''), origin, kind, input_tokens, output_tokens,
			cache_read_tokens, cache_write_tokens, cost_usd, COALESCE(turn_id, ''), COALESCE(started_at, 0), COALESCE(duration_ms, 0)
		FROM requests WHERE ts >= ? AND error_type IS NULL`, []any{from}, func(scan func(...any) error) error {
		var sid, mdl, effort, origin, kind string
		var in, out, cr, cw, started, ms int64
		var price sql.NullFloat64
		var turn string
		if err := scan(&sid, &mdl, &effort, &origin, &kind, &in, &out, &cr, &cw, &price, &turn, &started, &ms); err != nil {
			return err
		}
		a := byID[owner[sid]]
		if a == nil {
			return nil
		}
		cost := price.Float64
		if price.Valid {
			a.s.addCost(cost)
		} else if in+out+cr+cw > 0 {
			a.s.UnpricedRequests++
		}
		a.s.Tokens += in + out + cr + cw
		a.s.tokens.input += in
		a.s.tokens.output += out
		a.s.tokens.cacheRead += cr
		a.s.tokens.cacheWrite += cw
		if sid != a.s.ID {
			a.subs.add(started, ms)
		}
		if sid == a.s.ID && kind == string(model.KindMessage) {
			a.models[mdl] += cost
			a.counts[mdl]++
			a.origins[origin]++
			if effort != "" {
				a.efforts[effort]++
			}
			if turn != "" {
				turnSpans(a, turn).reply(started, ms)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = q.each(ctx, `SELECT session_id, COALESCE(turn_id, ''), name, kind, ts, COALESCE(duration_ms, 0), COALESCE(exts, ''), COALESCE(lines_added, 0) + COALESCE(lines_removed, 0),
			lines_added IS NOT NULL OR lines_removed IS NOT NULL, git_commit, COALESCE(ok, 1)
		FROM tool_calls WHERE ts >= ?`, []any{from}, func(scan func(...any) error) error {
		var sid, turn, name, kind, exts string
		var ts, ms int64
		var lines, commit, ok int
		var changed bool
		if err := scan(&sid, &turn, &name, &kind, &ts, &ms, &exts, &lines, &changed, &commit, &ok); err != nil {
			return err
		}
		a := byID[owner[sid]]
		if a == nil {
			return nil
		}
		a.s.ToolCalls++
		if sid != a.s.ID {
			a.subs.add(ts, ms)
		} else if turn != "" {
			turnSpans(a, turn).call(name, kind, ts, ms)
		}
		a.s.LinesChanged += lines
		if commit != 0 && ok != 0 {
			a.s.Commits++
		}
		if (kind == model.ToolEdit || changed) && ok != 0 {
			a.edits++
			for ext := range strings.SplitSeq(exts, ",") {
				a.exts[ext]++
			}
			if sid == a.s.ID {
				a.turnEdit[turn] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, a := range byID {
		a.subs.sort()
	}
	// In order of time, so that "after the first change" can be told.
	edited := map[string]bool{}
	err = q.each(ctx, `SELECT session_id, id, origin, started_at, COALESCE(duration_ms, 0) FROM turns WHERE started_at >= ?
		ORDER BY started_at, id`, []any{from}, func(scan func(...any) error) error {
		var sid, id, origin string
		var started, ms int64
		if err := scan(&sid, &id, &origin, &started, &ms); err != nil {
			return err
		}
		a := byID[sid]
		if a == nil {
			return nil
		}
		a.s.ActiveMS += ms
		if ms > 0 {
			a.s.Time.add(turnSpans(a, id).split(started, started+ms, a.subs))
		}
		human := origin == string(model.OriginHuman)
		if human {
			a.s.HumanTurns++
		}
		if a.turnEdit[id] {
			if human && edited[sid] {
				a.s.Corrections++
			}
			edited[sid] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = q.each(ctx, `SELECT session_id FROM session_events WHERE ts >= ? AND kind = ?`,
		[]any{from, model.EventInterrupt}, func(scan func(...any) error) error {
			var sid string
			if err := scan(&sid); err != nil {
				return err
			}
			if a := byID[owner[sid]]; a != nil {
				a.s.Interrupts++
				a.s.Corrections++
			}
			return nil
		})
	if err != nil {
		return nil, err
	}
	err = q.each(ctx, `SELECT session_id, body FROM session_reviews`, nil, func(scan func(...any) error) error {
		var sid, body string
		if err := scan(&sid, &body); err != nil {
			return err
		}
		if a := byID[sid]; a != nil {
			var r struct {
				Outcome string `json:"outcome"`
			}
			if json.Unmarshal([]byte(body), &r) == nil {
				a.s.Outcome = r.Outcome
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = q.each(ctx, `SELECT session_id FROM eval_picks`, nil, func(scan func(...any) error) error {
		var sid string
		if err := scan(&sid); err != nil {
			return err
		}
		if a := byID[sid]; a != nil {
			a.s.Picked = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	out := []Session{}
	for _, a := range byID {
		switch {
		case len(a.origins) == 0:
			a.s.out = outEmpty
		case a.s.HumanTurns == 0 || top(a.origins) != string(model.OriginHuman):
			a.s.out = outAutomated
		case a.edits == 0 && a.s.Commits == 0:
			a.s.out = outNoChange
		}
		// The model that cost the most; without prices, the one asked most.
		a.s.Model = topBy(a.models, func(m string) float64 { return float64(a.counts[m]) })
		a.s.Effort = top(a.efforts)
		a.s.WorkedMS = a.s.ActiveMS - a.s.Time.WaitingMS - a.s.Time.StalledMS
		a.s.Size = sizeOf(a.s.LinesChanged)
		a.s.Languages = languagesOf(a.exts)
		out = append(out, *a.s)
	}
	// The tasks first, because the tiers are drawn among them alone.
	slices.SortFunc(out, func(a, b Session) int { return cmp.Compare(a.out, b.out) })
	n := slices.IndexFunc(out, func(s Session) bool { return s.out != "" })
	if n < 0 {
		n = len(out)
	}
	assignTiers(out[:n])
	slices.SortFunc(out, func(a, b Session) int {
		return cmp.Or(cmp.Compare(b.StartedAt, a.StartedAt), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// top is the key with the highest count, ties broken by name.
func top(m map[string]int) string {
	f := make(map[string]float64, len(m))
	for k, n := range m {
		f[k] = float64(n)
	}
	return topBy(f, func(string) float64 { return 0 })
}

// topBy is the key with the highest value, ties broken by then and by name.
func topBy(m map[string]float64, then func(string) float64) string {
	best, found := "", false
	for k, v := range m {
		if !found || cmp.Or(cmp.Compare(v, m[best]), cmp.Compare(then(k), then(best)), cmp.Compare(best, k)) > 0 {
			best, found = k, true
		}
	}
	return best
}

// assignTiers splits the sessions into thirds by difficulty. The difficulty is
// the mean rank over five signs of a hard task: how much changed, how many
// tool calls and how much time it took, how often the user prompted and how
// often they had to correct. Ranks rather than values, because people's tasks
// differ too much in size for fixed thresholds.
func assignTiers(list []Session) {
	n := len(list)
	if n == 0 {
		return
	}
	score := make([]float64, n)
	for _, sign := range []func(*Session) float64{
		func(s *Session) float64 { return float64(s.LinesChanged) },
		func(s *Session) float64 { return float64(s.ToolCalls) },
		func(s *Session) float64 { return float64(s.WorkedMS) },
		func(s *Session) float64 { return float64(s.HumanTurns) },
		func(s *Session) float64 { return float64(s.Corrections) },
	} {
		vals := make([]float64, n)
		for i := range list {
			vals[i] = sign(&list[i])
		}
		for i, r := range ranks(vals) {
			score[i] += r
		}
	}
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int {
		return cmp.Or(cmp.Compare(score[a], score[b]), cmp.Compare(list[a].ID, list[b].ID))
	})
	for pos, i := range order {
		switch {
		case pos*3 < n:
			list[i].Tier = TierEasy
		case pos*3 < 2*n:
			list[i].Tier = TierMedium
		default:
			list[i].Tier = TierHard
		}
	}
}

// ranks gives each value its position when sorted; equal values share the mean
// of their positions.
func ranks(vals []float64) []float64 {
	order := make([]int, len(vals))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int { return cmp.Compare(vals[a], vals[b]) })
	out := make([]float64, len(vals))
	for i := 0; i < len(order); {
		j := i
		for j < len(order) && vals[order[j]] == vals[order[i]] {
			j++
		}
		for k := i; k < j; k++ {
			out[order[k]] = float64(i+j-1) / 2
		}
		i = j
	}
	return out
}
