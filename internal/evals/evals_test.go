package evals

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/store"
)

var ctx = context.Background()

func TestTiersAndHistory(t *testing.T) {
	st := openStore(t)
	for i := range 9 {
		mdl := "small"
		if i >= 6 {
			mdl = "big"
		}
		addSession(t, st, sess{id: fmt.Sprint("s", i), mdl: mdl, cwd: "/w/a", file: fmt.Sprint("/f", i), start: at(5, 0) + int64(i), turns: 1 + i/2, edits: 1,
			lines: 10 * (i + 1), tools: i * 3, cost: float64(i + 1)})
	}
	// None of these is a task the user did: a question, a headless run, an old one.
	addSession(t, st, sess{id: "question", mdl: "small", cwd: "/w/a", file: "/q", start: at(4, 0), turns: 1, cost: 1})
	addSession(t, st, sess{id: "cron", mdl: "small", cwd: "/w/a", file: "/c", start: at(4, 0), turns: 1, edits: 1, lines: 5, origin: model.OriginAutomation})
	addSession(t, st, sess{id: "old", mdl: "small", cwd: "/w/a", file: "/o", start: at(40, 0), turns: 1, edits: 1, lines: 5})
	if err := st.SaveReview(ctx, store.ReviewRow{SessionID: "claude-code:s8", Body: `{"outcome":"rework"}`}); err != nil {
		t.Fatal(err)
	}
	e := New(ctx, Options{Store: st, Runner: &fakeRunner{t: t}, DataDir: t.TempDir(), Now: nowFunc})
	list, err := e.Sessions(ctx, Query{}, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 9 {
		t.Fatalf("got %d sessions, want the 9 tasks", len(list.Items))
	}
	want := map[string]string{"s0": TierEasy, "s2": TierEasy, "s3": TierMedium, "s5": TierMedium, "s6": TierHard, "s8": TierHard}
	for _, s := range list.Items {
		if w := want[strings.TrimPrefix(s.ID, "claude-code:")]; w != "" && s.Tier != w {
			t.Errorf("%s is %s, want %s", s.ID, s.Tier, w)
		}
	}
	h, err := e.History(ctx, Query{Days: 30}, "tier,model")
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Rows) != 3 || h.Rows[0].Tier != TierHard || h.Rows[0].Model != "big" || h.Rows[0].Sessions != 3 {
		t.Fatalf("rows = %+v", h.Rows)
	}
	if r := h.Rows[0]; r.Reviewed != 1 || r.Rework != 1 || r.CostUSDMedian == nil || *r.CostUSDMedian != 8 || !r.Few {
		t.Errorf("hard row = %+v", r)
	}
	if _, err := e.History(ctx, Query{}, "color"); !errors.Is(err, ErrBadRequest) {
		t.Errorf("unknown grouping: %v", err)
	}
	// A shorter period keeps the tiers of the 30 days.
	short, err := e.Sessions(ctx, Query{Days: 1}, "", 0)
	if err != nil || len(short.Items) != 0 {
		t.Errorf("1 day: %d sessions, %v", len(short.Items), err)
	}
}

func TestCorrections(t *testing.T) {
	st := openStore(t)
	addSession(t, st, sess{id: "a", mdl: "m", cwd: "/w", file: "/a", start: at(1, 0), turns: 4, edits: 3, lines: 1, interrupts: 1})
	list, err := loadSessions(ctx, st.Reader(), at(30, 0), at(0, 0))
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	// Turns 2 and 3 changed files again after turn 1 had; turn 4 did not.
	if s := list[0]; s.Corrections != 3 || s.Interrupts != 1 || s.HumanTurns != 4 {
		t.Errorf("corrections %d, interrupts %d, turns %d", s.Corrections, s.Interrupts, s.HumanTurns)
	}
}

