package evals

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/710leo/tokendot/internal/store"
)

// The rules behind a verdict. The interface only shows what comes out.
const (
	// clearlyBetter is the share of a tier's tasks a side must win net of
	// losses for its quality to count as better.
	clearlyBetter = 0.4
	// notable is the difference in the median time or cost that counts.
	notable = 0.2
	// minCompared is the least number of decided comparisons a verdict needs.
	minCompared = 3
	// easySteps: a task everyone passes in fewer tool calls tells nothing.
	easySteps = 15
	// The judge is doubted when it agrees with the user in less than
	// minAgreement of at least minVoted comparisons.
	minAgreement = 0.7
	minVoted     = 5
)

func contestantsOf(r store.EvalRun) ([]Contestant, error) {
	var who []Contestant
	if err := json.Unmarshal([]byte(r.Contestants), &who); err != nil || len(who) == 0 {
		return nil, fmt.Errorf("evals: run %s: contestants: %w", r.ID, cmp.Or(err, errors.New("none")))
	}
	return who, nil
}

func toRun(r store.EvalRun, who []Contestant, tasks []store.EvalRunTask, cells []store.EvalCell) Run {
	out := Run{ID: r.ID, SetID: r.SetID, SetName: r.SetName, SetVersion: r.SetVersion, State: r.State, StopReason: r.StopReason,
		Error: r.Error, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, Contestants: who, Judge: judge{r.JudgeAgent, r.JudgeModel}.name(),
		Tasks: len(tasks), Cells: len(cells), MaxCostUSD: r.MaxCostUSD, CostUSD: r.CostUSD}
	for _, t := range tasks {
		if !t.Approved {
			out.Unreviewed++
		}
	}
	for _, c := range cells {
		switch c.State {
		case CellFailed:
			out.Failed++
			out.Done++
		case CellDone:
			out.Done++
		}
	}
	return out
}

func (e *Engine) run(ctx context.Context, id string) (Run, error) {
	r, err := e.runRow(ctx, id)
	if err != nil {
		return Run{}, err
	}
	who, err := contestantsOf(r)
	if err != nil {
		return Run{}, err
	}
	tasks, err := e.store.EvalRunTasks(ctx, id)
	if err != nil {
		return Run{}, err
	}
	cells, err := e.store.EvalCells(ctx, id)
	if err != nil {
		return Run{}, err
	}
	return toRun(r, who, tasks, cells), nil
}

