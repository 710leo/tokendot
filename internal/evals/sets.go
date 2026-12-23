package evals

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/710leo/tokendot/internal/insight"
	"github.com/710leo/tokendot/internal/store"
	"github.com/710leo/tokendot/internal/transcript"
)

const (
	maxSetTasks  = 60
	maxNameChars = 80
	maxPrompts   = 40
	maxPrompt    = 4000 // characters of one of the user's prompts
)

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > maxNameChars || strings.ContainsAny(name, "\n\r\x00") {
		return "", fmt.Errorf("%w: the name must have 1 to %d characters on one line", ErrBadRequest, maxNameChars)
	}
	return name, nil
}

// CreateSet makes an eval set from sessions: a folder per task with the
// snapshot, the reference answer and the test files the user committed. The
// request and the check are left for the caller to write.
func (e *Engine) CreateSet(ctx context.Context, name, description, by string, sessions []string) (Set, error) {
	name, err := cleanName(name)
	if err != nil {
		return Set{}, err
	}
	picked, err := e.usable(ctx, sessions, nil)
	if err != nil {
		return Set{}, err
	}
	e.setMu.Lock()
	defer e.setMu.Unlock()
	if _, err := e.findSet(ctx, name); err == nil {
		return Set{}, fmt.Errorf("%w: there is already a set named %q", ErrBadRequest, name)
	} else if !errors.Is(err, ErrNotFound) {
		return Set{}, err
	}
	id := slug(name, "set") + "-" + randomHex(3)
	dir := filepath.Join(e.dir, id)
	if err := writeJSON(filepath.Join(dir, fileSet), setFile{SchemaVersion: SchemaVersion, Name: name,
		Description: strings.TrimSpace(description), CreatedBy: strings.TrimSpace(by)}); err != nil {
		return Set{}, err
	}
	tasks, err := e.makeTasks(ctx, id, picked)
	if err == nil {
		err = e.store.CreateEvalSet(ctx, store.EvalSet{ID: id, Version: 1, CreatedAt: e.now().UnixMilli()}, tasks)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return Set{}, err
	}
	return e.loadSet(ctx, id)
}

// AddTasks adds sessions to an existing set.
func (e *Engine) AddTasks(ctx context.Context, set string, sessions []string) (Set, error) {
	row, err := e.findSet(ctx, set)
	if err != nil {
		return Set{}, err
	}
	have, err := e.store.EvalTasks(ctx, row.ID)
	if err != nil {
		return Set{}, err
	}
	picked, err := e.usable(ctx, sessions, have)
	if err != nil {
		return Set{}, err
	}
	e.setMu.Lock()
	defer e.setMu.Unlock()
	tasks, err := e.makeTasks(ctx, row.ID, picked)
	if err == nil {
		err = e.store.AddEvalTasks(ctx, tasks)
	}
	if err != nil {
		for _, t := range tasks {
			_ = os.RemoveAll(filepath.Join(e.dir, row.ID, t.ID))
		}
		return Set{}, err
	}
	return e.loadSet(ctx, row.ID)
}

