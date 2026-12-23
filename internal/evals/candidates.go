package evals

import (
	"cmp"
	"context"
	"os"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/project"
	"github.com/710leo/tokendot/internal/transcript"
)

const (
	// referenceWindow is how long after a session its work may still be
	// committed and count as the reference answer.
	referenceWindow = 2 * time.Hour
	// ownCommitSlack is how far a commit's time may be from the tool call that
	// made it. The call's time is when it was issued; hooks may run first.
	ownCommitSlack = 5 * time.Minute
	maxReference   = 5000 // changed lines: a larger answer cannot be judged
	maxRepoFiles   = 60_000
)

// external matches commands that act outside the repository, which a re-run
// must not repeat and whose effect the snapshot cannot hold: a deployment, a
// look at a server. A task made from such a session asks only for the part
// that is in the repository. A plain git push is not one of them: it is how
// ordinary work ends, and nobody asks the contestants to push.
var external = regexp.MustCompile(`(?:^|[\n;&|("'` + "`" + `]\s*|\s(?:sudo|exec|then|do)\s+)(?:` +
	`(?:ssh|scp|sftp|kubectl|helm|terraform|ansible|ansible-playbook|flyctl|vercel|netlify|wrangler|heroku|gcloud|aws|az|docker\s+push|osascript|mail|sendmail)\s` +
	`|rsync\s[^\n;&|]*:|(?:npm|pnpm|yarn|cargo|gem|twine|poetry)\s+(?:publish|upload|push)\b` +
	`|gh\s+(?:release|workflow|api|issue|pr\s+(?:merge|comment|close|review))\b` +
	`|curl\s[^\n;|]*(?:-X\s*(?:POST|PUT|DELETE|PATCH)|--data|-d\s)[^\n;|]*https?://(?:[^l1]|l[^o]|1[^2])` +
	`|[^\s;&|]*deploy[^\s;&|]*\.sh\b|make\s+deploy\b)`)

// Candidates lists the sessions of the last days with whether each can become
// a task, and if so where it begins and what the reference answer is.
func (e *Engine) Candidates(ctx context.Context, days int) (CandidateList, error) {
	days, err := checkDays(days)
	if err != nil {
		return CandidateList{}, err
	}
	if err := gitAvailable(); err != nil {
		return CandidateList{}, err
	}
	list, err := e.sessions(ctx, days)
	if err != nil {
		return CandidateList{}, err
	}
	out := CandidateList{SchemaVersion: SchemaVersion, Days: days, Usable: map[string]int{}, Excluded: map[string]int{},
		Items: make([]Candidate, len(list))}
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(8, len(list)) {
		wg.Go(func() {
			for i := range jobs {
				out.Items[i] = e.candidate(ctx, list[i])
			}
		})
	}
	for i := range list {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return CandidateList{}, err
	}
	for _, c := range out.Items {
		if c.Usable {
			out.Usable[c.Tier]++
		} else {
			out.Excluded[c.Why]++
		}
	}
	// The user's own picks first, then the tasks that were corrected most:
	// those tell models apart best.
	slices.SortStableFunc(out.Items, func(a, b Candidate) int {
		return cmp.Or(cmpBool(b.Usable, a.Usable), cmpBool(b.Picked, a.Picked), cmp.Compare(b.Corrections, a.Corrections))
	})
	return out, nil
}

func cmpBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// candidateKey is what a candidate was worked out from. The commits that make
// up the reference may still arrive for a while after the session.
type candidateKey struct {
	id     string
	lastAt int64
	settle bool // the reference window was over
}

func (e *Engine) candidate(ctx context.Context, s Session) Candidate {
	key := candidateKey{s.ID, s.LastAt, e.now().UnixMilli() > s.LastAt+referenceWindow.Milliseconds()}
	e.candMu.Lock()
	c, ok := e.cands[key]
	e.candMu.Unlock()
	if !ok {
		c = findCandidate(ctx, e.store, s)
		if ctx.Err() == nil && key.settle && c.Why != WhyRepoGone && c.Why != WhyFileGone {
			e.candMu.Lock()
			e.cands[key] = c
			e.candMu.Unlock()
		}
	}
	// The tier, the pick and the outcome move while the git facts stay.
	c.Session = s
	return c
}

