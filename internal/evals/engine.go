package evals

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/710leo/tokendot/internal/insight"
	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/pricing"
	"github.com/710leo/tokendot/internal/store"
)

// Errors returned by the engine. The HTTP layer maps them to status codes.
var (
	ErrBadRequest = errors.New("evals: bad request")
	ErrNotFound   = errors.New("evals: not found")
	ErrBusy       = errors.New("evals: a run is already in progress")
	// ErrNotEnabled: the user has not agreed to re-runs in the interface, or
	// not for one of the command lines asked for.
	ErrNotEnabled = errors.New("evals: re-running tasks is not enabled; the user turns it on in TokenDot, on the Evals page")
	// ErrInvalid: a task does not pass validation.
	ErrInvalid = errors.New("evals: a task does not pass validation")
	// ErrFinal: the vote was already cast.
	ErrFinal = errors.New("evals: this comparison was already voted on")
)

// BudgetError is returned for a run without a cost cap. It carries the
// estimate so that a caller can put a number to the user.
type BudgetError struct{ Estimate Estimate }

func (e *BudgetError) Error() string {
	return fmt.Sprintf("evals: a run needs a cost cap; it would take about $%.2f", e.Estimate.CostUSD)
}

// Store is what this package needs from the database layer.
type Store interface {
	Reader() *sql.DB
	Setting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string) error
	SessionFiles(ctx context.Context, id string) ([]store.SessionFile, error)
	RecordRequests(ctx context.Context, session model.Session, requests []model.Request) error

	SetEvalPick(ctx context.Context, sessionID string, on bool) error
	CreateEvalSet(ctx context.Context, set store.EvalSet, tasks []store.EvalTask) error
	AddEvalTasks(ctx context.Context, tasks []store.EvalTask) error
	DeleteEvalTask(ctx context.Context, setID, id string) error
	DeleteEvalSet(ctx context.Context, id string) error
	EvalSets(ctx context.Context) ([]store.EvalSet, error)
	SetEvalSetVersion(ctx context.Context, id string, version int, hash string) error
	EvalTasks(ctx context.Context, setID string) ([]store.EvalTask, error)
	SetEvalReview(ctx context.Context, setID, id, review, hash string, at int64) error
	SetEvalCheck(ctx context.Context, setID, id, hash string, ok bool, at int64) error

	CreateEvalRun(ctx context.Context, r store.EvalRun, tasks []store.EvalRunTask, contestants int) error
	UpdateEvalRun(ctx context.Context, r store.EvalRun) error
	InterruptEvalRuns(ctx context.Context, at int64) error
	EvalRuns(ctx context.Context, setID string) ([]store.EvalRun, error)
	EvalRun(ctx context.Context, id string) (store.EvalRun, error)
	EvalRunTasks(ctx context.Context, runID string) ([]store.EvalRunTask, error)
	EvalCells(ctx context.Context, runID string) ([]store.EvalCell, error)
	SaveEvalCell(ctx context.Context, c store.EvalCell) error
	EvalVotes(ctx context.Context, runID string) ([]store.EvalVote, error)
	AddEvalVote(ctx context.Context, v store.EvalVote) error
}

// Runner starts the user's agent command lines and scripts. *insight.CLIRunner
// is the real one; tests must not use it, because it finds the real claude and
// codex.
type Runner interface {
	Available(ctx context.Context, agent string) insight.AgentCLI
	// Run asks a model one question, for the judge.
	Run(ctx context.Context, agent string, opts insight.CallOpts, prompt string, schema []byte, timeout time.Duration) (json.RawMessage, insight.CallUsage, error)
	Command(ctx context.Context, agent string, args ...string) (*exec.Cmd, error)
	ScriptCommand(ctx context.Context, file string) (*exec.Cmd, error)
}

// Setting keys.
const (
	// settingConsent lists the command lines the user agreed to run tasks
	// with, e.g. "claude,codex". Only Confirm writes it; empty means off.
	settingConsent = "evals_consent"
	// SettingJudge names who judges, as "claude:<model>" or "codex:<model>";
	// "" picks a model that takes no part, "off" leaves it to tests and the user.
	SettingJudge = "evals_judge"
)

// agents are the command lines that can take part.
var agents = []string{model.AgentClaudeCode, model.AgentCodex}

// Options configures an Engine.
type Options struct {
	Store   Store
	Prices  *pricing.Table
	Runner  Runner // nil means the real command-line runner
	DataDir string
	Logger  *slog.Logger
	Now     func() time.Time
}

// Engine keeps the eval sets and runs them, one run at a time.
type Engine struct {
	store  Store
	prices *pricing.Table
	runner Runner
	dir    string // <data dir>/evals
	data   string
	log    *slog.Logger
	now    func() time.Time

	workers      int
	judgeTimeout time.Duration

	candMu sync.Mutex
	cands  map[candidateKey]Candidate

	// setMu keeps changes to the files of the sets apart: creating, deleting,
	// validating.
	setMu sync.Mutex

	sizeMu sync.Mutex
	sizes  map[string]*folderSize

	mu     sync.Mutex
	active *activeRun // nil when nothing runs
	lastID int64
	subs   map[chan Run]struct{}
	wg     sync.WaitGroup
}

// New returns an engine. It marks runs that an earlier process left unfinished.
func New(ctx context.Context, o Options) *Engine {
	e := &Engine{
		store: o.Store, prices: o.Prices, runner: o.Runner, data: o.DataDir, dir: filepath.Join(o.DataDir, "evals"),
		log: o.Logger, now: o.Now, workers: 2, judgeTimeout: 5 * time.Minute,
		cands: map[candidateKey]Candidate{}, sizes: map[string]*folderSize{}, subs: map[chan Run]struct{}{},
	}
	if e.log == nil {
		e.log = slog.Default()
	}
	if e.now == nil {
		e.now = time.Now
	}
	if e.runner == nil {
		e.runner = insight.NewCLIRunner(e.log)
	}
	if err := e.store.InterruptEvalRuns(ctx, e.now().UnixMilli()); err != nil {
		e.log.Warn("evals: marking interrupted runs", "err", err)
	}
	return e
}

