package evals

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/710leo/tokendot/internal/insight"
	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/store"
)

const (
	maxContestants = 4
	// capFactor turns the estimate into the suggested cost cap.
	capFactor = 1.5
	// judgeOverhead is what one judging call sends besides the diffs: the
	// command line's own prompt and the user's global instructions.
	judgeOverhead = 35_000
	judgeOutput   = 600
	// minGrant is the least money worth starting a task with.
	minGrant = 0.05
)

// StartRequest asks for a run.
type StartRequest struct {
	Set         string       `json:"set"`
	Contestants []Contestant `json:"contestants"` // the first is the baseline
	MaxCostUSD  float64      `json:"max_cost_usd"`
	Language    string       `json:"language"` // of the judge's reasons
}

// lineup is a checked StartRequest.
type lineup struct {
	set    Set
	tasks  []Task // those that would run
	rows   map[string]store.EvalTask
	who    []Contestant
	judge  judge
	report Estimate
}

func (e *Engine) lineup(ctx context.Context, req StartRequest) (lineup, error) {
	var l lineup
	if n := len(req.Contestants); n < 2 || n > maxContestants {
		return l, fmt.Errorf("%w: give 2 to %d contestants, the baseline first", ErrBadRequest, maxContestants)
	}
	for i, c := range req.Contestants {
		c.Version = ""
		if err := checkContestant(c); err != nil {
			return l, err
		}
		if slices.Contains(l.who, c) {
			return l, fmt.Errorf("%w: contestant %d is there twice", ErrBadRequest, i+1)
		}
		l.who = append(l.who, c)
	}
	var err error
	if l.set, err = e.Set(ctx, req.Set); err != nil {
		return l, err
	}
	rows, err := e.store.EvalTasks(ctx, l.set.ID)
	if err != nil {
		return l, err
	}
	l.rows = map[string]store.EvalTask{}
	for _, r := range rows {
		l.rows[r.ID] = r
	}
	got, err := e.consent(ctx)
	if err != nil {
		return l, err
	}
	setting, _, err := e.store.Setting(ctx, SettingJudge)
	if err != nil {
		return l, err
	}
	l.judge, err = pickJudge(setting, l.who, func(a string) bool {
		return slices.Contains(got, insight.CommandName(a)) && e.runner.Available(ctx, a).Found
	}, insight.CodexDefaultModel())
	if err != nil {
		return l, err
	}

	est := Estimate{Judge: l.judge.name()}
	for _, t := range l.set.Tasks {
		switch {
		case t.Review == ReviewRejected:
			est.Skipped++
			continue
		case !t.Valid:
			est.Invalid++
		}
		if t.Review != ReviewApproved {
			est.Unreviewed++
		}
		l.tasks = append(l.tasks, t)
	}
	est.Tasks, est.Cells = len(l.tasks), len(l.tasks)*len(l.who)
	now := e.now().UnixMilli()
	price := func(agent, mdl string, r model.Request, fallback float64) float64 {
		r.Agent, r.Model, r.TS = agent, mdl, now
		if e.prices != nil {
			if c := e.prices.Cost(r); c != nil {
				return *c
			}
		}
		est.Unpriced = true
		return fallback
	}
	for _, c := range l.who {
		cc := ContestantCost{Contestant: c}
		for _, t := range l.tasks {
			r := l.rows[t.ID]
			cc.CostUSD += price(c.Agent, c.Model, model.Request{InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
				CacheReadTokens: r.CacheReadTokens, CacheWriteTokens: r.CacheWriteTokens}, r.CostUSD)
			est.DurationMS += min(r.ActiveMS, defaultTaskTimeout*1000)
		}
		est.CostUSD += cc.CostUSD
		est.Contestants = append(est.Contestants, cc)
	}
	if !l.judge.none() {
		for _, t := range l.tasks {
			// The two answers are taken to be as long as the reference.
			var size int64
			if info, err := os.Stat(filepath.Join(t.Dir, pathPatch)); err == nil {
				size = min(info.Size(), maxJudged)
			}
			call := price(l.judge.agent, l.judge.model, model.Request{InputTokens: judgeOverhead + 3*size/4, OutputTokens: judgeOutput}, 0)
			est.CostUSD += 2 * call * float64(len(l.who)-1)
		}
	}
	est.DurationMS /= int64(e.workers)
	est.MaxCostUSD = max(1, math.Ceil(est.CostUSD*capFactor))
	l.report = est
	return l, nil
}

