package insight

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/710leo/tokendot/internal/detect"
	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/pricing"
)

// Errors returned by the engine. The HTTP layer maps them to status codes.
var (
	ErrNotEnabled = errors.New("insight: model analysis is not enabled")
	ErrBusy       = errors.New("insight: a run is already in progress")
	ErrNotFound   = errors.New("insight: not found")
	ErrBadRequest = errors.New("insight: bad request")
	// ErrConsent: the recipient or the scope of the next run is not the one
	// the user confirmed.
	ErrConsent = errors.New("insight: confirm in Settings what is sent and to whom first")
	// ErrStale: a confirmation names a recipient or scope that is no longer
	// what the next run would use.
	ErrStale = errors.New("insight: the settings changed; look at what is sent again")
)

// Store is what this package needs from the database layer. *store.Store
// provides these methods under the same names; the row types here mirror the
// store's field for field so the caller can adapt them trivially.
type Store interface {
	Setting(ctx context.Context, key string) (string, bool, error)
	Reader() *sql.DB
	Review(ctx context.Context, sessionID string) (ReviewRow, bool, error)
	SaveReview(ctx context.Context, r ReviewRow) error
	Reports(ctx context.Context) ([]ReportMeta, error)
	Report(ctx context.Context, id string) (ReportRow, bool, error)
	SaveReport(ctx context.Context, r ReportRow) error
	RecordRequests(ctx context.Context, session model.Session, requests []model.Request) error
	SetSetting(ctx context.Context, key, value string) error
	InsightCounts(ctx context.Context) (reviews, reports int, err error)
	DeleteInsightData(ctx context.Context) error
}

