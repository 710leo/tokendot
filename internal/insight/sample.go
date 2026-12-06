package insight

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"time"

	"github.com/710leo/tokendot/internal/detect"
	"github.com/710leo/tokendot/internal/model"
)

// window is a half-open range [from, to) of unix milliseconds.
type window struct{ from, to int64 }

// windows returns the current window, the 7 local days ending with today, and
// the one before it. Days are counted on the calendar, as the detection engine
// does, so both sets of numbers in the report share their boundaries across a
// daylight-saving change.
func windows(now time.Time, loc *time.Location) (cur, prev window) {
	y, m, d := now.In(loc).Date()
	at := func(day int) int64 { return time.Date(y, m, day, 0, 0, 0, 0, loc).UnixMilli() }
	return window{at(d - 6), at(d + 1)}, window{at(d - 13), at(d - 6)}
}

// sessionRow is one row of the sessions table with what the package needs.
type sessionRow struct {
	id, parent, agent, title, project, cwd, filePath string
	projectID                                        int64
	started, lastAt                                  int64
	top                                              string // the top-level session it belongs to
}

// loadSessions reads every session and resolves each one to its top-level
// session, following chains of subagents.
func loadSessions(ctx context.Context, q querier) (map[string]*sessionRow, error) {
	out := map[string]*sessionRow{}
	err := q.each(ctx, `SELECT s.id, COALESCE(s.parent_id, ''), s.agent, COALESCE(s.title, ''), COALESCE(p.name, ''),
			COALESCE(s.cwd, ''), s.file_path, COALESCE(s.project_id, 0), s.started_at, s.last_at
		FROM sessions s LEFT JOIN projects p ON p.id = s.project_id`, nil, func(scan func(...any) error) error {
		s := &sessionRow{}
		if err := scan(&s.id, &s.parent, &s.agent, &s.title, &s.project, &s.cwd, &s.filePath, &s.projectID, &s.started, &s.lastAt); err != nil {
			return err
		}
		out[s.id] = s
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, s := range out {
		cur := s
		seen := map[string]bool{cur.id: true}
		for cur.parent != "" {
			p, ok := out[cur.parent]
			if !ok || seen[p.id] {
				break
			}
			seen[p.id] = true
			cur = p
		}
		s.top = cur.id
	}
	return out, nil
}

// family returns the IDs of a top-level session and all its subagents.
func family(sessions map[string]*sessionRow, top string) []string {
	var ids []string
	for _, s := range sessions {
		if s.top == top {
			ids = append(ids, s.id)
		}
	}
	slices.Sort(ids)
	return ids
}

// majority returns each session's majority origin among its own message
// requests, ties broken by name, the way the store computes Session.Origin.
func majority(ctx context.Context, q querier, since int64) (map[string]string, error) {
	type vote struct {
		origin string
		n      int
	}
	votes := map[string]vote{}
	err := q.each(ctx, `SELECT session_id, origin, COUNT(*) FROM requests
		WHERE kind = 'message' AND ts >= ? GROUP BY session_id, origin`, []any{since}, func(scan func(...any) error) error {
		var sid string
		var v vote
		if err := scan(&sid, &v.origin, &v.n); err != nil {
			return err
		}
		cur, ok := votes[sid]
		if !ok || v.n > cur.n || (v.n == cur.n && v.origin < cur.origin) {
			votes[sid] = v
		}
		return nil
	})
	out := make(map[string]string, len(votes))
	for sid, v := range votes {
		out[sid] = v.origin
	}
	return out, err
}

// candidate is an eligible session and its signal count.
type candidate struct {
	s      *sessionRow
	signal int
}

// sampling is the outcome of choosing sessions for one run.
type sampling struct {
	cur, prev window
	sessions  map[string]*sessionRow
	findings  detect.Result
	eligible  int
	picked    []*sessionRow // in sampling order: the signal half, then the random half
}

// sample picks the sessions to read. Only sessions whose agent is in reviewable count as
// eligible; an agent whose command line is missing cannot read its sessions.
func (e *Engine) sample(ctx context.Context, now time.Time, loc *time.Location, size int, reviewable map[string]bool) (*sampling, error) {
	q := querier{e.store.Reader()}
	cur, prev := windows(now, loc)
	sessions, err := loadSessions(ctx, q)
	if err != nil {
		return nil, err
	}
	res, err := e.findings.Findings(ctx, detect.Query{Now: now.UnixMilli(), TZ: loc.String()})
	if err != nil {
		return nil, fmt.Errorf("insight: findings: %w", err)
	}
	sp := &sampling{cur: cur, prev: prev, sessions: sessions, findings: res}

	origins, err := majority(ctx, q, cur.from)
	if err != nil {
		return nil, err
	}
	// Counts are per top-level session and include its subagents, except
	// human turns, which only the main thread has.
	requests := map[string]int{}
	signals := map[string]int{}
	humanTurns := map[string]int{}
	addTop := func(m map[string]int, sid string, n int) {
		if s, ok := sessions[sid]; ok {
			m[s.top] += n
		}
	}
	err = q.each(ctx, `SELECT session_id, error_type IS NOT NULL, COUNT(*) FROM requests
		WHERE ts >= ? AND kind IN ('message', 'advisor') GROUP BY 1, 2`, []any{cur.from}, func(scan func(...any) error) error {
		var sid string
		var isErr bool
		var n int
		if err := scan(&sid, &isErr, &n); err != nil {
			return err
		}
		if isErr {
			addTop(signals, sid, n)
		} else {
			addTop(requests, sid, n)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = q.each(ctx, `SELECT session_id, COUNT(*) FROM turns WHERE started_at >= ? AND origin = 'human' GROUP BY 1`,
		[]any{cur.from}, func(scan func(...any) error) error {
			var sid string
			var n int
			if err := scan(&sid, &n); err != nil {
				return err
			}
			humanTurns[sid] = n
			return nil
		})
	if err != nil {
		return nil, err
	}
	for _, sq := range []string{
		`SELECT session_id, COUNT(*) FROM session_events WHERE ts >= ? AND kind IN ('interrupt', 'compaction') GROUP BY 1`,
		`SELECT session_id, COUNT(*) FROM tool_calls WHERE ts >= ? AND ok = 0 GROUP BY 1`,
	} {
		err = q.each(ctx, sq, []any{cur.from}, func(scan func(...any) error) error {
			var sid string
			var n int
			if err := scan(&sid, &n); err != nil {
				return err
			}
			addTop(signals, sid, n)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	for _, f := range res.Findings {
		if !f.Hit || f.State == detect.StateIgnored {
			continue
		}
		seen := map[string]bool{}
		for _, ev := range f.Evidence {
			if !seen[ev.SessionID] {
				seen[ev.SessionID] = true
				signals[ev.SessionID]++
			}
		}
	}

	var eligible []candidate
	for _, s := range sessions {
		if s.top != s.id || s.started < cur.from || s.started >= cur.to || !reviewable[s.agent] ||
			origins[s.id] != string(model.OriginHuman) || humanTurns[s.id] < 2 || requests[s.id] < 3 {
			continue
		}
		if s.filePath == "" {
			continue
		}
		if _, err := os.Stat(s.filePath); err != nil {
			continue
		}
		eligible = append(eligible, candidate{s: s, signal: signals[s.id]})
	}
	sp.eligible = len(eligible)
	sp.picked = pick(eligible, size, uint64(cur.from))
	return sp, nil
}

// pick takes up to size sessions: half from those with signals, strongest
// first, the rest at random with a seed fixed by the window, both halves
// taking projects in turn. A size of 0 takes them all, in the same order.
func pick(eligible []candidate, size int, seed uint64) []*sessionRow {
	if size <= 0 {
		size = len(eligible)
	}
	slices.SortFunc(eligible, func(a, b candidate) int { return cmp.Compare(a.s.id, b.s.id) })
	var signalled []candidate
	for _, c := range eligible {
		if c.signal > 0 {
			signalled = append(signalled, c)
		}
	}
	slices.SortStableFunc(signalled, func(a, b candidate) int {
		if c := cmp.Compare(b.signal, a.signal); c != 0 {
			return c
		}
		return cmp.Compare(b.s.started, a.s.started)
	})
	picked := roundRobin(signalled, size/2)

	taken := map[string]bool{}
	for _, s := range picked {
		taken[s.id] = true
	}
	var rest []candidate
	for _, c := range eligible {
		if !taken[c.s.id] {
			rest = append(rest, c)
		}
	}
	rng := rand.New(rand.NewPCG(seed, 0x7d0c_1a5e))
	rng.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
	return append(picked, roundRobin(rest, size-len(picked))...)
}

// roundRobin takes up to n candidates, one project at a time. Projects come in
// the order of their first candidate, and each project's candidates keep
// their order.
func roundRobin(list []candidate, n int) []*sessionRow {
	var order []int64
	queues := map[int64][]*sessionRow{}
	for _, c := range list {
		p := c.s.projectID
		if _, ok := queues[p]; !ok {
			order = append(order, p)
		}
		queues[p] = append(queues[p], c.s)
	}
	var out []*sessionRow
	for len(out) < n {
		progressed := false
		for _, p := range order {
			if len(out) == n {
				break
			}
			if q := queues[p]; len(q) > 0 {
				out = append(out, q[0])
				queues[p] = q[1:]
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}
	return out
}