// Estimate says what a run would take. It starts nothing.
func (e *Engine) Estimate(ctx context.Context, req StartRequest) (Estimate, error) {
	l, err := e.lineup(ctx, req)
	return l.report, err
}

// activeRun is the run in progress.
type activeRun struct {
	e       *Engine
	row     store.EvalRun // under mu once it runs
	who     []Contestant
	judge   judge
	tasks   []store.EvalRunTask
	sources map[string]store.EvalTask
	cancel  context.CancelFunc

	mu       sync.Mutex
	quit     bool   // the program ends
	stop     string // RunPaused or RunStopped: no new task starts
	reason   string
	reserved float64
	running  int
	cells    map[cellKey]*store.EvalCell
	judged   map[cellKey]bool
	seq      int
}

type cellKey struct {
	task       string
	contestant int
}

func (e *Engine) activeID() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active == nil {
		return ""
	}
	return e.active.row.ID
}

func (e *Engine) activeSet() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active == nil {
		return ""
	}
	return e.active.row.SetID
}

// allowed checks that the user agreed to every command line that would run.
func (e *Engine) allowed(ctx context.Context, who []Contestant) error {
	got, err := e.consent(ctx)
	if err != nil {
		return err
	}
	for _, c := range who {
		if !slices.Contains(got, insight.CommandName(c.Agent)) {
			return ErrNotEnabled
		}
	}
	return nil
}

// Start begins a run and returns at once. The work goes on in the background;
// Cancel and Pause end it early.
func (e *Engine) Start(ctx context.Context, req StartRequest) (Run, error) {
	l, err := e.lineup(ctx, req)
	if err != nil {
		return Run{}, err
	}
	if err := e.allowed(ctx, l.who); err != nil {
		return Run{}, err
	}
	if len(l.tasks) == 0 {
		return Run{}, fmt.Errorf("%w: the set has no task to run", ErrBadRequest)
	}
	if req.MaxCostUSD <= 0 || math.IsNaN(req.MaxCostUSD) || math.IsInf(req.MaxCostUSD, 0) {
		return Run{}, &BudgetError{l.report}
	}
	if l.report.Invalid > 0 {
		return Run{}, fmt.Errorf("%w: %d of %d tasks", ErrInvalid, l.report.Invalid, len(l.tasks))
	}
	for i := range l.who {
		c := e.runner.Available(ctx, l.who[i].Agent)
		if !c.Found {
			return Run{}, fmt.Errorf("%w: the %s command line was not found", ErrBadRequest, insight.CommandName(l.who[i].Agent))
		}
		l.who[i].Version = c.Version
	}
	who, err := json.Marshal(l.who)
	if err != nil {
		return Run{}, err
	}
	now := e.now()
	row := store.EvalRun{
		SetID: l.set.ID, SetName: l.set.Name, SetVersion: l.set.Version, State: RunRunning, StartedAt: now.UnixMilli(),
		Contestants: string(who), JudgeAgent: l.judge.agent, JudgeModel: l.judge.model, Language: cmp.Or(req.Language, "en"), MaxCostUSD: req.MaxCostUSD,
	}
	var tasks []store.EvalRunTask
	for i, t := range l.tasks {
		tasks = append(tasks, store.EvalRunTask{TaskID: t.ID, Seq: i, Title: t.Title, Tier: t.Tier, SessionID: t.SessionID,
			Approved: t.Review == ReviewApproved, HasTests: t.HasTests, StartCommit: t.Start.Commit, StartBranch: t.Start.Branch,
			StartExact: t.Start.Exact, ActiveMS: t.Original.ActiveMS, CostUSD: t.Original.CostUSD, Tokens: t.Original.Tokens,
			ToolCalls: t.Original.ToolCalls, HumanTurns: t.Original.HumanTurns, Corrections: t.Original.Corrections})
	}
	return e.launch(ctx, row, l.who, l.judge, tasks, l.rows, true)
}