// ReviewRow is one stored model reading of a session. Body is opaque JSON.
type ReviewRow struct {
	SessionID    string  `json:"session_id"`
	Fingerprint  string  `json:"fingerprint"`
	Reviewer     string  `json:"reviewer"`
	Body         string  `json:"body"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
	CreatedAt    int64   `json:"created_at"`
}

// ReportMeta identifies a stored report.
type ReportMeta struct {
	ID        string `json:"id"`
	From      int64  `json:"from"`
	To        int64  `json:"to"`
	CreatedAt int64  `json:"created_at"`
}

// ReportRow is a stored report. Body is opaque JSON.
type ReportRow struct {
	ReportMeta
	Body string `json:"body"`
}

// Findings is the part of the detection engine this package uses.
type Findings interface {
	Findings(ctx context.Context, q detect.Query) (detect.Result, error)
}

// Runner makes one model call through an agent command line.
type Runner interface {
	// Available reports whether the agent's command line can be used.
	Available(ctx context.Context, agent string) AgentCLI
	// Run sends the prompt and returns the JSON object that satisfies schema,
	// plus what the call consumed.
	Run(ctx context.Context, agent string, opts CallOpts, prompt string, schema []byte, timeout time.Duration) (json.RawMessage, CallUsage, error)
}

// CallOpts are the choices for one call; an empty field leaves the command
// line's own setting.
type CallOpts struct {
	Model  string
	Effort string
}

// CallUsage is what one model call consumed, as the command line reported it.
type CallUsage struct {
	Model                                                        string
	InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens int64
	CostUSD                                                      *float64 // nil when the command line did not report a cost
}

func (u CallUsage) empty() bool {
	return u.InputTokens == 0 && u.OutputTokens == 0 && u.CacheReadTokens == 0 && u.CacheWriteTokens == 0 && u.CostUSD == nil
}

// Options configures an Engine.
type Options struct {
	Store    Store
	Findings Findings
	Prices   *pricing.Table
	Runner   Runner // nil means the real command-line runner
	Logger   *slog.Logger
	Now      func() time.Time
}

// agents lists the agents in the order the status shows them.
var agents = []string{model.AgentClaudeCode, model.AgentCodex}

// Engine runs the model analysis. At most one run is in progress at a time.
type Engine struct {
	store    Store
	findings Findings
	prices   *pricing.Table
	runner   Runner
	log      *slog.Logger
	now      func() time.Time
	// metrics computes detector values that Findings leaves out because the
	// detector neither hit nor has a stored decision.
	metrics *detect.Engine
	digests digestCache

	// Per-call timeouts and review parallelism; fields so tests can shrink them.
	reviewTimeout time.Duration
	synthTimeout  time.Duration
	workers       int

	mu     sync.Mutex
	run    *Run               // the current or most recent run
	cancel context.CancelFunc // non-nil while a run is in progress
	lastID int64
	subs   map[chan Run]struct{}
	wg     sync.WaitGroup
}

// New returns an engine.
func New(o Options) *Engine {
	e := &Engine{
		store:         o.Store,
		findings:      o.Findings,
		prices:        o.Prices,
		runner:        o.Runner,
		log:           o.Logger,
		now:           o.Now,
		reviewTimeout: 120 * time.Second,
		synthTimeout:  300 * time.Second,
		workers:       5,
		subs:          map[chan Run]struct{}{},
	}
	if e.log == nil {
		e.log = slog.Default()
	}
	if e.now == nil {
		e.now = time.Now
	}
	if e.prices == nil {
		// Lookup on a nil table panics; an empty built-in table only means
		// costs that the command lines did not report stay unknown.
		if t, err := pricing.Builtin(); err == nil {
			e.prices = t
		}
	}
	if e.runner == nil {
		e.runner = NewCLIRunner(e.log)
	}
	e.metrics = detect.New(o.Store.Reader(), allDecided{}, e.prices)
	return e
}

// allDecided reports every detector as ignored. assemble() in the detection
// engine drops a detector that neither hit nor has a decision; with a
// decision on every detector, each one comes back with its metric values.
type allDecided struct{}

func (allDecided) List(context.Context) ([]detect.State, error) {
	ids := []string{
		detect.CacheRebuild, detect.PremiumReadonly, detect.ContextPressure, detect.LargeCommandOutput,
		detect.ToolFailureLoop, detect.RateLimited, detect.LongSessions, detect.AdvisorCost,
		detect.UnverifiedEdits, detect.OpenerWithoutAnchor,
	}
	out := make([]detect.State, len(ids))
	for i, id := range ids {
		out[i] = detect.State{Detector: id, State: detect.StateIgnored}
	}
	return out, nil
}

func (allDecided) Set(context.Context, detect.State) error {
	return errors.New("insight: decisions are read-only here")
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

// clis checks both command lines.
func (e *Engine) clis(ctx context.Context) map[string]AgentCLI {
	out := make(map[string]AgentCLI, len(agents))
	for _, a := range agents {
		out[a] = e.runner.Available(ctx, a)
	}
	return out
}

// found returns which agents' command lines are installed.
func found(clis map[string]AgentCLI) map[string]bool {
	out := map[string]bool{}
	for a, c := range clis {
		if c.Found {
			out[a] = true
		}
	}
	return out
}

// Status returns whether the analysis is on, the command lines, the current or
// last run and what the next run would send.
func (e *Engine) Status(ctx context.Context, tz string) (Status, error) {
	loc, err := location(tz)
	if err != nil {
		return Status{}, err
	}
	cfg, err := e.config(ctx)
	if err != nil {
		return Status{}, err
	}
	clis := e.clis(ctx)
	st := Status{Enabled: cfg.enabled, CLIs: make([]AgentCLI, 0, len(agents))}
	used, err := usedModels(ctx, querier{e.store.Reader()}, e.now().Add(-90*24*time.Hour))
	if err != nil {
		return Status{}, err
	}
	for _, a := range agents {
		st.CLIs = append(st.CLIs, withChoices(clis[a], used[a]))
	}
	e.mu.Lock()
	if e.run != nil {
		r := *e.run
		st.Run = &r
	}
	e.mu.Unlock()

	p, err := e.plan(ctx, loc, cfg, clis)
	if err != nil {
		return Status{}, err
	}
	st.Estimate = p.estimate()
	st.Consent = Consent{OK: cfg.consented(p.provider), Recipient: commandName(p.provider), Scope: cfg.scope()}
	if st.Stored.Reviews, st.Stored.Reports, err = e.store.InsightCounts(ctx); err != nil {
		return Status{}, err
	}
	return st, nil
}

// Confirm records that the user agreed to send the summaries through the
// recipient command line with the given scope. Both must be what the next
// run would use, so a confirmation given on an outdated preview is refused.
func (e *Engine) Confirm(ctx context.Context, recipient, scope string) error {
	cfg, err := e.config(ctx)
	if err != nil {
		return err
	}
	cur := commandName(cfg.providerFor(found(e.clis(ctx))))
	if recipient != cur || scope != cfg.scope() {
		return fmt.Errorf("%w: the next run sends through %s and reads %s sessions", ErrStale, cur, cfg.scope())
	}
	return e.store.SetSetting(ctx, settingConsent, cur+"|"+scope)
}

// DeleteData deletes every stored review and report. It refuses while a
// run is in progress, which would write new ones.
func (e *Engine) DeleteData(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cancel != nil {
		return ErrBusy
	}
	if err := e.store.DeleteInsightData(ctx); err != nil {
		return err
	}
	// The last run points at a report that is gone.
	e.run = nil
	return nil
}

// Preview lists the sessions the next run would read and returns the digest
// of one of them exactly as it would be sent: sessionID, or when that is
// empty the first one the run would send. It never calls a model.
func (e *Engine) Preview(ctx context.Context, tz, sessionID string) (Preview, error) {
	loc, err := location(tz)
	if err != nil {
		return Preview{}, err
	}
	cfg, err := e.config(ctx)
	if err != nil {
		return Preview{}, err
	}
	p, err := e.plan(ctx, loc, cfg, e.clis(ctx))
	if err != nil {
		return Preview{}, err
	}
	if len(p.items) == 0 {
		return Preview{}, ErrNotFound
	}
	pv := Preview{Recipient: commandName(p.provider), Scope: cfg.scope(), Sessions: make([]PreviewSession, len(p.items))}
	shown := -1
	for i, it := range p.items {
		pv.Sessions[i] = PreviewSession{
			SessionID: it.s.id, Title: it.s.title, Agent: it.s.agent, Project: it.s.project,
			Chars: utf8.RuneCountInString(it.d.text), Cached: it.cached != nil,
		}
		if shown < 0 && (it.s.id == sessionID || sessionID == "" && it.cached == nil) {
			shown = i
		}
	}
	if shown < 0 {
		if sessionID != "" {
			return Preview{}, fmt.Errorf("%w: session %s is not in the next run", ErrNotFound, sessionID)
		}
		shown = 0 // every session has a current review
	}
	it := p.items[shown]
	pv.SessionID, pv.Title, pv.Agent = it.s.id, it.s.title, it.s.agent
	pv.Digest, pv.Redacted = it.d.text, it.d.redacted
	return pv, nil
}

// Start begins a run and returns at once. The work continues in a goroutine
// that outlives the request; Cancel stops it.
func (e *Engine) Start(ctx context.Context, tz, language string) (Run, error) {
	loc, err := location(tz)
	if err != nil {
		return Run{}, err
	}
	if language == "" {
		language = "en"
	} else if !slices.Contains(Languages, language) {
		return Run{}, fmt.Errorf("%w: language %q", ErrBadRequest, language)
	}
	cfg, err := e.config(ctx)
	if err != nil {
		return Run{}, err
	}
	if !cfg.enabled {
		return Run{}, ErrNotEnabled
	}
	if !cfg.consented(cfg.providerFor(found(e.clis(ctx)))) {
		return Run{}, ErrConsent
	}

	e.mu.Lock()
	if e.cancel != nil {
		e.mu.Unlock()
		return Run{}, ErrBusy
	}
	started := e.now()
	id := e.nextIDLocked(started)
	runCtx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	e.run = &Run{ID: id, State: RunRunning, Step: "sampling"}
	r := *e.run
	e.publishLocked(r)
	e.wg.Add(1)
	e.mu.Unlock()

	go func() {
		defer e.wg.Done()
		reportID, err := e.execute(runCtx, id, started, loc, language, cfg)
		e.finish(runCtx, reportID, err)
		cancel()
	}()
	return r, nil
}

// nextIDLocked returns a sortable report ID that is unique within the
// process even when the clock does not move between runs.
func (e *Engine) nextIDLocked(t time.Time) string {
	ms := max(t.UnixMilli(), e.lastID+1)
	e.lastID = ms
	return fmt.Sprintf("r-%d", ms)
}

func (e *Engine) finish(ctx context.Context, reportID string, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.run
	switch {
	case err == nil:
		// A cancel that arrives after the report was saved changes nothing.
		r.State = RunDone
		r.ReportID = reportID
	case ctx.Err() != nil:
		r.State = RunCancelled
	default:
		r.State = RunFailed
		r.Error = err.Error()
		e.log.Warn("insight run failed", "run", r.ID, "err", err)
	}
	e.cancel = nil
	e.publishLocked(*r)
}

// update changes the current run and tells subscribers.
func (e *Engine) update(f func(r *Run)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	f(e.run)
	e.publishLocked(*e.run)
}

// Cancel stops the run in progress, if any.
func (e *Engine) Cancel() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cancel != nil {
		e.cancel()
	}
}

// Wait blocks until no run is in progress.
func (e *Engine) Wait() { e.wg.Wait() }

// subBuffer holds a few events per subscriber. When it is full the oldest
// event is dropped, so a slow reader never holds up a run and always ends up
// with the latest state.
const subBuffer = 8

// Subscribe returns a channel of run progress and a function that ends the
// subscription.
func (e *Engine) Subscribe() (<-chan Run, func()) {
	ch := make(chan Run, subBuffer)
	e.mu.Lock()
	e.subs[ch] = struct{}{}
	e.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			e.mu.Lock()
			delete(e.subs, ch)
			close(ch)
			e.mu.Unlock()
		})
	}
}

// publishLocked sends without blocking. It runs under e.mu, which is also
// what unsubscribing takes before closing, so a send never hits a closed
// channel, and no one else sends, so the drop-then-send cannot block.
func (e *Engine) publishLocked(r Run) {
	for ch := range e.subs {
		select {
		case ch <- r:
			continue
		default:
		}
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- r:
		default:
		}
	}
}

// Reports lists stored reports, newest first.
func (e *Engine) Reports(ctx context.Context) ([]ReportMeta, error) {
	return e.store.Reports(ctx)
}

// Report returns one report; "latest" is the newest.
func (e *Engine) Report(ctx context.Context, id string) (Report, error) {
	if id == "latest" {
		list, err := e.store.Reports(ctx)
		if err != nil {
			return Report{}, err
		}
		if len(list) == 0 {
			return Report{}, ErrNotFound
		}
		id = list[0].ID
	}
	row, ok, err := e.store.Report(ctx, id)
	if err != nil {
		return Report{}, err
	}
	if !ok {
		return Report{}, ErrNotFound
	}
	var r Report
	if err := json.Unmarshal([]byte(row.Body), &r); err != nil {
		return Report{}, fmt.Errorf("insight: report %s: %w", id, err)
	}
	return r, nil
}

// commandName is the command line that reads an agent's sessions.
func commandName(agent string) string {
	if agent == model.AgentCodex {
		return "codex"
	}
	return "claude"
}