// Runs lists the runs of a set, or of all sets when ref is empty, newest first.
func (e *Engine) Runs(ctx context.Context, ref string) ([]Run, error) {
	id := ""
	if ref != "" {
		row, err := e.findSet(ctx, ref)
		if err != nil {
			return nil, err
		}
		id = row.ID
	}
	rows, err := e.store.EvalRuns(ctx, id)
	if err != nil {
		return nil, err
	}
	out := []Run{}
	for _, r := range rows {
		run, err := e.run(ctx, r.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, nil
}

// Results returns a run with its verdicts. "latest" is the newest run.
func (e *Engine) Results(ctx context.Context, id string) (Results, error) {
	if id == "latest" {
		rows, err := e.store.EvalRuns(ctx, "")
		if err != nil {
			return Results{}, err
		}
		if len(rows) == 0 {
			return Results{}, fmt.Errorf("%w: nothing was run yet", ErrNotFound)
		}
		id = rows[0].ID
	}
	row, err := e.runRow(ctx, id)
	if err != nil {
		return Results{}, err
	}
	who, err := contestantsOf(row)
	if err != nil {
		return Results{}, err
	}
	tasks, err := e.store.EvalRunTasks(ctx, id)
	if err != nil {
		return Results{}, err
	}
	cells, err := e.store.EvalCells(ctx, id)
	if err != nil {
		return Results{}, err
	}
	votes, err := e.store.EvalVotes(ctx, id)
	if err != nil {
		return Results{}, err
	}
	res := Results{SchemaVersion: SchemaVersion, Run: toRun(row, who, tasks, cells), Rows: buildRows(who, tasks, cells, votes)}
	res.Comparisons = compare(len(who), res.Rows)
	for _, r := range res.Rows {
		for _, p := range r.Pairs {
			if votable(r, p) && p.Human == "" {
				res.BlindLeft++
			}
		}
	}
	return res, nil
}

func buildRows(who []Contestant, tasks []store.EvalRunTask, cells []store.EvalCell, votes []store.EvalVote) []ResultRow {
	byCell := map[cellKey]store.EvalCell{}
	for _, c := range cells {
		byCell[cellKey{c.TaskID, c.Contestant}] = c
	}
	type voteKey struct {
		cellKey
		voter string
	}
	byVote := map[voteKey]string{}
	for _, v := range votes {
		byVote[voteKey{cellKey{v.TaskID, v.Contestant}, v.Voter}] = v.Winner
	}
	rows := []ResultRow{}
	for _, t := range tasks {
		r := ResultRow{TaskID: t.TaskID, Title: t.Title, Tier: t.Tier, SessionID: t.SessionID, Approved: t.Approved, HasTests: t.HasTests,
			Cells: []Cell{}, Pairs: []Pair{}, Original: Original{ActiveMS: t.ActiveMS, CostUSD: t.CostUSD, Tokens: t.Tokens,
				ToolCalls: t.ToolCalls, HumanTurns: t.HumanTurns, Corrections: t.Corrections}}
		for i := range who {
			c := byCell[cellKey{t.TaskID, i}]
			r.Cells = append(r.Cells, Cell{Contestant: i, State: cmp.Or(c.State, CellPending), Fail: c.Fail, Tests: c.Tests, StartedAt: c.StartedAt,
				DurationMS: c.DurationMS, TTFTMS: c.TTFTMS, ToolCalls: c.ToolCalls, Tokens: c.Tokens, CostUSD: c.CostUSD, Files: c.Files,
				LinesAdded: c.LinesAdded, LinesRemoved: c.LinesRemoved})
		}
		for i := 1; i < len(who); i++ {
			k := cellKey{t.TaskID, i}
			p := Pair{Candidate: i, Judge: byVote[voteKey{k, ByJudge}], Human: byVote[voteKey{k, ByHuman}]}
			if r.Cells[0].State == CellDone && r.Cells[i].State == CellDone {
				p.Overall, p.By = overall(r.Cells[0].Tests, r.Cells[i].Tests, p.Human, p.Judge)
			}
			r.Pairs = append(r.Pairs, p)
		}
		r.Flag = flag(r)
		rows = append(rows, r)
	}
	slices.SortStableFunc(rows, func(a, b ResultRow) int { return cmp.Compare(tierOrder(a.Tier), tierOrder(b.Tier)) })
	return rows
}

// overall decides one comparison. The tests come first; when they do not tell
// the two apart, the user's vote counts, and without one the judge's.
func overall(base, cand, human, judge string) (winner, by string) {
	switch {
	case base == TestFail && cand == TestPass:
		return WinCandidate, ByTests
	case base == TestPass && cand == TestFail:
		return WinBaseline, ByTests
	case human == WinNone:
		return WinTie, ByHuman
	case human != "":
		return human, ByHuman
	case judge != "":
		return judge, ByJudge
	case base == TestPass && cand == TestPass, base == TestFail && cand == TestFail:
		return WinTie, ByTests
	}
	return "", ""
}

func flag(r ResultRow) string {
	if !r.HasTests {
		return ""
	}
	pass, easy := 0, true
	for _, c := range r.Cells {
		if c.State != CellDone {
			return ""
		}
		if c.Tests == TestPass {
			pass++
		}
		easy = easy && c.ToolCalls < easySteps
	}
	switch {
	case pass == 0:
		return FlagSuspect
	case pass == len(r.Cells) && easy:
		return FlagTooEasy
	}
	return ""
}

func compare(contestants int, rows []ResultRow) []Comparison {
	out := []Comparison{}
	for i := 1; i < contestants; i++ {
		c := Comparison{Candidate: i, Tiers: []TierResult{}}
		for _, tier := range Tiers {
			t := TierResult{Tier: tier}
			var pairs [][2]Cell
			for _, r := range rows {
				if r.Tier != tier {
					continue
				}
				t.Tasks++
				base, cand, p := r.Cells[0], r.Cells[i], r.Pairs[i-1]
				if p.Human != "" && p.Judge != "" {
					c.Voted++
					if p.Human == p.Judge || p.Human == WinNone && p.Judge == WinTie {
						c.Agreed++
					}
				}
				if base.State != CellDone || cand.State != CellDone {
					continue
				}
				t.Compared++
				pairs = append(pairs, [2]Cell{base, cand})
				if r.HasTests {
					t.WithTests++
					if base.Tests == TestPass {
						t.PassBaseline++
					}
					if cand.Tests == TestPass {
						t.PassCandidate++
					}
				}
				switch p.Overall {
				case WinCandidate:
					t.Wins++
				case WinBaseline:
					t.Losses++
				case WinTie:
					t.Ties++
				}
			}
			if t.Tasks == 0 {
				continue
			}
			t.MSBaseline = median(pairs, func(p [2]Cell) int64 { return p[0].DurationMS })
			t.MSCandidate = median(pairs, func(p [2]Cell) int64 { return p[1].DurationMS })
			t.CostKnown = len(pairs) > 0
			for _, p := range pairs {
				t.CostKnown = t.CostKnown && p[0].CostUSD != nil && p[1].CostUSD != nil
			}
			if t.CostKnown {
				t.CostBaseline = median(pairs, func(p [2]Cell) float64 { return *p[0].CostUSD })
				t.CostCandidate = median(pairs, func(p [2]Cell) float64 { return *p[1].CostUSD })
			}
			t.Verdict = verdict(t)
			c.Tiers = append(c.Tiers, t)
		}
		c.JudgeDoubtful = c.Voted >= minVoted && float64(c.Agreed) < minAgreement*float64(c.Voted)
		out = append(out, c)
	}
	return out
}

// verdict sums up a tier. Quality comes first: a candidate that does worse work
// is worse, unless it is clearly faster or cheaper, which makes it a trade-off.
func verdict(t TierResult) string {
	// Tasks nobody could judge say nothing about quality. Without enough
	// others, a faster candidate must not pass for a better one.
	decided := t.Wins + t.Ties + t.Losses
	if decided < minCompared {
		return VerdictFew
	}
	net := float64(t.Wins-t.Losses) / float64(decided)
	speed := change(float64(t.MSBaseline), float64(t.MSCandidate))
	cost := 0
	if t.CostKnown {
		cost = change(t.CostBaseline, t.CostCandidate)
	}
	gains, losses := speed > 0 || cost > 0, speed < 0 || cost < 0
	switch {
	case net >= clearlyBetter:
		if losses {
			return VerdictTradeoff
		}
		return VerdictBetter
	case net <= -clearlyBetter:
		if gains {
			return VerdictTradeoff
		}
		return VerdictWorse
	case gains && losses:
		return VerdictTradeoff
	case gains:
		return VerdictBetter
	case losses:
		return VerdictWorse
	}
	return VerdictSame
}

// change is 1 when the candidate takes notably less than the baseline, -1 when
// notably more.
func change(base, cand float64) int {
	switch {
	case base <= 0:
		return 0
	case cand <= base*(1-notable):
		return 1
	case cand >= base*(1+notable):
		return -1
	}
	return 0
}

// TaskResult returns one task of a run with its texts.
func (e *Engine) TaskResult(ctx context.Context, id, task string) (TaskResult, error) {
	res, err := e.Results(ctx, id)
	if err != nil {
		return TaskResult{}, err
	}
	i := slices.IndexFunc(res.Rows, func(r ResultRow) bool { return r.TaskID == task })
	if i < 0 {
		return TaskResult{}, fmt.Errorf("%w: no task %q in this run", ErrNotFound, task)
	}
	row, err := e.runRow(ctx, res.Run.ID)
	if err != nil {
		return TaskResult{}, err
	}
	out := TaskResult{Run: res.Run, Row: res.Rows[i], FailureModes: []string{}, Answers: []Answer{}, VsReference: []Answer{}, Notes: []JudgeNote{}}
	dir := e.answerDir(row.SetID, row.ID, task)
	out.Instruction = strings.TrimSpace(readText(filepath.Join(dir, fileInstruction)))
	if tf, err := readTask(dir); err == nil {
		out.FailureModes = orEmpty(tf.Verifier.FailureModes)
	}
	tasks, err := e.store.EvalRunTasks(ctx, res.Run.ID)
	if err != nil {
		return TaskResult{}, err
	}
	for _, t := range tasks {
		if t.TaskID == task {
			out.Start = Start{Commit: t.StartCommit, Branch: t.StartBranch, Exact: t.StartExact}
		}
	}
	reference, _ := os.ReadFile(filepath.Join(dir, "reference.patch"))
	out.Reference.Diff, out.Reference.Truncated = clip(readText(filepath.Join(dir, "reference.patch")), maxText)
	repo := filepath.Join(e.dir, row.SetID, task, pathRepo)
	head, headErr := gitLine(ctx, repo, "rev-parse", "HEAD")
	for c := range res.Run.Contestants {
		a := e.answer(dir, c)
		a.Tests = readText(filepath.Join(dir, strconv.Itoa(c)+".tests.txt"))
		a.Error = readText(filepath.Join(dir, strconv.Itoa(c)+".error.txt"))
		out.Answers = append(out.Answers, a)
		var vs Answer
		// Without the snapshot, as after the task was removed, there is
		// nothing to apply the two diffs to.
		if patch, err := os.ReadFile(filepath.Join(dir, strconv.Itoa(c)+".patch")); err == nil && headErr == nil {
			d, err := patchTrees(ctx, repo, head, reference, patch)
			if err != nil {
				vs.Error = err.Error()
			}
			vs.Diff, vs.Truncated = clip(strings.ToValidUTF8(string(d), "\ufffd"), maxText)
		}
		out.VsReference = append(out.VsReference, vs)
		if b, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("judge-%d.json", c))); err == nil {
			var n JudgeNote
			if json.Unmarshal(b, &n) == nil {
				out.Notes = append(out.Notes, n)
			}
		}
	}
	return out, nil
}