// Continue finishes a run that ended early: it runs the cells that failed or
// never started. maxCost is the new cap for the whole run.
func (e *Engine) Continue(ctx context.Context, id string, maxCost float64) (Run, error) {
	row, err := e.runRow(ctx, id)
	if err != nil {
		return Run{}, err
	}
	who, err := contestantsOf(row)
	if err != nil {
		return Run{}, err
	}
	if err := e.allowed(ctx, who); err != nil {
		return Run{}, err
	}
	if !(maxCost > row.CostUSD) || math.IsInf(maxCost, 0) {
		return Run{}, fmt.Errorf("%w: the cap must be above the $%.2f already spent", ErrBadRequest, row.CostUSD)
	}
	// Tasks changed in between would put two different tasks in one row.
	set, err := e.loadSet(ctx, row.SetID)
	if err != nil {
		return Run{}, err
	}
	if set.Version != row.SetVersion {
		return Run{}, fmt.Errorf("%w: the set changed since this run; start a new run", ErrBadRequest)
	}
	tasks, err := e.store.EvalRunTasks(ctx, id)
	if err != nil {
		return Run{}, err
	}
	rows, err := e.store.EvalTasks(ctx, row.SetID)
	if err != nil {
		return Run{}, err
	}
	sources := map[string]store.EvalTask{}
	for _, r := range rows {
		sources[r.ID] = r
	}
	row.State, row.StopReason, row.Error, row.FinishedAt, row.MaxCostUSD = RunRunning, "", "", 0, maxCost
	return e.launch(ctx, row, who, judge{row.JudgeAgent, row.JudgeModel}, tasks, sources, false)
}

func (e *Engine) launch(ctx context.Context, row store.EvalRun, who []Contestant, j judge, tasks []store.EvalRunTask, sources map[string]store.EvalTask, fresh bool) (Run, error) {
	runCtx, cancel := context.WithCancel(context.Background())
	ar := &activeRun{e: e, who: who, judge: j, tasks: tasks, sources: sources, cancel: cancel,
		cells: map[cellKey]*store.EvalCell{}, judged: map[cellKey]bool{}}
	e.mu.Lock()
	if e.active != nil {
		e.mu.Unlock()
		cancel()
		return Run{}, ErrBusy
	}
	if fresh {
		row.ID = e.nextIDLocked(e.now())
	}
	ar.row = row
	e.active = ar
	e.mu.Unlock()
	fail := func(err error) (Run, error) {
		cancel()
		e.mu.Lock()
		e.active = nil
		e.mu.Unlock()
		return Run{}, err
	}
	if fresh {
		if err := e.store.CreateEvalRun(ctx, row, tasks, len(who)); err != nil {
			return fail(err)
		}
		// The run keeps its own copy of what it asked, so that its results can
		// still be read after the set changed.
		for _, t := range tasks {
			from, to := filepath.Join(e.dir, row.SetID, t.TaskID), e.answerDir(row.SetID, row.ID, t.TaskID)
			for src, dst := range map[string]string{fileInstruction: fileInstruction, fileTask: fileTask, pathPatch: "reference.patch"} {
				if err := os.MkdirAll(to, 0o700); err != nil {
					return fail(err)
				}
				if err := copyFile(filepath.Join(from, src), filepath.Join(to, dst), 0o600); err != nil {
					return fail(err)
				}
			}
		}
	} else if err := e.store.UpdateEvalRun(ctx, row); err != nil {
		return fail(err)
	}
	cells, err := e.store.EvalCells(ctx, row.ID)
	if err != nil {
		return fail(err)
	}
	for _, c := range cells {
		if c.State != CellDone {
			c = store.EvalCell{RunID: c.RunID, TaskID: c.TaskID, Contestant: c.Contestant, State: CellPending}
			if err := e.store.SaveEvalCell(ctx, c); err != nil {
				return fail(err)
			}
		}
		ar.cells[cellKey{c.TaskID, c.Contestant}] = &c
	}
	votes, err := e.store.EvalVotes(ctx, row.ID)
	if err != nil {
		return fail(err)
	}
	for _, v := range votes {
		if v.Voter == ByJudge {
			ar.judged[cellKey{v.TaskID, v.Contestant}] = true
		}
	}
	r, err := e.run(ctx, row.ID)
	if err != nil {
		return fail(err)
	}
	e.publish(r)
	e.wg.Go(func() {
		defer cancel()
		ar.execute(runCtx)
	})
	return r, nil
}

