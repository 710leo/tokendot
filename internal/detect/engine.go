package detect

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/710leo/tokendot/internal/pricing"
)

// ErrBadRequest reports an unknown detector, state or time zone.
var ErrBadRequest = errors.New("detect: bad request")

// ErrDecided reports a finding the user has already decided about.
var ErrDecided = errors.New("detect: already decided")

// State is the user's decision about one detector, as stored.
type State struct {
	Detector  string
	State     string // "adopted" | "ignored"
	AdoptedAt int64
	Baseline  *float64
	Reason    string
	UpdatedAt int64
}

// States is where the user's decisions live. The store satisfies it through
// an adapter, so the engine can be tested with decisions kept in memory. From
// the store itself this package takes only the shared rules (MissCause); it
// reads the data through its own queries on Reader.
type States interface {
	List(ctx context.Context) ([]State, error)
	Set(ctx context.Context, s State) error // a State with an empty State field deletes
}

// cacheTTL bounds how stale the computed windows may be. Decisions are never
// cached, so a state change shows up at once.
const cacheTTL = 60 * time.Second

// Engine computes the findings page.
type Engine struct {
	db     *sql.DB
	states States
	prices *pricing.Table

	// clock drives cache expiry only; the page itself is as of Query.Now.
	clock func() time.Time
	// queries counts database reads, so tests can see whether the cache served.
	queries atomic.Int64

	mu    sync.Mutex
	cache map[cacheKey]cacheEntry
}

type cacheKey struct {
	end int64
	tz  string
}

type cacheEntry struct {
	at      time.Time
	windows []*windowResult
}

// New returns an engine. db is used for reading only.
func New(db *sql.DB, states States, prices *pricing.Table) *Engine {
	return &Engine{db: db, states: states, prices: prices, clock: time.Now, cache: map[cacheKey]cacheEntry{}}
}

// Findings returns the page as of q.Now.
func (e *Engine) Findings(ctx context.Context, q Query) (Result, error) {
	loc, err := location(q.TZ)
	if err != nil {
		return Result{}, err
	}
	windows, err := e.gridResults(ctx, q.Now, loc)
	if err != nil {
		return Result{}, err
	}
	stored, err := e.states.List(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("detect: list states: %w", err)
	}
	return assemble(windows, stored, q.Now, loc), nil
}

// SetState records a decision and returns the updated page. "adopted" stores
// q.Now and the metric over the 7 days ending at q.Now as the baseline,
// "ignored" stores the reason, and "new" deletes the decision.
func (e *Engine) SetState(ctx context.Context, id, state, reason string, q Query) (Result, error) {
	if _, ok := detectorByID(id); !ok {
		return Result{}, fmt.Errorf("%w: unknown detector %q", ErrBadRequest, id)
	}
	loc, err := location(q.TZ)
	if err != nil {
		return Result{}, err
	}
	var s State
	switch state {
	case StateAdopted:
		ws := []window{{from: time.UnixMilli(q.Now).In(loc).AddDate(0, 0, -7).UnixMilli(), to: q.Now}}
		p, err := e.newPass(ctx, ws, loc, sessionFilter{})
		if err != nil {
			return Result{}, err
		}
		w, err := e.computeWindow(ctx, p, ws[0], loc, allSteps, false)
		if err != nil {
			return Result{}, err
		}
		s = State{Detector: id, State: StateAdopted, AdoptedAt: q.Now, Baseline: w.det[id].metric, UpdatedAt: q.Now}
	case StateIgnored:
		s = State{Detector: id, State: StateIgnored, Reason: reason, UpdatedAt: q.Now}
	case StateNew:
		s = State{Detector: id}
	default:
		return Result{}, fmt.Errorf("%w: unknown state %q", ErrBadRequest, state)
	}
	if err := e.states.Set(ctx, s); err != nil {
		return Result{}, fmt.Errorf("detect: set state: %w", err)
	}
	return e.Findings(ctx, q)
}

func location(tz string) (*time.Location, error) {
	if tz == "" {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("%w: time zone %q", ErrBadRequest, tz)
	}
	return loc, nil
}

// gridResults returns the four windows ending tomorrow at local midnight,
// from the cache when it is fresh enough.
func (e *Engine) gridResults(ctx context.Context, now int64, loc *time.Location) ([]*windowResult, error) {
	ws := gridWindows(now, loc)
	key := cacheKey{end: ws[len(ws)-1].to, tz: loc.String()}
	e.mu.Lock()
	ent, ok := e.cache[key]
	e.mu.Unlock()
	if ok && e.clock().Sub(ent.at) < cacheTTL {
		return ent.windows, nil
	}

	p, err := e.newPass(ctx, ws, loc, sessionFilter{})
	if err != nil {
		return nil, err
	}
	out := make([]*windowResult, len(ws))
	for i, w := range ws {
		// Evidence is shown for the current window only, so the turn-index
		// lookups are skipped for the older ones.
		out[i], err = e.computeWindow(ctx, p, w, loc, allSteps, i == len(ws)-1)
		if err != nil {
			return nil, err
		}
	}

	at := e.clock()
	e.mu.Lock()
	for k, v := range e.cache {
		if at.Sub(v.at) >= cacheTTL {
			delete(e.cache, k)
		}
	}
	e.cache[key] = cacheEntry{at: at, windows: out}
	e.mu.Unlock()
	return out, nil
}