func (e *Engine) answer(dir string, contestant int) Answer {
	var a Answer
	a.Diff, a.Truncated = clip(readText(filepath.Join(dir, strconv.Itoa(contestant)+".patch")), maxText)
	return a
}

// votable says whether the user can compare a pair: both answers are in.
func votable(r ResultRow, p Pair) bool {
	return r.Cells[0].State == CellDone && r.Cells[p.Candidate].State == CellDone
}

// unclear says whether the user's vote is needed most: the judge could not
// decide, or it contradicts the tests.
func unclear(r ResultRow, p Pair) bool {
	return p.Judge == "" || p.Judge == WinTie || p.By == ByTests && p.Overall != WinTie && p.Judge != p.Overall
}

// swapped says whether the baseline is shown as B. It is fixed per comparison,
// so that reloading the page does not give anything away.
func swapped(run, task string, candidate int) bool {
	return sha256.Sum256(fmt.Appendf(nil, "%s|%s|%d", run, task, candidate))[0]&1 == 1
}

// Blind returns the next comparison to vote on, the unclear ones first. skip
// lists "<task>:<candidate>" the user passed over. ErrNotFound when none is
// left.
func (e *Engine) Blind(ctx context.Context, id string, skip []string) (Blind, error) {
	res, err := e.Results(ctx, id)
	if err != nil {
		return Blind{}, err
	}
	row, err := e.runRow(ctx, res.Run.ID)
	if err != nil {
		return Blind{}, err
	}
	type item struct {
		r ResultRow
		p Pair
	}
	var open []item
	voted, total := 0, 0
	for _, r := range res.Rows {
		for _, p := range r.Pairs {
			if !votable(r, p) {
				continue
			}
			total++
			switch {
			case p.Human != "":
				voted++
			case !slices.Contains(skip, r.TaskID+":"+strconv.Itoa(p.Candidate)):
				open = append(open, item{r, p})
			}
		}
	}
	if len(open) == 0 {
		return Blind{}, fmt.Errorf("%w: no comparison left to vote on", ErrNotFound)
	}
	slices.SortStableFunc(open, func(a, b item) int { return cmpBool(unclear(b.r, b.p), unclear(a.r, a.p)) })
	r, p := open[0].r, open[0].p
	dir := e.answerDir(row.SetID, row.ID, r.TaskID)
	b := Blind{TaskID: r.TaskID, Candidate: p.Candidate, Title: r.Title, Tier: r.Tier, Position: voted + 1, Total: total,
		Instruction: strings.TrimSpace(readText(filepath.Join(dir, fileInstruction))), A: e.answer(dir, 0), B: e.answer(dir, p.Candidate)}
	if swapped(res.Run.ID, r.TaskID, p.Candidate) {
		b.A, b.B = b.B, b.A
	}
	return b, nil
}