// nextIDLocked returns a sortable run ID, unique within the process even when
// the clock does not move between two runs.
func (e *Engine) nextIDLocked(t time.Time) string {
	ms := max(t.UnixMilli(), e.lastID+1)
	e.lastID = ms
	return "run-" + strconv.FormatInt(ms, 10)
}

func (e *Engine) answerDir(set, run, task string) string {
	return filepath.Join(e.dir, set, dirRuns, run, task)
}

// answers is where the run keeps a task's answers.
func (ar *activeRun) answers(task string) string {
	return ar.e.answerDir(ar.row.SetID, ar.row.ID, task)
}

// execute runs the pending cells and the missing judgments. The contestants of
// a task run one right after the other, and take turns in going first, so that
// a slow hour at the provider hits them alike.
func (ar *activeRun) execute(ctx context.Context) {
	var jobs []cellKey
	for _, t := range ar.tasks {
		for i := range ar.who {
			k := cellKey{t.TaskID, (i + t.Seq) % len(ar.who)}
			if ar.cells[k].State != CellDone {
				jobs = append(jobs, k)
			}
		}
	}
	byID := map[string]store.EvalRunTask{}
	for _, t := range ar.tasks {
		byID[t.TaskID] = t
		ar.judgeReady(ctx, t) // left over from before the run was continued
	}
	next := make(chan cellKey)
	var wg sync.WaitGroup
	for range min(ar.e.workers, len(jobs)) {
		wg.Go(func() {
			for k := range next {
				ar.do(ctx, byID[k.task], k)
				ar.judgeReady(ctx, byID[k.task])
			}
		})
	}
feed:
	for _, k := range jobs {
		select {
		case next <- k:
		case <-ctx.Done():
			break feed
		}
	}
	close(next)
	wg.Wait()
	ar.finish(ctx)
}

func (ar *activeRun) finish(ctx context.Context) {
	e := ar.e
	ar.mu.Lock()
	ar.row.State, ar.row.StopReason = RunDone, ""
	left := false
	for _, c := range ar.cells {
		left = left || c.State == CellPending
	}
	switch {
	case ctx.Err() != nil && ar.quit:
		ar.row.State = RunInterrupted
	case ctx.Err() != nil:
		ar.row.State = RunCancelled
	case ar.stop != "" && (left || ar.reason != ""):
		ar.row.State, ar.row.StopReason = ar.stop, ar.reason
	}
	ar.row.FinishedAt = e.now().UnixMilli()
	row := ar.row
	ar.mu.Unlock()
	bg := context.WithoutCancel(ctx)
	if err := e.store.UpdateEvalRun(bg, row); err != nil {
		e.log.Error("evals: saving the end of a run", "run", row.ID, "err", err)
	}
	e.forgetSizes()
	e.mu.Lock()
	e.active = nil
	e.mu.Unlock()
	ar.publish(bg)
}