func findCandidate(ctx context.Context, st Store, s Session) Candidate {
	c := Candidate{Session: s}
	no := func(why string) Candidate {
		c.Why, c.Usable = why, false
		return c
	}
	if s.Agent != model.AgentClaudeCode && s.Agent != model.AgentCodex {
		return no(WhyAgent)
	}
	if s.kind != project.KindRepo {
		return no(WhyNoRepo)
	}
	if _, err := git(ctx, s.root, nil, "rev-parse", "--git-dir"); err != nil {
		return no(WhyRepoGone)
	}
	if _, err := os.Stat(s.file); err != nil {
		return no(WhyFileGone)
	}
	st0, err := transcript.ReadStart(s.Agent, s.file)
	if err != nil {
		return no(WhyFileGone)
	}
	c.External = slices.ContainsFunc(st0.Commands, external.MatchString)
	made, err := commitCalls(ctx, st, s.ID)
	if err != nil {
		return no(WhyNoReference)
	}
	var start Start
	r := &Reference{}
	if from, tip, commits, others, ok := ownWork(ctx, s.root, made, s.StartedAt); ok {
		start = Start{Commit: from, Branch: st0.Branch, Exact: from == st0.Commit}
		*r = Reference{Commit: tip, Commits: commits, Others: others}
	} else {
		// Nothing the session committed itself, so it is what the user
		// committed on the same branch soon after.
		if start, ok = startCommit(ctx, s.root, st0.Commit, st0.Branch, s.StartedAt); !ok {
			return no(WhyNoStart)
		}
		ref, ok := branchRef(ctx, s.root, start.Branch)
		if !ok {
			// Detached, or the branch is gone after a merge: the work may
			// still be on the branch checked out now.
			ref = "HEAD"
		}
		list, err := commitsAfter(ctx, s.root, start.Commit, ref, s.StartedAt, s.LastAt+referenceWindow.Milliseconds())
		if err != nil {
			return no(WhyNoStart)
		}
		if len(list) == 0 {
			return no(WhyNoReference)
		}
		// When the first commit does not build on the start itself, something
		// came in between that the start does not have.
		if parent, err := gitLine(ctx, s.root, "rev-parse", "-q", "--verify", list[0].hash+"^"); err != nil || parent != start.Commit {
			return no(WhyDirtyStart)
		}
		*r = Reference{Commit: list[len(list)-1].hash, Commits: len(list), Others: len(list)}
	}
	c.Start = &start
	num, err := git(ctx, s.root, nil, "diff", "--no-ext-diff", "--no-renames", "--numstat", start.Commit, r.Commit, "--")
	if err != nil {
		return no(WhyNoReference)
	}
	changes := parseNumstat(num)
	r.Files, r.LinesAdded, r.LinesRemoved = totals(changes)
	r.TestFiles = testFiles(changes)
	c.Reference = r
	if r.Files == 0 {
		return no(WhyNoReference)
	}
	if r.LinesAdded+r.LinesRemoved > maxReference {
		return no(WhyTooLarge)
	}
	c.Usable = true
	return c
}

// commitCalls are the times of the session's own git commit calls.
func commitCalls(ctx context.Context, st Store, id string) ([]int64, error) {
	var out []int64
	err := querier{st.Reader()}.each(ctx, `SELECT t.ts FROM tool_calls t JOIN sessions s ON s.id = t.session_id
		WHERE (s.id = ? OR s.parent_id = ?) AND t.git_commit = 1 ORDER BY t.ts`, []any{id, id}, func(scan func(...any) error) error {
		var ts int64
		if err := scan(&ts); err != nil {
			return err
		}
		out = append(out, ts)
		return nil
	})
	return out, err
}