// Vote stores the user's choice and tells who was who. A vote is final. Only
// the interface calls it: whoever runs the command line may know which answer
// is whose.
func (e *Engine) Vote(ctx context.Context, id, task string, candidate int, choice string) (Reveal, error) {
	res, err := e.Results(ctx, id)
	if err != nil {
		return Reveal{}, err
	}
	i := slices.IndexFunc(res.Rows, func(r ResultRow) bool { return r.TaskID == task })
	if i < 0 || candidate < 1 || candidate > len(res.Rows[i].Pairs) || !votable(res.Rows[i], res.Rows[i].Pairs[candidate-1]) {
		return Reveal{}, fmt.Errorf("%w: no such comparison", ErrNotFound)
	}
	rev, winner := Reveal{A: 0, B: candidate}, ""
	if swapped(res.Run.ID, task, candidate) {
		rev = Reveal{A: candidate, B: 0}
	}
	side := func(contestant int) string {
		if contestant == 0 {
			return WinBaseline
		}
		return WinCandidate
	}
	switch choice {
	case ChoiceA:
		winner = side(rev.A)
	case ChoiceB:
		winner = side(rev.B)
	case ChoiceTie:
		winner = WinTie
	case ChoiceNone:
		winner = WinNone
	default:
		return Reveal{}, fmt.Errorf("%w: choice %q", ErrBadRequest, choice)
	}
	err = e.store.AddEvalVote(ctx, store.EvalVote{RunID: res.Run.ID, TaskID: task, Contestant: candidate, Voter: ByHuman, Winner: winner,
		CreatedAt: e.now().UnixMilli()})
	if errors.Is(err, store.ErrExists) {
		return Reveal{}, ErrFinal
	}
	return rev, err
}