func (ar *activeRun) publish(ctx context.Context) {
	r, err := ar.e.run(context.WithoutCancel(ctx), ar.row.ID)
	if err != nil {
		ar.e.log.Warn("evals: reading a run", "run", ar.row.ID, "err", err)
		return
	}
	ar.e.publish(r)
}

// halt keeps new tasks from starting; those running finish.
func (ar *activeRun) halt(state, reason string) {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	if ar.stop == "" || ar.stop == RunPaused {
		ar.stop, ar.reason = state, reason
	}
}

// grant sets money aside for a task: what is left, shared with the other
// worker. ok is false when the run must not start another task.
func (ar *activeRun) grant() (float64, bool) {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	if ar.stop != "" {
		return 0, false
	}
	left := ar.row.MaxCostUSD - ar.row.CostUSD - ar.reserved
	g := left / float64(max(1, ar.e.workers-ar.running))
	if g < minGrant {
		ar.stop, ar.reason = RunStopped, StopBudget
		return 0, false
	}
	ar.reserved += g
	ar.running++
	return g, true
}

func (ar *activeRun) release(g float64) {
	ar.mu.Lock()
	ar.reserved -= g
	ar.running--
	ar.mu.Unlock()
}

func (ar *activeRun) save(ctx context.Context, c store.EvalCell) {
	ar.mu.Lock()
	*ar.cells[cellKey{c.TaskID, c.Contestant}] = c
	ar.mu.Unlock()
	if err := ar.e.store.SaveEvalCell(context.WithoutCancel(ctx), c); err != nil {
		ar.e.log.Error("evals: saving a result", "run", c.RunID, "task", c.TaskID, "err", err)
	}
	ar.publish(ctx)
}

// do runs one cell.
func (ar *activeRun) do(ctx context.Context, t store.EvalRunTask, k cellKey) {
	if ctx.Err() != nil {
		return
	}
	g, ok := ar.grant()
	if !ok {
		return
	}
	defer ar.release(g)
	c := store.EvalCell{RunID: ar.row.ID, TaskID: k.task, Contestant: k.contestant, State: CellRunning, StartedAt: ar.e.now().UnixMilli()}
	ar.save(ctx, c)
	c, message := ar.cell(ctx, t, c, g)
	if ctx.Err() != nil {
		c = store.EvalCell{RunID: c.RunID, TaskID: c.TaskID, Contestant: c.Contestant, State: CellPending, CostUSD: c.CostUSD}
	}
	file := filepath.Join(ar.answers(k.task), strconv.Itoa(k.contestant)+".error.txt")
	if message != "" {
		if err := writeFile(file, []byte(message)); err != nil {
			ar.e.log.Warn("evals: saving an error", "err", err)
		}
	} else {
		_ = os.Remove(file)
	}
	switch c.Fail {
	case FailBudget:
		ar.halt(RunStopped, StopBudget)
	case FailRateLimit:
		// Every further task would fail the same way until the limit resets.
		ar.halt(RunStopped, StopRateLimit)
	}
	ar.save(ctx, c)
}

