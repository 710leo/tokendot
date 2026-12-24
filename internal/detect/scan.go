package detect

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"

	"github.com/710leo/tokendot/internal/model"
)

// maxScanMS bounds the period of a Scan.
const maxScanMS = 366 * 24 * 60 * 60 * 1000

// Scan runs every detector over one period, for the sessions the query keeps.
// The findings page compares fixed weeks against thresholds; here there are
// none, because what is a lot depends on the period and the project.
func (e *Engine) Scan(ctx context.Context, q ScanQuery) (Scan, error) {
	loc, err := location(q.TZ)
	if err != nil {
		return Scan{}, err
	}
	if q.From <= 0 || q.To <= q.From || q.To-q.From > maxScanMS {
		return Scan{}, fmt.Errorf("%w: a scan needs from < to, at most a year apart", ErrBadRequest)
	}
	w := window{from: q.From, to: q.To}
	p, err := e.newPass(ctx, []window{w}, loc, sessionFilter{agent: q.Agent, project: q.ProjectID})
	if err != nil {
		return Scan{}, err
	}
	r, err := e.computeWindow(ctx, p, w, loc, scanSteps, true)
	if err != nil {
		return Scan{}, err
	}
	// The decisions and their recheck are the page's, over all projects.
	page, err := e.Findings(ctx, q.Query)
	if err != nil {
		return Scan{}, err
	}
	decided := map[string]Finding{}
	for _, f := range page.Findings {
		decided[f.ID] = f
	}
	out := Scan{From: q.From, To: q.To, Sessions: p.started(w), Signals: []Signal{}, Clear: []string{}}
	for _, d := range scanList {
		det := r.det[d.id]
		if det.params["count"] == 0 && det.params["calls"] == 0 {
			out.Clear = append(out.Clear, d.id)
			continue
		}
		s := Signal{ID: d.id, Category: d.category, Unit: d.unit, Value: clonePtr(det.metric), Impact: det.impact, Params: maps.Clone(det.params),
			Labels: maps.Clone(det.labels), Projects: det.projects, Evidence: det.evidence, Weeks: []*float64{}}
		if f, ok := decided[d.id]; ok {
			s.AdoptedAt, s.Baseline, s.Weeks = f.AdoptedAt, f.Baseline, f.Metric.Values
			if f.State != StateNew {
				s.State = f.State
			}
		}
		out.Signals = append(out.Signals, s)
	}
	slices.SortStableFunc(out.Signals, func(a, b Signal) int {
		return cmp.Or(cmp.Compare(impactRank[a.Impact.Kind], impactRank[b.Impact.Kind]), cmp.Compare(impactSize(b.Impact), impactSize(a.Impact)))
	})
	return out, nil
}

// impactRank lists what is known before what is a guess.
var impactRank = map[string]int{ImpactConfirmed: 0, ImpactEstimated: 1, ImpactUpperBound: 2, ImpactNone: 3}

// rework finds the turns the user stopped, and the prompts after the first
// change of a file that made the agent change files again. What they cost is
// an upper bound of what was wasted: a follow-up prompt is a correction or
// simply the next step, and the records do not say which.
func (c *computation) rework(out *windowResult) error {
	type turn struct {
		id          string
		ts          int64
		human       bool
		interrupted bool
		edits       bool
		cost        float64
	}
	bySession := map[string][]*turn{}
	byID := map[string]*turn{}
	err := c.query(`SELECT id, session_id, started_at, origin, ended FROM turns WHERE started_at >= ? AND started_at < ? ORDER BY started_at, id`,
		[]any{c.w.from, c.w.to}, func(scan func(...any) error) error {
			t := &turn{}
			var sid, origin, ended string
			if err := scan(&t.id, &sid, &t.ts, &origin, &ended); err != nil {
				return err
			}
			if s, ok := c.sessions[sid]; !ok || s.ignored() || s.top != sid {
				return nil
			}
			t.human, t.interrupted = origin == string(model.OriginHuman), ended == model.TurnInterrupted
			bySession[sid] = append(bySession[sid], t)
			byID[t.id] = t
			return nil
		})
	if err != nil {
		return err
	}
	err = c.query(`SELECT COALESCE(turn_id, '') FROM tool_calls WHERE ts >= ? AND ts < ? AND (kind = 'edit' OR lines_added IS NOT NULL) AND COALESCE(ok, 1) = 1`,
		[]any{c.w.from, c.w.to}, func(scan func(...any) error) error {
			var id string
			if err := scan(&id); err != nil {
				return err
			}
			if t := byID[id]; t != nil {
				t.edits = true
			}
			return nil
		})
	if err != nil {
		return err
	}
	// A subagent's requests count for the turn that was running.
	err = c.query(`SELECT session_id, COALESCE(turn_id, ''), ts, cost_usd FROM requests WHERE ts >= ? AND ts < ? AND origin <> 'tokendot'`,
		[]any{c.w.from, c.w.to}, func(scan func(...any) error) error {
			var sid, id string
			var ts int64
			var cost sql.NullFloat64
			if err := scan(&sid, &id, &ts, &cost); err != nil {
				return err
			}
			t := byID[id]
			if t == nil {
				list := bySession[top(c.sessions, sid).id]
				i, _ := slices.BinarySearchFunc(list, ts, func(t *turn, ts int64) int {
					if t.ts <= ts {
						return -1
					}
					return 1
				})
				if i == 0 {
					return nil
				}
				t = list[i-1]
			}
			t.cost += cost.Float64
			return nil
		})
	if err != nil {
		return err
	}

	var stopped, corrected []item
	var stoppedUSD, correctedUSD float64
	for sid, list := range bySession {
		edited := false
		for _, t := range list {
			it := item{session: sid, turn: t.id, ts: t.ts, value: t.cost, usd: t.cost}
			if t.human && t.interrupted {
				stopped = append(stopped, it)
				stoppedUSD += t.cost
			}
			if t.edits {
				if t.human && edited {
					corrected = append(corrected, it)
					correctedUSD += t.cost
				}
				edited = true
			}
		}
	}
	for _, x := range []struct {
		id    string
		items []item
		usd   float64
	}{{InterruptedTurns, stopped, stoppedUSD}, {CorrectionTurns, corrected, correctedUSD}} {
		r := newResult()
		r.metric = num(float64(len(x.items)))
		r.params["count"], r.params["cost"] = float64(len(x.items)), x.usd
		r.impact = Impact{Kind: ImpactUpperBound, High: x.usd}
		c.setItems(x.id, x.items, byValueDesc)
		out.det[x.id] = r
	}
	return nil
}

// Adopt records that the user agreed to act on a finding, as SetState does,
// and refuses when they already decided about it: a coding agent may note a
// decision but not overturn one.
func (e *Engine) Adopt(ctx context.Context, id string, q Query) (Result, error) {
	stored, err := e.states.List(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("detect: list states: %w", err)
	}
	for _, s := range stored {
		if s.Detector == id && s.State != "" {
			return Result{}, fmt.Errorf("%w: the user already marked %s as %s", ErrDecided, id, s.State)
		}
	}
	return e.SetState(ctx, id, StateAdopted, "", q)
}