// window is a half-open range [from, to) of unix milliseconds.
type window struct{ from, to int64 }

// gridWindows returns four consecutive 7-local-day windows, oldest first; the
// last one ends at the local midnight that starts tomorrow. Days are counted
// on the calendar so that a daylight-saving change makes a window 167 or 169
// hours long instead of shifting its boundaries off midnight.
func gridWindows(now int64, loc *time.Location) []window {
	y, m, d := time.UnixMilli(now).In(loc).Date()
	ws := make([]window, 4)
	for i := range ws {
		k := len(ws) - 1 - i
		ws[i] = window{
			from: time.Date(y, m, d+1-7*(k+1), 0, 0, 0, 0, loc).UnixMilli(),
			to:   time.Date(y, m, d+1-7*k, 0, 0, 0, 0, loc).UnixMilli(),
		}
	}
	return ws
}

var stateRank = map[string]int{StateNew: 0, StateAdopted: 1, StateNotImproved: 2, StateImproved: 3, StateIgnored: 4}

func assemble(windows []*windowResult, stored []State, now int64, loc *time.Location) Result {
	cur := windows[len(windows)-1]
	decisions := make(map[string]State, len(stored))
	for _, s := range stored {
		decisions[s.Detector] = s
	}

	res := Result{From: cur.from, To: cur.to, Findings: []Finding{}, Good: []Good{}}
	for _, d := range detectorList {
		r := cur.det[d.id]
		f := Finding{
			ID:       d.id,
			Category: d.category,
			Hit:      r.hit,
			Metric:   Metric{Unit: d.unit, Values: make([]*float64, len(windows))},
			Impact:   r.impact,
			Params:   maps.Clone(r.params),
			Labels:   maps.Clone(r.labels),
			Evidence: slices.Clone(r.evidence),
		}
		for i, w := range windows {
			f.Metric.Values[i] = clonePtr(w.det[d.id].metric)
		}

		s := decisions[d.id]
		switch s.State {
		case StateIgnored:
			f.State = StateIgnored
			f.Reason = s.Reason
		case StateAdopted:
			f.AdoptedAt = s.AdoptedAt
			f.Baseline = clonePtr(s.Baseline)
			f.State = adoptedState(windows, d.id, s, now, loc)
		default:
			if !r.hit {
				continue
			}
			f.State = StateNew
		}
		res.Findings = append(res.Findings, f)
	}
	slices.SortStableFunc(res.Findings, func(a, b Finding) int {
		if c := cmp.Compare(stateRank[a.State], stateRank[b.State]); c != 0 {
			return c
		}
		if c := cmp.Compare(impactSize(b.Impact), impactSize(a.Impact)); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})

	for _, g := range cur.good {
		res.Good = append(res.Good, Good{ID: g.ID, Params: maps.Clone(g.Params)})
	}
	return res
}

// adoptedState applies the recheck rule. After 7 local days the metric of the
// latest grid window that lies wholly after the adoption is compared with the
// baseline. Because the current window starts at local midnight six days ago,
// that window always exists once the 7 days have passed.
func adoptedState(windows []*windowResult, id string, s State, now int64, loc *time.Location) string {
	due := time.UnixMilli(s.AdoptedAt).In(loc).AddDate(0, 0, 7).UnixMilli()
	if now < due {
		return StateAdopted
	}
	for i := len(windows) - 1; i >= 0; i-- {
		if windows[i].from < s.AdoptedAt {
			continue
		}
		m := windows[i].det[id].metric
		// Nothing to measure, before or after, is no evidence of improvement.
		if m == nil || s.Baseline == nil {
			return StateNotImproved
		}
		// m <= 80% of the baseline, written so the boundary is exact.
		if *m*5 <= *s.Baseline*4 {
			return StateImproved
		}
		return StateNotImproved
	}
	return StateNotImproved
}

func impactSize(i Impact) float64 {
	switch i.Kind {
	case ImpactConfirmed:
		return i.USD
	case ImpactEstimated, ImpactUpperBound:
		return i.High
	}
	return 0
}

func clonePtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// query runs a read and counts it.
func (e *Engine) query(ctx context.Context, q string, args []any, row func(scan func(...any) error) error) error {
	e.queries.Add(1)
	rows, err := e.db.QueryContext(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("detect: query: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		if err := row(rows.Scan); err != nil {
			return fmt.Errorf("detect: scan: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("detect: query: %w", err)
	}
	return nil
}