func (ar *activeRun) cell(ctx context.Context, t store.EvalRunTask, c store.EvalCell, budget float64) (store.EvalCell, string) {
	e, who, src := ar.e, ar.who[c.Contestant], ar.sources[t.TaskID]
	failed := func(why string, err error) (store.EvalCell, string) {
		c.State, c.Fail = CellFailed, why
		return c, err.Error()
	}
	dir, answers := filepath.Join(e.dir, ar.row.SetID, t.TaskID), ar.answers(t.TaskID)
	tf, err := readTask(answers)
	if err != nil {
		return failed(FailSetup, err)
	}
	instruction, err := os.ReadFile(filepath.Join(answers, fileInstruction))
	if err != nil {
		return failed(FailSetup, err)
	}
	w, err := newWorkspace(dir, cmp.Or(src.Project, "repo"))
	if err != nil {
		return failed(FailSetup, err)
	}
	defer w.remove()

	a, err := e.attempt(ctx, who, w, src.Repo, string(instruction), seconds(tf.Agent.TimeoutSec), budget)
	c.DurationMS, c.TTFTMS, c.ToolCalls = a.duration.Milliseconds(), a.ttft, a.toolCalls
	c.Tokens = a.usage.InputTokens + a.usage.OutputTokens + a.usage.CacheReadTokens + a.usage.CacheWriteTokens
	c.CostUSD = ar.spend(ctx, who.Agent, who.Effort, a.usage)
	if err != nil {
		return failed(FailSetup, err)
	}
	patch, changes, err := workDiff(ctx, w.repo, src.Snapshot)
	if err != nil {
		return failed(FailSetup, fmt.Errorf("reading the changes: %w", err))
	}
	c.Files, c.LinesAdded, c.LinesRemoved = totals(changes)
	name := filepath.Join(answers, strconv.Itoa(c.Contestant))
	if err := writeFile(name+".patch", patch); err != nil {
		return failed(FailSetup, err)
	}
	if a.fail != "" {
		c.State, c.Fail = CellFailed, a.fail
		return c, cmp.Or(a.message, a.fail)
	}
	c.State, c.Tests = CellDone, TestNone
	if t.HasTests {
		out, passed, err := e.runTests(ctx, dir, w, seconds(tf.Verifier.TimeoutSec))
		if err != nil {
			return failed(FailTests, err)
		}
		if err := writeFile(name+".tests.txt", []byte(out)); err != nil {
			return failed(FailTests, err)
		}
		if c.Tests = TestFail; passed {
			c.Tests = TestPass
		}
	}
	return c, ""
}

// spend records what a call used, as TokenDot's own usage, and adds it to the
// run's cost. A failed call used it all the same.
func (ar *activeRun) spend(ctx context.Context, agent, effort string, u insight.CallUsage) *float64 {
	if u.InputTokens+u.OutputTokens+u.CacheReadTokens+u.CacheWriteTokens == 0 && u.CostUSD == nil {
		return nil
	}
	e, bg := ar.e, context.WithoutCancel(ctx)
	now := e.now().UnixMilli()
	ar.mu.Lock()
	ar.seq++
	seq := ar.seq
	ar.mu.Unlock()
	sess := model.Session{ID: agent + ":tokendot-eval-" + ar.row.ID, Agent: agent, Title: "TokenDot eval", StartedAt: ar.row.StartedAt, LastAt: now}
	req := model.Request{
		// The time keeps the IDs of a continued run apart from the first ones.
		ID: fmt.Sprintf("%s:%d-%d", sess.ID, now, seq), SessionID: sess.ID, Agent: agent, TS: now, Model: cmp.Or(u.Model, "unknown"),
		Effort: effort, Origin: model.OriginTokenDot, Kind: model.KindMessage, InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
		CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens, CostUSD: u.CostUSD,
	}
	if req.CostUSD == nil && e.prices != nil {
		req.CostUSD = e.prices.Cost(req)
	}
	if err := e.store.RecordRequests(bg, sess, []model.Request{req}); err != nil {
		e.log.Warn("evals: recording usage", "run", ar.row.ID, "err", err)
	}
	if req.CostUSD != nil {
		ar.mu.Lock()
		ar.row.CostUSD += *req.CostUSD
		row := ar.row
		ar.mu.Unlock()
		if err := e.store.UpdateEvalRun(bg, row); err != nil {
			e.log.Warn("evals: saving a run's cost", "run", row.ID, "err", err)
		}
	}
	return req.CostUSD
}