func TestCandidates(t *testing.T) {
	f := newFixture(t)
	add := func(s sess, branch string, commands ...string) {
		s.mdl, s.turns, s.edits, s.lines = "m", 1, 1, 1
		s.file = claudeFile(t, s, branch, []string{"p"}, commands...)
		addSession(t, f.st, s)
	}
	r := f.repo.dir
	// Two sessions that ended in someone else's commit; one of them deployed.
	add(sess{id: "deployed", cwd: r, root: r, start: at(3, 0)}, "main", "cd x && ssh host 'restart'")
	// One that committed on a branch of its own, which was rebased later on.
	branch := time.UnixMilli(at(2, 0))
	gitRun(t, r, branch, "checkout", "-q", "-b", "feature", f.repo.start)
	for i, name := range []string{"a.txt", "b.txt"} {
		write(t, filepath.Join(r, name), "x\n")
		gitRun(t, r, branch, "add", "-A")
		gitRun(t, r, branch.Add(time.Duration(i+1)*time.Minute), "commit", "-q", "-m", name)
	}
	gitRun(t, r, branch.Add(time.Hour), "rebase", "-q", "main")
	feature := gitRun(t, r, branch, "rev-parse", "HEAD")
	gitRun(t, r, branch, "checkout", "-q", "main")
	add(sess{id: "branch", cwd: r, root: r, start: at(2, 0), commitAt: at(2, 2*time.Minute)}, "main")
	add(sess{id: "plain", cwd: "/w/plain", start: at(3, 0)}, "main")
	add(sess{id: "nobranch", cwd: r, root: r, start: at(3, 0)}, "gone")
	add(sess{id: "nothing", cwd: r, root: r, start: at(1, 0)}, "main")
	add(sess{id: "gone", cwd: "/w/gone", root: "/w/gone", start: at(3, 0)}, "main")
	addSession(t, f.st, sess{id: "kimi", agent: model.AgentKimiCode, mdl: "k", cwd: r, root: r, file: "/k", start: at(3, 0), turns: 1, edits: 1})

	if err := f.Pick(ctx, "claude-code:nothing", true); err != nil {
		t.Fatal(err)
	}
	if err := f.Pick(ctx, "claude-code:unknown", true); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("picking an unknown session: %v", err)
	}
	list, err := f.Candidates(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Candidate{}
	for _, c := range list.Items {
		got[c.ID] = c
	}
	for id, why := range map[string]string{"claude-code:one": "", "claude-code:deployed": "", "claude-code:branch": "", "claude-code:plain": WhyNoRepo,
		"claude-code:nobranch": WhyNoStart, "claude-code:nothing": WhyNoReference, "claude-code:gone": WhyRepoGone, "kimi-code:kimi": WhyAgent} {
		if c := got[id]; c.Why != why || c.Usable != (why == "") {
			t.Errorf("%s: usable %v, why %q, want %q", id, c.Usable, c.Why, why)
		}
	}
	one := got["claude-code:one"]
	if one.Start == nil || one.Start.Commit != f.repo.start || one.Start.Exact {
		t.Errorf("start = %+v", one.Start)
	}
	if one.Reference == nil || one.Reference.Commit != f.repo.reference || one.Reference.Others != 0 || !slices.Equal(one.Reference.TestFiles, []string{"tests/want.txt"}) {
		t.Errorf("reference = %+v", one.Reference)
	}
	if c := got["claude-code:deployed"]; !c.External || c.Reference.Others != 1 || one.External {
		t.Errorf("deployed = %+v", c)
	}
	// Only the second commit is the session's: the first came before.
	if c := got["claude-code:branch"]; c.Reference.Commit != feature || c.Reference.Commits != 1 || c.Start.Commit != gitRun(t, r, branch, "rev-parse", feature+"^") {
		t.Errorf("branch: start %+v, reference %+v", c.Start, c.Reference)
	}
	if !got["claude-code:nothing"].Picked {
		t.Error("the pick is not shown")
	}
}

