package insight

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

// planItem is one sampled session and what reading it involves.
type planItem struct {
	s           *sessionRow
	d           digest
	fingerprint string
	cached      *ReviewRow // a stored review whose fingerprint is current
}

// plan is what a run would do. Status, Preview and Start all build it the
// same way, so the preview and the estimate describe the run exactly.
type plan struct {
	*sampling
	now   time.Time
	found map[string]bool // agents whose command line was found
	// provider is the agent whose command line reads every session, whichever
	// agent ran it, and writes the report.
	provider string
	model    string // the review model; "" is the provider's default
	effort   string // the review effort; "" is the provider's own setting
	items    []planItem
}

func (e *Engine) plan(ctx context.Context, loc *time.Location, cfg config, clis map[string]AgentCLI) (*plan, error) {
	p := &plan{now: e.now(), found: found(clis)}
	p.provider = cfg.providerFor(p.found)
	p.model = cfg.modelFor(p.provider)
	p.effort = cfg.effortFor(p.provider)
	// One command line reads them all, so every agent's sessions qualify. Before
	// it is set up the preview still shows what would be sent.
	reviewable := map[string]bool{model.AgentClaudeCode: true, model.AgentCodex: true}
	sp, err := e.sample(ctx, p.now, loc, cfg.sample, reviewable)
	if err != nil {
		return nil, err
	}
	p.sampling = sp
	for _, s := range sp.picked {
		d, err := e.buildDigest(ctx, sp.sessions, s, loc)
		if err != nil {
			return nil, err
		}
		it := planItem{s: s, d: d}
		it.fingerprint = fingerprint(s, p.provider, p.model, p.effort)
		row, ok, err := e.store.Review(ctx, s.id)
		if err != nil {
			return nil, fmt.Errorf("insight: stored review: %w", err)
		}
		if ok && row.Fingerprint == it.fingerprint {
			it.cached = &row
		}
		p.items = append(p.items, it)
	}
	return p, nil
}

// fingerprint identifies what a review was made from: the session as of its
// last activity, the prompt version and who reviewed it (command line, model
// and effort).
func fingerprint(s *sessionRow, provider, mdl, effort string) string {
	fp := fmt.Sprintf("%d|%s|%s/%s", s.lastAt, promptVersion, provider, cmp.Or(mdl, "default"))
	if effort != "" {
		fp += "/" + effort
	}
	return fp
}

// Fixed input overhead of one call, on top of the prompt: even in an empty
// directory the command line sends its own system prompt, the user's global
// settings and instruction files. Measured on 2026-11-20 with one tiny
// synthetic review each: claude 2.1.311 with haiku reported about 39k input
// tokens including cache reads and writes (17k on a second call), codex
// 0.170.0 about 26k, of which roughly 2-4k was the prompt itself.
const (
	callOverheadClaude = 35_000
	callOverheadCodex  = 22_000
)

func callOverhead(agent string) int64 {
	if agent == model.AgentCodex {
		return callOverheadCodex
	}
	return callOverheadClaude
}

// estimate is the rough cost of running the plan.
func (p *plan) estimate() Estimate {
	est := Estimate{Eligible: p.eligible, Sampled: len(p.items)}
	if len(p.items) == 0 {
		return est
	}
	for _, it := range p.items {
		if it.cached != nil {
			est.Cached++
			continue
		}
		est.Calls++
		est.InputTokens += estimateTokens(reviewPrompt(it.d.text)) + callOverhead(p.provider)
	}
	// The synthesis input is about a few hundred tokens per session.
	est.Calls++
	est.InputTokens += estimateTokens(synthesisPromptText) + 2000 + int64(len(p.items))*350 + callOverhead(p.provider)
	return est
}

// estimateTokens guesses a token count: about four characters per token for
// ASCII text and one per character otherwise.
func estimateTokens(s string) int64 {
	var ascii, other int64
	for _, r := range s {
		if r < 128 {
			ascii++
		} else {
			other++
		}
	}
	return ascii/4 + other
}

// recorder records the run's own model calls as requests and totals them.
type recorder struct {
	e       *Engine
	runID   string
	started time.Time

	mu    sync.Mutex
	seq   int
	total RunUsage
}

// record stores one call and returns its cost, nil when unknown. A failed
// call may still have consumed tokens, so it is recorded whenever the
// command line reported anything.
func (r *recorder) record(ctx context.Context, agent string, u CallUsage) *float64 {
	end := r.e.now()
	r.mu.Lock()
	r.seq++
	seq := r.seq
	r.total.Calls++
	r.mu.Unlock()
	if u.empty() {
		return nil
	}
	sess := model.Session{
		ID:        agent + ":tokendot-insight-" + r.runID,
		Agent:     agent,
		Title:     "TokenDot model analysis",
		StartedAt: r.started.UnixMilli(),
		LastAt:    end.UnixMilli(),
	}
	req := model.Request{
		ID:               fmt.Sprintf("%s:%d", sess.ID, seq),
		SessionID:        sess.ID,
		Agent:            agent,
		TS:               end.UnixMilli(),
		Model:            cmp.Or(u.Model, "unknown"),
		Origin:           model.OriginTokenDot,
		Kind:             model.KindMessage,
		InputTokens:      u.InputTokens,
		OutputTokens:     u.OutputTokens,
		CacheReadTokens:  u.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens,
	}
	req.CostUSD = u.CostUSD
	if req.CostUSD == nil && r.e.prices != nil {
		req.CostUSD = r.e.prices.Cost(req)
	}
	r.mu.Lock()
	r.total.InputTokens += u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
	r.total.OutputTokens += u.OutputTokens
	if req.CostUSD != nil {
		r.total.CostUSD += *req.CostUSD
	}
	r.mu.Unlock()
	// The usage is worth keeping even if the run is being cancelled.
	if err := r.e.store.RecordRequests(context.WithoutCancel(ctx), sess, []model.Request{req}); err != nil {
		r.e.log.Warn("insight: recording usage", "run", r.runID, "err", err)
	}
	return req.CostUSD
}