// judgeReady has the model compare every candidate whose answer and the
// baseline's are both in, once each.
func (ar *activeRun) judgeReady(ctx context.Context, t store.EvalRunTask) {
	if ar.judge.none() {
		return
	}
	for i := 1; i < len(ar.who); i++ {
		k := cellKey{t.TaskID, i}
		ar.mu.Lock()
		ready := !ar.judged[k] && ar.cells[cellKey{t.TaskID, 0}].State == CellDone && ar.cells[k].State == CellDone
		over := ar.row.CostUSD >= ar.row.MaxCostUSD
		if ready && !over {
			ar.judged[k] = true
		}
		ar.mu.Unlock()
		if !ready || ctx.Err() != nil {
			continue
		}
		if over {
			ar.halt(RunStopped, StopBudget)
			return
		}
		if err := ar.judgeOne(ctx, t, i); err != nil && ctx.Err() == nil {
			ar.e.log.Warn("evals: judging failed", "run", ar.row.ID, "task", t.TaskID, "err", err)
		}
		ar.publish(ctx)
	}
}

func (ar *activeRun) judgeOne(ctx context.Context, t store.EvalRunTask, i int) error {
	e, dir := ar.e, ar.answers(t.TaskID)
	tf, err := readTask(dir)
	if err != nil {
		return err
	}
	base, cand := readText(filepath.Join(dir, "0.patch")), readText(filepath.Join(dir, strconv.Itoa(i)+".patch"))
	winner, note := WinTie, JudgeNote{Agree: true, Reasons: []string{}}
	// The same answer twice needs no judge.
	if base != cand {
		winner, note, err = e.judgePair(ctx, ar.judge, readText(filepath.Join(dir, fileInstruction)), tf.Verifier.FailureModes,
			readText(filepath.Join(dir, "reference.patch")), base, cand, ar.row.Language,
			func(u insight.CallUsage) { ar.spend(ctx, ar.judge.agent, "", u) })
		if err != nil {
			return err
		}
	}
	note.Candidate = i
	if err := writeJSON(filepath.Join(dir, fmt.Sprintf("judge-%d.json", i)), note); err != nil {
		return err
	}
	return e.store.AddEvalVote(context.WithoutCancel(ctx), store.EvalVote{RunID: ar.row.ID, TaskID: t.TaskID, Contestant: i,
		Voter: ByJudge, Winner: winner, CreatedAt: e.now().UnixMilli()})
}

// Cancel stops the run in progress at once. What was finished stays.
func (e *Engine) Cancel(id string) error { return e.end(id, func(ar *activeRun) { ar.cancel() }) }

// Pause lets the tasks that are running finish and starts no more.
func (e *Engine) Pause(id string) error {
	return e.end(id, func(ar *activeRun) { ar.halt(RunPaused, "") })
}

// Quit stops the run in progress because the program ends, and waits for it.
// The user can continue the run after the next start.
func (e *Engine) Quit() {
	_ = e.end("", func(ar *activeRun) {
		ar.mu.Lock()
		ar.quit = true
		ar.mu.Unlock()
		ar.cancel()
	})
	e.Wait()
}

func (e *Engine) end(id string, f func(*activeRun)) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active == nil || id != "" && e.active.row.ID != id {
		return fmt.Errorf("%w: run %q is not in progress", ErrNotFound, id)
	}
	f(e.active)
	return nil
}

func (e *Engine) runRow(ctx context.Context, id string) (store.EvalRun, error) {
	r, err := e.store.EvalRun(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return r, fmt.Errorf("%w: no run %q", ErrNotFound, id)
	}
	return r, err
}

// subBuffer holds a few events per subscriber. When it is full the oldest one
// is dropped, so a slow reader never holds up a run and ends up with the
// latest state.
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

// publish sends without blocking. It holds e.mu, which unsubscribing takes
// before it closes a channel, so a send never hits a closed one.
func (e *Engine) publish(r Run) {
	e.mu.Lock()
	defer e.mu.Unlock()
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