// usable finds the sessions and refuses any that cannot become a task.
func (e *Engine) usable(ctx context.Context, ids []string, have []store.EvalTask) ([]Candidate, error) {
	if len(ids) == 0 {
		return nil, fmt.Errorf("%w: no sessions given", ErrBadRequest)
	}
	if len(ids)+len(have) > maxSetTasks {
		return nil, fmt.Errorf("%w: a set has at most %d tasks", ErrBadRequest, maxSetTasks)
	}
	if err := gitAvailable(); err != nil {
		return nil, err
	}
	list, err := e.sessions(ctx, maxDays)
	if err != nil {
		return nil, err
	}
	// The tier is the one of the last 30 days where the session is in them.
	recent, err := e.sessions(ctx, tierDays)
	if err != nil {
		return nil, err
	}
	byID := map[string]Session{}
	for _, s := range append(list, recent...) {
		byID[s.ID] = s
	}
	var out []Candidate
	var bad []string
	for i, id := range ids {
		s, ok := byID[id]
		switch {
		case !ok:
			bad = append(bad, id+" (unknown, or it changed no files)")
			continue
		case slices.Contains(ids[:i], id), slices.ContainsFunc(have, func(t store.EvalTask) bool { return t.SessionID == id }):
			bad = append(bad, id+" (already in the set)")
			continue
		}
		c := e.candidate(ctx, s)
		if !c.Usable {
			bad = append(bad, id+" ("+c.Why+")")
			continue
		}
		out = append(out, c)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(bad) > 0 {
		return nil, fmt.Errorf("%w: these sessions cannot be tasks: %s", ErrBadRequest, strings.Join(bad, ", "))
	}
	return out, nil
}

func (e *Engine) makeTasks(ctx context.Context, set string, list []Candidate) ([]store.EvalTask, error) {
	var out []store.EvalTask
	for _, c := range list {
		id := slug(c.Title, "task") + "-" + randomHex(2)
		dir := filepath.Join(e.dir, set, id)
		snapshot, err := makeTask(ctx, dir, c)
		out = append(out, store.EvalTask{
			SetID: set, ID: id, SessionID: c.ID, Project: c.Project, Repo: c.root, Agent: c.Agent, Model: c.Model, Effort: c.Effort,
			SessionAt: c.StartedAt, StartCommit: c.Start.Commit, StartBranch: c.Start.Branch, StartExact: c.Start.Exact, Snapshot: snapshot,
			ActiveMS: c.ActiveMS, CostUSD: c.CostUSD, InputTokens: c.tokens.input, OutputTokens: c.tokens.output,
			CacheReadTokens: c.tokens.cacheRead, CacheWriteTokens: c.tokens.cacheWrite,
			ToolCalls: c.ToolCalls, HumanTurns: c.HumanTurns, Corrections: c.Corrections,
		})
		if err != nil {
			return out, fmt.Errorf("task from %s: %w", c.ID, err)
		}
	}
	return out, nil
}

func makeTask(ctx context.Context, dir string, c Candidate) (snapshot string, err error) {
	if snapshot, err = makeSnapshot(ctx, c.root, c.Start.Commit, filepath.Join(dir, pathRepo)); err != nil {
		return "", err
	}
	if files, err := git(ctx, filepath.Join(dir, pathRepo), nil, "ls-files"); err != nil {
		return "", err
	} else if n := strings.Count(string(files), "\n"); n > maxRepoFiles {
		return "", fmt.Errorf("%w: the repository has %d files; at most %d can be copied for every run", ErrBadRequest, n, maxRepoFiles)
	}
	patch, _, err := diffBetween(ctx, c.root, nil, c.Start.Commit, c.Reference.Commit)
	if err != nil {
		return "", err
	}
	if err := writeFile(filepath.Join(dir, pathPatch), patch); err != nil {
		return "", err
	}
	for _, f := range c.Reference.TestFiles {
		if !filepath.IsLocal(filepath.FromSlash(f)) {
			continue
		}
		b, err := git(ctx, c.root, nil, "cat-file", "blob", c.Reference.Commit+":"+f)
		if err != nil {
			continue // removed by the reference
		}
		if err := writeFile(filepath.Join(dir, pathFiles, filepath.FromSlash(f)), b); err != nil {
			return "", err
		}
	}
	if c.Title == "" {
		c.Title = "Untitled task"
	}
	if err := writeFile(filepath.Join(dir, fileTask), []byte(taskTOML(c))); err != nil {
		return "", err
	}
	return snapshot, writeFile(filepath.Join(dir, fileInstruction), []byte(placeholder+"\n"))
}

// findSet looks a set up by ID or by exact name.
func (e *Engine) findSet(ctx context.Context, ref string) (store.EvalSet, error) {
	rows, err := e.store.EvalSets(ctx)
	if err != nil {
		return store.EvalSet{}, err
	}
	for _, r := range rows {
		if r.ID == ref {
			return r, nil
		}
	}
	for _, r := range rows {
		if f, err := e.readSet(r.ID); err == nil && f.Name == ref {
			return r, nil
		}
	}
	return store.EvalSet{}, fmt.Errorf("%w: no eval set %q", ErrNotFound, ref)
}

func (e *Engine) readSet(id string) (setFile, error) {
	var f setFile
	b, err := os.ReadFile(filepath.Join(e.dir, id, fileSet))
	if err != nil {
		return f, err
	}
	return f, json.Unmarshal(b, &f)
}

// Sets lists every set.
func (e *Engine) Sets(ctx context.Context) ([]Set, error) {
	rows, err := e.store.EvalSets(ctx)
	if err != nil {
		return nil, err
	}
	out := []Set{}
	for _, r := range rows {
		s, err := e.loadSet(ctx, r.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// Set returns one set by ID or name.
func (e *Engine) Set(ctx context.Context, ref string) (Set, error) {
	row, err := e.findSet(ctx, ref)
	if err != nil {
		return Set{}, err
	}
	return e.loadSet(ctx, row.ID)
}

// loadSet reads a set from its rows and its files. The files may have changed
// since the last look; if the version on record was already run, the changed
// tasks are a new version.
func (e *Engine) loadSet(ctx context.Context, id string) (Set, error) {
	rows, err := e.store.EvalSets(ctx)
	if err != nil {
		return Set{}, err
	}
	i := slices.IndexFunc(rows, func(r store.EvalSet) bool { return r.ID == id })
	if i < 0 {
		return Set{}, ErrNotFound
	}
	row := rows[i]
	s := Set{ID: id, Version: row.Version, CreatedAt: row.CreatedAt, Dir: filepath.Join(e.dir, id), Tasks: []Task{},
		Tiers: map[string]int{}, Bytes: e.size(filepath.Join(e.dir, id))}
	if f, err := e.readSet(id); err == nil {
		s.Name, s.Description, s.CreatedBy = f.Name, f.Description, f.CreatedBy
	}
	s.Name = cmp.Or(s.Name, id)
	tasks, err := e.store.EvalTasks(ctx, id)
	if err != nil {
		return Set{}, err
	}
	h := sha256.New()
	for _, t := range tasks {
		task, hash := e.loadTask(t)
		fmt.Fprintf(h, "%s %s\n", t.ID, hash)
		s.Tasks = append(s.Tasks, task)
		s.Tiers[task.Tier]++
		switch task.Review {
		case ReviewApproved:
			s.Approved++
		case ReviewRejected:
			s.Rejected++
		}
		if task.Valid {
			s.Valid++
		}
	}
	slices.SortStableFunc(s.Tasks, func(a, b Task) int {
		return cmp.Or(cmp.Compare(tierOrder(a.Tier), tierOrder(b.Tier)), cmp.Compare(b.StartedAt, a.StartedAt))
	})
	runs, err := e.store.EvalRuns(ctx, id)
	if err != nil {
		return Set{}, err
	}
	if len(runs) > 0 {
		s.LastRun = runs[0].ID
	}
	if hash := hex.EncodeToString(h.Sum(nil)[:16]); hash != row.Hash {
		if slices.ContainsFunc(runs, func(r store.EvalRun) bool { return r.SetVersion == row.Version }) {
			s.Version++
		}
		if err := e.store.SetEvalSetVersion(ctx, id, s.Version, hash); err != nil {
			return Set{}, err
		}
	}
	return s, nil
}

// loadTask combines a task's row with its files. A review and a validation
// count only for the state of the files they were made on.
func (e *Engine) loadTask(r store.EvalTask) (Task, string) {
	dir := filepath.Join(e.dir, r.SetID, r.ID)
	t := Task{
		ID: r.ID, Title: r.ID, Tier: TierMedium, SessionID: r.SessionID, Project: r.Project, Agent: r.Agent, Model: r.Model,
		Effort: r.Effort, StartedAt: r.SessionAt, Start: Start{Commit: r.StartCommit, Branch: r.StartBranch, Exact: r.StartExact},
		HasTests: hasTests(dir), Review: ReviewPending, Checks: []Check{}, Dir: dir,
		Original: Original{ActiveMS: r.ActiveMS, CostUSD: r.CostUSD, Tokens: r.InputTokens + r.OutputTokens + r.CacheReadTokens + r.CacheWriteTokens,
			ToolCalls: r.ToolCalls, HumanTurns: r.HumanTurns, Corrections: r.Corrections},
	}
	if f, err := readTask(dir); err == nil {
		t.Title, t.Tier = f.Metadata.Title, f.Metadata.Difficulty
	}
	t.Reason = strings.TrimSpace(readText(filepath.Join(dir, fileReview)))
	hash, err := taskHash(dir)
	if err != nil {
		e.log.Warn("evals: reading a task", "task", r.ID, "err", err)
		return t, ""
	}
	if r.ReviewHash == hash {
		t.Review, t.ReviewedAt = r.Review, r.ReviewedAt
	}
	if r.CheckHash == hash {
		t.Checked, t.Valid = true, r.CheckOK
		if b, err := os.ReadFile(filepath.Join(dir, fileChecks)); err == nil {
			_ = json.Unmarshal(b, &t.Checks)
			t.Checks = orEmpty(t.Checks)
		}
	}
	return t, hash
}

// task finds one task's row.
func (e *Engine) task(ctx context.Context, set, id string) (store.EvalTask, error) {
	row, err := e.findSet(ctx, set)
	if err != nil {
		return store.EvalTask{}, err
	}
	tasks, err := e.store.EvalTasks(ctx, row.ID)
	if err != nil {
		return store.EvalTask{}, err
	}
	for _, t := range tasks {
		if t.ID == id {
			return t, nil
		}
	}
	return store.EvalTask{}, fmt.Errorf("%w: no task %q in this set", ErrNotFound, id)
}

// TaskText returns one task with everything a reviewer reads.
func (e *Engine) TaskText(ctx context.Context, set, id string) (TaskText, error) {
	row, err := e.task(ctx, set, id)
	if err != nil {
		return TaskText{}, err
	}
	task, _ := e.loadTask(row)
	tt := TaskText{Task: task, FailureModes: []string{}, Prompts: []string{},
		Instruction: strings.TrimSpace(readText(filepath.Join(task.Dir, fileInstruction))),
		TestScript:  readText(filepath.Join(task.Dir, pathScript))}
	if strings.Contains(tt.Instruction, placeholder) {
		tt.Instruction = ""
	}
	if f, err := readTask(task.Dir); err == nil {
		tt.FailureModes, tt.Prepare = orEmpty(f.Verifier.FailureModes), f.Environment.Prepare
	}
	if tt.TestFiles, err = listFiles(filepath.Join(task.Dir, pathFiles)); err != nil {
		return TaskText{}, err
	}
	tt.Reference, tt.Truncated = clip(readText(filepath.Join(task.Dir, pathPatch)), maxText)
	prompts, err := e.prompts(ctx, row.SessionID)
	if err != nil {
		e.log.Warn("evals: reading the session's prompts", "session", row.SessionID, "err", err)
	}
	for _, p := range prompts[:min(len(prompts), maxPrompts)] {
		p, _ = masked(p)
		tt.Prompts = append(tt.Prompts, p)
	}
	return tt, nil
}

// prompts returns what the user wrote in a session, in order. It returns
// nothing when the agent's file is gone.
func (e *Engine) prompts(ctx context.Context, session string) ([]string, error) {
	turns, err := e.humanTurns(ctx, session)
	var out []string
	for _, t := range turns {
		if t.Prompt != "" {
			out = append(out, t.Prompt)
		}
	}
	return out, err
}

// humanTurns lists the turns the user started in a session, with their text
// from the agent's own file. The text is not masked. When the file cannot be
// read the turns come without text, together with the error.
func (e *Engine) humanTurns(ctx context.Context, session string) ([]SessionTurn, error) {
	db := querier{e.store.Reader()}
	var out []SessionTurn
	index := map[string]int{}
	if err := db.each(ctx, "SELECT id, started_at, COALESCE(duration_ms, 0) FROM turns WHERE session_id = ? AND origin = 'human' ORDER BY started_at, id",
		[]any{session}, func(scan func(...any) error) error {
			var id string
			var t SessionTurn
			if err := scan(&id, &t.StartedAt, &t.DurationMS); err != nil {
				return err
			}
			index[id] = len(out)
			out = append(out, t)
			return nil
		}); err != nil {
		return nil, err
	}
	if err := db.each(ctx, "SELECT turn_id FROM tool_calls WHERE session_id = ?", []any{session}, func(scan func(...any) error) error {
		var id *string
		if err := scan(&id); err != nil {
			return err
		}
		if id != nil {
			if i, ok := index[*id]; ok {
				out[i].ToolCalls++
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	files, err := e.store.SessionFiles(ctx, session)
	if errors.Is(err, store.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	var failed error
	for _, f := range files {
		if f.SessionID != session || f.Missing {
			continue
		}
		texts, err := transcript.TurnTexts(f.Agent, f.Path, f.TurnIDs)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			failed = err
		}
		for id, text := range texts {
			if i, ok := index[id]; ok {
				out[i].Prompt, out[i].Reply = strings.TrimSpace(text.Prompt), strings.TrimSpace(text.Last)
			}
		}
	}
	return out, failed
}

// masked hides what looks like a secret and cuts the text to a length a page
// or an agent can take in.
func masked(s string) (string, bool) {
	s, _ = transcript.Redact(s)
	return clip(s, maxPrompt)
}

// Session returns one session with the user's own turns and whether it could
// become a task.
func (e *Engine) Session(ctx context.Context, id string) (SessionDetail, error) {
	d := SessionDetail{SchemaVersion: SchemaVersion}
	list, err := e.sessions(ctx, maxDays)
	if err != nil {
		return d, err
	}
	i := slices.IndexFunc(list, func(s Session) bool { return s.ID == id })
	if i < 0 {
		return d, fmt.Errorf("%w: no session %q that changed files in the last %d days", ErrNotFound, id, maxDays)
	}
	s := list[i]
	// The tier is the one of the last 30 days where the session is in them.
	recent, err := e.sessions(ctx, tierDays)
	if err != nil {
		return d, err
	}
	if i := slices.IndexFunc(recent, func(s Session) bool { return s.ID == id }); i >= 0 {
		s = recent[i]
	}
	d.Candidate = e.candidate(ctx, s)
	turns, err := e.humanTurns(ctx, id)
	if err != nil {
		e.log.Warn("evals: reading the session's prompts", "session", id, "err", err)
	}
	d.Turns = orEmpty(turns)
	for i := range d.Turns {
		t := &d.Turns[i]
		var cutPrompt, cutReply bool
		t.Prompt, cutPrompt = masked(t.Prompt)
		t.Reply, cutReply = masked(t.Reply)
		t.Truncated = cutPrompt || cutReply
	}
	return d, ctx.Err()
}

// Validate checks the tasks of a set, or one of them, and returns the set. It
// runs the prepare and test commands but no model.
func (e *Engine) Validate(ctx context.Context, set, only string) (Set, error) {
	row, err := e.findSet(ctx, set)
	if err != nil {
		return Set{}, err
	}
	if got, err := e.consent(ctx); err != nil {
		return Set{}, err
	} else if len(got) == 0 {
		// It runs commands a coding agent wrote, outside that agent's sandbox.
		return Set{}, ErrNotEnabled
	}
	tasks, err := e.store.EvalTasks(ctx, row.ID)
	if err != nil {
		return Set{}, err
	}
	if only != "" && !slices.ContainsFunc(tasks, func(t store.EvalTask) bool { return t.ID == only }) {
		return Set{}, fmt.Errorf("%w: no task %q in this set", ErrNotFound, only)
	}
	e.setMu.Lock()
	defer e.setMu.Unlock()
	if e.activeID() != "" {
		return Set{}, ErrBusy // it would compete with the run for the machine
	}
	for _, t := range tasks {
		if only != "" && t.ID != only {
			continue
		}
		dir := filepath.Join(e.dir, t.SetID, t.ID)
		hash, err := taskHash(dir)
		if err != nil {
			return Set{}, err
		}
		if t.CheckHash == hash && t.CheckOK {
			continue
		}
		prompts, err := e.prompts(ctx, t.SessionID)
		if err != nil {
			e.log.Warn("evals: reading the session's prompts", "session", t.SessionID, "err", err)
		}
		checks, err := e.validate(ctx, dir, t.Snapshot, prompts)
		if err != nil {
			return Set{}, err
		}
		ok := !slices.ContainsFunc(checks, func(c Check) bool { return !c.OK && !c.Warn })
		if err := writeJSON(filepath.Join(dir, fileChecks), checks); err != nil {
			return Set{}, err
		}
		if err := e.store.SetEvalCheck(ctx, t.SetID, t.ID, hash, ok, e.now().UnixMilli()); err != nil {
			return Set{}, err
		}
	}
	return e.loadSet(ctx, row.ID)
}

// Review stores the user's decision about a task. Only the interface calls it.
func (e *Engine) Review(ctx context.Context, set, id, review, reason string) (Set, error) {
	row, err := e.task(ctx, set, id)
	if err != nil {
		return Set{}, err
	}
	reason = strings.TrimSpace(reason)
	task, hash := e.loadTask(row)
	file := filepath.Join(task.Dir, fileReview)
	switch review {
	case ReviewApproved:
		if !task.Valid {
			return Set{}, fmt.Errorf("%w: %s", ErrInvalid, task.Title)
		}
		err = os.Remove(file)
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	case ReviewRejected:
		if reason == "" || len([]rune(reason)) > 1000 {
			return Set{}, fmt.Errorf("%w: say in one sentence what is wrong", ErrBadRequest)
		}
		err = writeFile(file, []byte(reason+"\n"))
	case ReviewPending:
	default:
		return Set{}, fmt.Errorf("%w: review %q", ErrBadRequest, review)
	}
	if err != nil {
		return Set{}, err
	}
	if err := e.store.SetEvalReview(ctx, row.SetID, id, review, hash, e.now().UnixMilli()); err != nil {
		return Set{}, err
	}
	return e.loadSet(ctx, row.SetID)
}

// RemoveTask takes a task out of its set and deletes its files. Runs that
// already used it keep their results.
func (e *Engine) RemoveTask(ctx context.Context, set, id string) (Set, error) {
	row, err := e.task(ctx, set, id)
	if err != nil {
		return Set{}, err
	}
	e.setMu.Lock()
	defer e.setMu.Unlock()
	if e.activeSet() == row.SetID {
		return Set{}, ErrBusy
	}
	if err := e.store.DeleteEvalTask(ctx, row.SetID, id); err != nil {
		return Set{}, err
	}
	if err := os.RemoveAll(filepath.Join(e.dir, row.SetID, id)); err != nil {
		return Set{}, err
	}
	e.forgetSizes()
	return e.loadSet(ctx, row.SetID)
}

// DeleteSet deletes a set with its snapshots and runs.
func (e *Engine) DeleteSet(ctx context.Context, ref string) error {
	row, err := e.findSet(ctx, ref)
	if err != nil {
		return err
	}
	e.setMu.Lock()
	defer e.setMu.Unlock()
	if e.activeSet() == row.ID {
		return ErrBusy
	}
	if err := e.store.DeleteEvalSet(ctx, row.ID); err != nil {
		return err
	}
	e.forgetSizes()
	return os.RemoveAll(filepath.Join(e.dir, row.ID))
}

// checkedAgent maps the name a caller uses for a command line, "claude" or
// "claude-code", to the agent.
func checkedAgent(name string) (string, error) {
	for _, a := range agents {
		if name == a || name == insight.CommandName(a) {
			return a, nil
		}
	}
	return "", fmt.Errorf("%w: %q cannot take part; use claude or codex", ErrBadRequest, name)
}