// Pick marks or unmarks a session as a candidate for an eval set.
func (e *Engine) Pick(ctx context.Context, sessionID string, on bool) error {
	return e.store.SetEvalPick(ctx, sessionID, on)
}

// Picks lists the sessions the user marked.
func (e *Engine) Picks(ctx context.Context) ([]string, error) {
	out := []string{}
	err := querier{e.store.Reader()}.each(ctx, "SELECT session_id FROM eval_picks ORDER BY picked_at DESC", nil, func(scan func(...any) error) error {
		var id string
		if err := scan(&id); err != nil {
			return err
		}
		out = append(out, id)
		return nil
	})
	return out, err
}

// consent is the set of command lines the user agreed to.
func (e *Engine) consent(ctx context.Context) ([]string, error) {
	v, _, err := e.store.Setting(ctx, settingConsent)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, c := range strings.Split(v, ",") {
		if c != "" {
			out = append(out, c)
		}
	}
	return out, nil
}

// Confirm records that the user agreed to run tasks with these command lines.
// An empty list turns re-running off.
func (e *Engine) Confirm(ctx context.Context, recipients []string) error {
	known := []string{}
	for _, a := range agents {
		known = append(known, insight.CommandName(a))
	}
	out := []string{}
	for _, r := range recipients {
		if !slices.Contains(known, r) {
			return fmt.Errorf("%w: unknown command line %q", ErrBadRequest, r)
		}
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	slices.Sort(out)
	return e.store.SetSetting(ctx, settingConsent, strings.Join(out, ","))
}

// Status returns whether re-running is on, who can take part and what exists.
func (e *Engine) Status(ctx context.Context) (Status, error) {
	st := Status{SchemaVersion: SchemaVersion, Missing: []string{}, CLIs: []CLI{}, Dir: e.dir}
	var err error
	if st.Recipients, err = e.consent(ctx); err != nil {
		return st, err
	}
	st.Enabled = len(st.Recipients) > 0
	used, err := insight.UsedModels(ctx, e.store.Reader(), e.now().Add(-90*24*time.Hour))
	if err != nil {
		return st, err
	}
	for _, a := range agents {
		c := e.runner.Available(ctx, a)
		st.CLIs = append(st.CLIs, CLI{Agent: a, Found: c.Found, Version: c.Version, Models: orEmpty(used[a]), Efforts: orEmpty(insight.Efforts(a))})
		if name := insight.CommandName(a); c.Found && !slices.Contains(st.Recipients, name) {
			st.Missing = append(st.Missing, name)
		}
	}
	list, err := e.sessions(ctx, tierDays)
	if err != nil {
		return st, err
	}
	st.Baseline = baseline(list)
	sets, err := e.store.EvalSets(ctx)
	if err != nil {
		return st, err
	}
	runs, err := e.store.EvalRuns(ctx, "")
	if err != nil {
		return st, err
	}
	st.Sets, st.Runs, st.Bytes = len(sets), len(runs), e.size(e.dir)
	if id := e.activeID(); id != "" {
		if r, err := e.run(ctx, id); err == nil {
			st.Run = &r
		}
	}
	return st, nil
}

// baseline is the command line, model and effort of the most sessions.
func baseline(list []Session) *Contestant {
	count := map[Contestant]int{}
	for _, s := range list {
		if slices.Contains(agents, s.Agent) && s.Model != "" {
			count[Contestant{Agent: s.Agent, Model: s.Model, Effort: s.Effort}]++
		}
	}
	var best *Contestant
	for c, n := range count {
		if best == nil || cmp.Or(cmp.Compare(n, count[*best]), cmp.Compare(best.Model, c.Model), cmp.Compare(best.Effort, c.Effort)) > 0 {
			best = &c
		}
	}
	return best
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// folderSize is a folder's size as last measured.
type folderSize struct {
	bytes   int64
	at      time.Time
	running bool
}

// size returns how much a folder holds, or -1 while that is being measured for
// the first time. Snapshots with their dependencies can be hundreds of
// thousands of files, so nobody waits for it.
func (e *Engine) size(dir string) int64 {
	e.sizeMu.Lock()
	defer e.sizeMu.Unlock()
	s := e.sizes[dir]
	if s == nil {
		s = &folderSize{bytes: -1}
		e.sizes[dir] = s
	}
	if !s.running && e.now().Sub(s.at) > 5*time.Minute {
		s.running = true
		go func() {
			n := dirSize(dir)
			e.sizeMu.Lock()
			s.bytes, s.at, s.running = n, e.now(), false
			e.sizeMu.Unlock()
		}()
	}
	return s.bytes
}

func (e *Engine) forgetSizes() {
	e.sizeMu.Lock()
	clear(e.sizes)
	e.sizeMu.Unlock()
}

// Wait blocks until no run is in progress.
func (e *Engine) Wait() { e.wg.Wait() }

// DeleteData deletes every eval set with its runs. The user's picks stay.
func (e *Engine) DeleteData(ctx context.Context) error {
	sets, err := e.store.EvalSets(ctx)
	if err != nil {
		return err
	}
	for _, s := range sets {
		if err := e.DeleteSet(ctx, s.ID); err != nil {
			return err
		}
	}
	// What is left are folders of sets that were never finished.
	return os.RemoveAll(e.dir)
}