func TestSnapshotHoldsNoAnswer(t *testing.T) {
	f := newFixture(t)
	set, err := f.CreateSet(ctx, "每日", "", "", []string{f.id})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(set.Tasks[0].Dir, pathRepo)
	out, err := exec.Command("git", "-C", dir, "log", "--all", "--format=%s").Output()
	if err != nil || strings.TrimSpace(string(out)) != "Start" {
		t.Errorf("history = %q, %v", out, err)
	}
	if err := exec.Command("git", "-C", dir, "cat-file", "-e", f.repo.reference).Run(); err == nil {
		t.Error("the reference commit is in the snapshot")
	}
	// Both the export-ignore file and the tracked but ignored one are there.
	for name, want := range map[string]string{"price.txt": "price 10\n", "ignored.log": "tracked although ignored\n"} {
		if got := readText(filepath.Join(dir, name)); got != want {
			t.Errorf("%s = %q", name, got)
		}
	}
	if got := readText(filepath.Join(set.Tasks[0].Dir, pathFiles, "tests", "want.txt")); got != "price 20\n" {
		t.Errorf("hidden test file = %q", got)
	}
	// Comparing two answers must not leave the reference in the snapshot either.
	count := func() string {
		out, err := exec.Command("git", "-C", dir, "count-objects").Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	before := count()
	patch := []byte(readText(filepath.Join(set.Tasks[0].Dir, pathPatch)))
	if d, err := patchTrees(ctx, dir, "HEAD", nil, patch); err != nil || !strings.Contains(string(d), "+finalDiscount 5") {
		t.Fatalf("patchTrees: %v\n%s", err, d)
	}
	if after := count(); after != before {
		t.Errorf("objects in the snapshot: %s, before %s", after, before)
	}
}

func TestValidate(t *testing.T) {
	f := newFixture(t)
	set, err := f.CreateSet(ctx, "Daily work", "", "", []string{f.id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Validate(ctx, set.ID, ""); !errors.Is(err, ErrNotEnabled) {
		t.Fatalf("validating before the user agreed: %v", err)
	}
	if err := f.Confirm(ctx, []string{"claude"}); err != nil {
		t.Fatal(err)
	}
	dir := set.Tasks[0].Dir
	bad := func() []string {
		t.Helper()
		s, err := f.Validate(ctx, "Daily work", "")
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, c := range s.Tasks[0].Checks {
			if !c.OK && !c.Warn {
				out = append(out, c.Code)
			}
		}
		if s.Tasks[0].Valid != (len(out) == 0) {
			t.Errorf("valid = %v with %v", s.Tasks[0].Valid, out)
		}
		return out
	}
	expect := func(what string, want ...string) {
		t.Helper()
		if got := bad(); !slices.Equal(got, want) {
			t.Errorf("%s: failed checks %v, want %v", what, got, want)
		}
	}
	expect("unwritten instruction", CheckFormat)
	write(t, filepath.Join(dir, fileInstruction), "Set the price to 20 and add a finalDiscount of 5.\n")
	expect("a name only the reference has", CheckLeak)
	write(t, filepath.Join(dir, fileInstruction), "Raise the price in price.txt to 20.\n")
	expect("no tests")
	write(t, filepath.Join(dir, pathScript), "true\n")
	expect("tests that always pass", CheckTestsAtStart)
	write(t, filepath.Join(dir, pathScript), "false\n")
	expect("tests that never pass", CheckTestsOnRef)
	write(t, filepath.Join(dir, pathScript), "grep -q \"$(cat tests/want.txt)\" price.txt && test -f build/dep\n")
	expect("tests that need preparing", CheckTestsOnRef)
	toml := readText(filepath.Join(dir, fileTask))
	prepare := func(cmd string) {
		write(t, filepath.Join(dir, fileTask), strings.Replace(toml, `prepare = ""`, "prepare = "+tomlString(cmd), 1))
	}
	prepare("echo x >> price.txt")
	expect("a prepare command that changes the project", CheckPrepare)
	prepare("exit 3")
	expect("a prepare command that fails", CheckPrepare)
	prepare("mkdir build && touch build/dep loose.txt")
	expect("prepared")
	if out, _ := exec.Command("git", "-C", filepath.Join(dir, pathRepo), "status", "--porcelain").Output(); len(out) != 0 {
		t.Errorf("what the prepare command left shows up in git: %s", out)
	}
	write(t, filepath.Join(dir, pathRepo, "price.txt"), "price 15\n")
	write(t, filepath.Join(dir, fileInstruction), "Raise the price in price.txt to 20, please.\n")
	expect("a changed snapshot", CheckSnapshot)
}

func TestReviewFollowsTheFiles(t *testing.T) {
	f := newFixture(t)
	set := f.ready(t)
	id := set.Tasks[0].ID
	if _, err := f.Review(ctx, set.ID, id, ReviewRejected, " "); !errors.Is(err, ErrBadRequest) {
		t.Errorf("rejecting without a reason: %v", err)
	}
	set, err := f.Review(ctx, set.ID, id, ReviewRejected, "too vague")
	if err != nil || set.Rejected != 1 || set.Tasks[0].Reason != "too vague" {
		t.Fatalf("%+v, %v", set, err)
	}
	write(t, filepath.Join(set.Tasks[0].Dir, fileInstruction), "Raise the price in price.txt from 10 to 20.\n")
	set, _ = f.Set(ctx, set.ID)
	if task := set.Tasks[0]; task.Review != ReviewPending || task.Valid || task.Reason != "too vague" {
		t.Errorf("after an edit: %+v", task)
	}
	if _, err := f.Review(ctx, set.ID, id, ReviewApproved, ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("approving an unvalidated task: %v", err)
	}
	if _, err := f.Validate(ctx, set.ID, id); err != nil {
		t.Fatal(err)
	}
	set, err = f.Review(ctx, set.ID, id, ReviewApproved, "")
	if err != nil || set.Approved != 1 || set.Tasks[0].Reason != "" {
		t.Errorf("%+v, %v", set, err)
	}
	text, err := f.TaskText(ctx, set.ID, id)
	if err != nil || len(text.Prompts) != 2 || text.Prompts[0] != "raise the price to 20" || !strings.Contains(text.Reference, "+price 20") {
		t.Errorf("task text: %+v, %v", text, err)
	}
}

var pair = []Contestant{{Agent: model.AgentClaudeCode, Model: "old"}, {Agent: model.AgentClaudeCode, Model: "new", Effort: "high"}}

func TestRun(t *testing.T) {
	f := newFixture(t)
	set := f.ready(t)
	f.runner.scripts["old"] = "echo 'price 15' > price.txt; echo junk > build.log\n" + claudeSays(3, 0.5)
	f.runner.scripts["new"] = "echo 'price 20' > price.txt; echo new > added.txt; git add -A; git -c user.name=x -c user.email=x commit -qm done\n" + claudeSays(20, 0.4)
	f.runner.better = func(p string) string {
		// The new model's answer is the better one, whichever side it is on.
		if strings.Index(p, "added.txt") < strings.Index(p, "<answer_b>") {
			return "a"
		}
		return "b"
	}
	_, err := f.Start(ctx, StartRequest{Set: set.ID, Contestants: pair})
	var be *BudgetError
	if !errors.As(err, &be) || be.Estimate.Cells != 2 {
		t.Fatalf("no cap given: %v", err)
	}
	events, stop := f.Subscribe()
	defer stop()
	run, err := f.Start(ctx, StartRequest{Set: "Daily work", Contestants: pair, MaxCostUSD: 5})
	if err != nil {
		t.Fatal(err)
	}
	f.Wait()
	res, err := f.Results(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Run.State != RunDone || res.Run.Done != 2 || res.Run.Failed != 0 || res.Run.Unreviewed != 1 {
		t.Errorf("run = %+v", res.Run)
	}
	row := res.Rows[0]
	if c := row.Cells[0]; c.State != CellDone || c.Tests != TestFail || c.ToolCalls != 3 || c.Files != 1 || c.TTFTMS == nil || *c.CostUSD != 0.5 {
		t.Errorf("baseline = %+v", c)
	}
	// The commit the contestant made itself does not hide its changes.
	if c := row.Cells[1]; c.Tests != TestPass || c.Files != 2 || c.LinesAdded != 2 {
		t.Errorf("candidate = %+v", c)
	}
	if p := row.Pairs[0]; p.Judge != WinCandidate || p.Overall != WinCandidate || p.By != ByTests {
		t.Errorf("pair = %+v", p)
	}
	if v := res.Comparisons[0].Tiers[0]; v.Verdict != VerdictFew || v.Wins != 1 {
		t.Errorf("tier = %+v", v)
	}
	if got := res.Run.CostUSD; got < 0.919 || got > 0.921 { // two answers and two judging calls
		t.Errorf("cost = %v", got)
	}
	var last Run
	for len(events) > 0 {
		last = <-events
	}
	if last.State != RunDone {
		t.Errorf("last event = %+v", last)
	}
	var origin string
	if err := f.st.Reader().QueryRow("SELECT DISTINCT origin FROM requests WHERE session_id LIKE '%tokendot-eval%'").Scan(&origin); err != nil || origin != string(model.OriginTokenDot) {
		t.Errorf("origin %q, %v", origin, err)
	}

	detail, err := f.TaskResult(ctx, "latest", row.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail.Answers[1].Diff, "+++ b/added.txt") || strings.Contains(detail.Answers[0].Diff, "build.log") ||
		!strings.Contains(detail.VsReference[1].Diff, "-finalDiscount 5") || len(detail.Notes) != 1 || !detail.Notes[0].Agree {
		t.Errorf("detail = %+v", detail)
	}
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "tokendot-eval-*", "shop")); len(left) != 0 {
		t.Errorf("working copies left behind: %v", left)
	}

	// The blind vote: identities only afterwards, and only one vote.
	b, err := f.Blind(ctx, run.ID, nil)
	if err != nil || b.Position != 1 || b.Total != 1 {
		t.Fatalf("%+v, %v", b, err)
	}
	choice := ChoiceB
	if strings.Contains(b.A.Diff, "added.txt") {
		choice = ChoiceA
	}
	rev, err := f.Vote(ctx, run.ID, b.TaskID, b.Candidate, choice)
	if err != nil || (choice == ChoiceA) != (rev.A == 1) {
		t.Errorf("reveal %+v after %s, %v", rev, choice, err)
	}
	if _, err := f.Vote(ctx, run.ID, b.TaskID, b.Candidate, ChoiceTie); !errors.Is(err, ErrFinal) {
		t.Errorf("a second vote: %v", err)
	}
	if _, err := f.Blind(ctx, run.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("nothing left to vote on: %v", err)
	}

	// Changing a task that was run makes a new version.
	write(t, filepath.Join(set.Tasks[0].Dir, fileInstruction), "Make the price in price.txt 20.\n")
	if set, _ = f.Set(ctx, set.ID); set.Version != 2 {
		t.Errorf("version = %d", set.Version)
	}
	if set, _ = f.Set(ctx, set.ID); set.Version != 2 {
		t.Errorf("version went up again: %d", set.Version)
	}
	if err := f.DeleteSet(ctx, set.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Results(ctx, run.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the run outlived its set: %v", err)
	}
}

func TestRunRefusals(t *testing.T) {
	f := newFixture(t)
	set := f.ready(t)
	req := StartRequest{Set: set.ID, Contestants: pair, MaxCostUSD: 5}
	if err := f.Confirm(ctx, []string{"codex"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Start(ctx, req); !errors.Is(err, ErrNotEnabled) {
		t.Errorf("a command line the user did not agree to: %v", err)
	}
	if err := f.Confirm(ctx, []string{"claude"}); err != nil {
		t.Fatal(err)
	}
	same := req
	same.Contestants = []Contestant{pair[0], pair[0]}
	if _, err := f.Start(ctx, same); !errors.Is(err, ErrBadRequest) {
		t.Errorf("the same contestant twice: %v", err)
	}
	write(t, filepath.Join(set.Tasks[0].Dir, pathScript), "exit 1\n")
	if _, err := f.Start(ctx, req); !errors.Is(err, ErrInvalid) {
		t.Errorf("an unvalidated task: %v", err)
	}
}

func TestStopAndContinue(t *testing.T) {
	f := newFixture(t)
	set := f.ready(t)
	f.runner.scripts["old"] = claudeSays(1, 0.5)
	f.runner.scripts["new"] = "cat >/dev/null; echo '{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":true,\"result\":\"You have hit your weekly limit\"}'; exit 1\n"
	run, err := f.Start(ctx, StartRequest{Set: set.ID, Contestants: pair, MaxCostUSD: 5})
	if err != nil {
		t.Fatal(err)
	}
	f.Wait()
	res, err := f.Results(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Run.State != RunStopped || res.Run.StopReason != StopRateLimit || res.Rows[0].Cells[1].Fail != FailRateLimit {
		t.Fatalf("run = %+v, cell = %+v", res.Run, res.Rows[0].Cells[1])
	}
	if p := res.Rows[0].Pairs[0]; p.Overall != "" || f.runner.judged != 0 {
		t.Errorf("a failed run counted: %+v, judged %d", p, f.runner.judged)
	}
	if _, err := f.Continue(ctx, run.ID, 0.1); !errors.Is(err, ErrBadRequest) {
		t.Errorf("a cap below what was spent: %v", err)
	}
	f.runner.scripts["new"] = "echo 'price 20' > price.txt\n" + claudeSays(1, 0.5)
	if _, err := f.Continue(ctx, run.ID, 5); err != nil {
		t.Fatal(err)
	}
	f.Wait()
	if res, err = f.Results(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if res.Run.State != RunDone || res.Rows[0].Cells[1].Tests != TestPass || f.runner.judged != 2 {
		t.Errorf("after continuing: %+v, judged %d", res.Rows[0].Cells[1], f.runner.judged)
	}
	if n := strings.Count(fmt.Sprint(f.runner.args), "--model old"); n != 1 {
		t.Errorf("the finished baseline ran %d times", n)
	}
}

func TestCancelAndBudget(t *testing.T) {
	f := newFixture(t)
	set := f.ready(t)
	f.runner.scripts["old"] = "cat >/dev/null; exec sleep 30\n"
	f.runner.scripts["new"] = f.runner.scripts["old"]
	run, err := f.Start(ctx, StartRequest{Set: set.ID, Contestants: pair, MaxCostUSD: 5})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Start(ctx, StartRequest{Set: set.ID, Contestants: pair, MaxCostUSD: 5}); !errors.Is(err, ErrBusy) {
		t.Errorf("a second run: %v", err)
	}
	if err := f.Cancel(run.ID); err != nil {
		t.Fatal(err)
	}
	f.Wait()
	res, _ := f.Results(ctx, run.ID)
	if res.Run.State != RunCancelled || res.Run.Done != 0 {
		t.Errorf("cancelled run = %+v", res.Run)
	}
	if _, err = f.Continue(ctx, run.ID, 5); err != nil {
		t.Fatal(err)
	}
	f.Quit()
	if res, _ = f.Results(ctx, run.ID); res.Run.State != RunInterrupted {
		t.Errorf("a run the program's end cut off = %+v", res.Run)
	}

	// The first answer uses up the cap, so the second never starts.
	f.workers = 1
	f.runner.scripts["old"] = claudeSays(1, 1.0)
	f.runner.scripts["new"] = claudeSays(1, 1.0)
	run, err = f.Start(ctx, StartRequest{Set: set.ID, Contestants: pair, MaxCostUSD: 1})
	if err != nil {
		t.Fatal(err)
	}
	f.Wait()
	res, _ = f.Results(ctx, run.ID)
	if res.Run.State != RunStopped || res.Run.StopReason != StopBudget || res.Run.Done != 1 {
		t.Errorf("run over its cap = %+v", res.Run)
	}
	last := f.runner.args[len(f.runner.args)-1]
	if i := slices.Index(last, "--max-budget-usd"); i < 0 || last[i+1] != "1.00" {
		t.Errorf("args = %v", last)
	}
}

func TestVerdict(t *testing.T) {
	base := TierResult{Compared: 5, MSBaseline: 100, MSCandidate: 100, CostKnown: true, CostBaseline: 1, CostCandidate: 1}
	for _, c := range []struct {
		name string
		edit func(*TierResult)
		want string
	}{
		{"nothing differs", func(*TierResult) {}, VerdictSame},
		{"one net win of five", func(t *TierResult) { t.Wins = 1 }, VerdictSame},
		{"two net wins of five", func(t *TierResult) { t.Wins = 3; t.Losses = 1 }, VerdictBetter},
		{"better but slower", func(t *TierResult) { t.Wins = 2; t.MSCandidate = 120 }, VerdictTradeoff},
		{"worse", func(t *TierResult) { t.Losses = 2 }, VerdictWorse},
		{"worse but cheaper", func(t *TierResult) { t.Losses = 2; t.CostCandidate = 0.8 }, VerdictTradeoff},
		{"as good and faster", func(t *TierResult) { t.MSCandidate = 80 }, VerdictBetter},
		{"as good and dearer", func(t *TierResult) { t.CostCandidate = 1.2 }, VerdictWorse},
		{"faster but dearer", func(t *TierResult) { t.MSCandidate = 50; t.CostCandidate = 2 }, VerdictTradeoff},
		{"unknown prices", func(t *TierResult) { t.CostKnown = false; t.CostCandidate = 9 }, VerdictSame},
		{"two tasks", func(t *TierResult) { t.Compared = 2; t.Wins = 2 }, VerdictFew},
		{"faster, but nobody judged the quality", func(t *TierResult) { t.MSCandidate = 50; t.Ties = -5 }, VerdictFew},
	} {
		r := base
		c.edit(&r)
		// What is not won or lost is a tie, unless the case says otherwise.
		r.Ties += r.Compared - r.Wins - r.Losses
		if got := verdict(r); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestOverall(t *testing.T) {
	for _, c := range []struct{ base, cand, human, judge, winner, by string }{
		{TestFail, TestPass, WinBaseline, WinBaseline, WinCandidate, ByTests},
		{TestPass, TestPass, WinBaseline, WinCandidate, WinBaseline, ByHuman},
		{TestPass, TestPass, "", WinCandidate, WinCandidate, ByJudge},
		{TestPass, TestPass, "", "", WinTie, ByTests},
		{TestNone, TestNone, WinNone, WinCandidate, WinTie, ByHuman},
		{TestNone, TestNone, "", "", "", ""},
	} {
		if w, by := overall(c.base, c.cand, c.human, c.judge); w != c.winner || by != c.by {
			t.Errorf("%+v: %s by %s", c, w, by)
		}
	}
}

func TestPickJudge(t *testing.T) {
	all := func(string) bool { return true }
	claude := func(a string) bool { return a == model.AgentClaudeCode }
	who := []Contestant{{Agent: model.AgentClaudeCode, Model: "claude-opus-5-5"}, {Agent: model.AgentClaudeCode, Model: "claude-fable-5-2"}}
	for _, c := range []struct {
		setting string
		allowed func(string) bool
		codex   string
		want    string
	}{
		{"", all, "gpt-6", "codex/gpt-6"},
		{"", claude, "gpt-6", "claude-code/sonnet"},
		{"off", all, "gpt-6", ""},
		{"claude:claude-haiku-5-5", all, "gpt-6", "claude-code/claude-haiku-5-5"},
	} {
		j, err := pickJudge(c.setting, who, c.allowed, c.codex)
		if err != nil || j.name() != c.want {
			t.Errorf("%q: %s, %v, want %s", c.setting, j.name(), err, c.want)
		}
	}
	if _, err := pickJudge("codex:gpt-6", who, claude, ""); !errors.Is(err, ErrNotEnabled) {
		t.Errorf("a judge the user did not agree to: %v", err)
	}
}

func TestParseContestant(t *testing.T) {
	if c, err := ParseContestant("claude:claude-opus-5-5:high"); err != nil || c != (Contestant{Agent: model.AgentClaudeCode, Model: "claude-opus-5-5", Effort: "high"}) {
		t.Errorf("%+v, %v", c, err)
	}
	for _, s := range []string{"", "claude", "claude:", "kimi:k3", "claude:--help", "codex:gpt-6:max", "claude:a b"} {
		if _, err := ParseContestant(s); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%q was accepted: %v", s, err)
		}
	}
}

// The original repository and the agents' records hold the answer, so both
// command lines are told to keep out of them.
func TestContestantsCannotReadTheAnswer(t *testing.T) {
	w := workspace{repo: "/tmp/x/shop", cache: "/tmp/x/cache"}
	c := strings.Join(claudeArgs(pair[1], w, []string{"/home/me/shop"}, 1.5), " ")
	for _, want := range []string{`"Read(//home/me/shop/**)"`, `"denyRead":["/home/me/shop"]`, `"allowUnsandboxedCommands":false`, `"failIfUnavailable":true`,
		"WebSearch", "WebFetch", "--no-session-persistence", "--effort high", "--max-budget-usd 1.50"} {
		if !strings.Contains(c, want) {
			t.Errorf("claude args lack %s: %s", want, c)
		}
	}
	x := strings.Join(codexArgs(Contestant{Model: "gpt-6"}, w, []string{"/home/me/shop"}), " ")
	for _, want := range []string{`"/home/me/shop"="none"`, `"/tmp/x/shop"="write"`, `web_search="disabled"`, "--ephemeral"} {
		if !strings.Contains(x, want) {
			t.Errorf("codex args lack %s: %s", want, x)
		}
	}
}

func TestCodexStream(t *testing.T) {
	s := newStreamReader(model.AgentCodex)
	s.all(strings.NewReader(`{"type":"thread.started"}
{"type":"error","message":"Reconnecting... 1/5"}
{"type":"item.completed","item":{"id":"i1","type":"command_execution"}}
{"type":"item.completed","item":{"id":"i2","type":"agent_message"}}
{"type":"turn.completed","usage":{"input_tokens":100,"cached_input_tokens":80,"output_tokens":7}}
`))
	if !s.finished || s.failure != "" || len(s.tools) != 1 || s.usage.InputTokens != 20 || s.usage.CacheReadTokens != 80 {
		t.Errorf("%+v", s)
	}
}

func TestExternalCommands(t *testing.T) {
	for cmd, want := range map[string]bool{
		"ssh host ls":                      true,
		"cd a && kubectl apply -f x":       true,
		"./scripts/deploy-prod.sh":         true,
		"npm publish":                      true,
		"gh pr merge 3":                    true,
		`{"cmd":"scp a b:/c"}`:             true,
		"git push origin main":             false,
		"gh pr create --fill":              false,
		"go test ./...":                    false,
		"cat ~/.ssh/config":                false,
		"grep -rn deploy internal":         false,
		"curl http://127.0.0.1:80/x -d a ": false,
		"echo AWS credentials":             false,
		"grep -rn ssh internal":            false,
		"if x; then ssh host ls; fi":       true,
	} {
		if got := external.MatchString(cmd); got != want {
			t.Errorf("%q: %v", cmd, got)
		}
	}
}