func (r *recorder) usage() RunUsage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.total
}

// reviewed is a sampled session with its review.
type reviewed struct {
	s *sessionRow
	r Review
}

// execute performs one run and returns the new report's ID.
func (e *Engine) execute(ctx context.Context, runID string, started time.Time, loc *time.Location, language string, cfg config) (string, error) {
	p, err := e.plan(ctx, loc, cfg, e.clis(ctx))
	if err != nil {
		return "", err
	}
	if !p.found[p.provider] {
		return "", fmt.Errorf("the %s command line was not found", commandName(p.provider))
	}
	// Start checked this too, but a command line may have been installed
	// since, changing whom "default" sends to.
	if !cfg.consented(p.provider) {
		return "", ErrConsent
	}
	if len(p.items) == 0 {
		return "", errors.New("no session in this period qualifies for reading")
	}
	e.update(func(r *Run) { r.Step, r.Total = "reviewing", len(p.items) })
	rec := &recorder{e: e, runID: runID, started: started}

	results := make([]*Review, len(p.items))
	errs := make([]error, len(p.items))
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(e.workers, len(p.items)) {
		wg.Go(func() {
			for i := range next {
				rv, err := e.reviewOne(ctx, p, p.items[i], rec)
				if err == nil {
					results[i] = &rv
				} else {
					errs[i] = err
				}
				e.update(func(r *Run) { r.Done++ })
			}
		})
	}
feed:
	for i := range p.items {
		select {
		case next <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(next)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var done []reviewed
	failed := 0
	for i, it := range p.items {
		if results[i] == nil {
			failed++
			e.log.Warn("insight: session review failed", "run", runID, "session", it.s.id, "err", errs[i])
			continue
		}
		done = append(done, reviewed{s: it.s, r: *results[i]})
	}
	if failed*2 > len(p.items) {
		return "", fmt.Errorf("%d of %d session reviews failed; first error: %v", failed, len(p.items), firstErr(errs))
	}

	e.update(func(r *Run) { r.Step = "writing" })
	rep, err := e.writeReport(ctx, p, loc, language, cfg, done, rec)
	if err != nil {
		return "", err
	}
	rep.ID = runID
	rep.FailedReviews = failed
	rep.CreatedAt = e.now().UnixMilli()
	rep.Usage = rec.usage()
	body, err := json.Marshal(rep)
	if err != nil {
		return "", err
	}
	row := ReportRow{ReportMeta: ReportMeta{ID: rep.ID, From: rep.From, To: rep.To, CreatedAt: rep.CreatedAt}, Body: string(body)}
	if err := e.store.SaveReport(context.WithoutCancel(ctx), row); err != nil {
		return "", fmt.Errorf("saving the report: %w", err)
	}
	if failed > 0 {
		e.log.Info("insight: report written with skipped sessions", "run", runID, "skipped", failed)
	}
	return rep.ID, nil
}

func firstErr(errs []error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// reviewOne returns a session's review, from the cache when its fingerprint
// is current, otherwise by asking the model.
func (e *Engine) reviewOne(ctx context.Context, p *plan, it planItem, rec *recorder) (Review, error) {
	if it.cached != nil {
		var rv Review
		if err := json.Unmarshal([]byte(it.cached.Body), &rv); err == nil {
			rv.SessionID = it.s.id
			return rv, nil
		}
	}
	raw, u, err := e.runner.Run(ctx, p.provider, CallOpts{Model: p.model, Effort: p.effort}, reviewPrompt(it.d.text), reviewSchema, e.reviewTimeout)
	cost := rec.record(ctx, p.provider, u)
	if err != nil {
		return Review{}, err
	}
	rv, err := parseReview(raw, it.d.prompts)
	if err != nil {
		return Review{}, err
	}
	rv.SessionID = it.s.id
	body, err := json.Marshal(rv)
	if err != nil {
		return Review{}, err
	}
	row := ReviewRow{
		SessionID:    it.s.id,
		Fingerprint:  it.fingerprint,
		Reviewer:     p.provider + "/" + cmp.Or(u.Model, p.model, "default"),
		Body:         string(body),
		InputTokens:  u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens,
		OutputTokens: u.OutputTokens,
		CreatedAt:    e.now().UnixMilli(),
	}
	if cost != nil {
		row.CostUSD = *cost
	}
	if err := e.store.SaveReview(context.WithoutCancel(ctx), row); err != nil {
		return Review{}, fmt.Errorf("saving review: %w", err)
	}
	return rv, nil
}
