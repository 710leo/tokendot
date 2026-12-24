package evals

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/gitcmd"
	"github.com/710leo/tokendot/internal/insight"
	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/pricing"
	"github.com/710leo/tokendot/internal/project"
	"github.com/710leo/tokendot/internal/store"
)

var testNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func nowFunc() time.Time { return testNow }

// at is a moment some days before testNow.
func at(days int, d time.Duration) int64 {
	return testNow.Add(-time.Duration(days) * 24 * time.Hour).Add(d).UnixMilli()
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// sess describes one session for addSession.
type sess struct {
	id, agent, mdl, effort, cwd, file string
	root                              string // of the project; "" makes a plain folder
	start                             int64
	turns                             int // human turns, a minute each
	edits                             int // how many of the first turns change a file
	lines                             int // per edit
	tools                             int // further tool calls
	commitAt                          int64
	cost                              float64
	unpriced                          bool   // the model has no price
	exts                              string // of the changed files
	minutes                           int64  // of a turn, 1 when 0
	origin                            model.Origin
	interrupts                        int
}

func (s sess) turnID(i int) string {
	if s.agent == model.AgentClaudeCode {
		return fmt.Sprintf("cc:t:%s-%d", s.id, i)
	}
	return fmt.Sprintf("cx:%s-%d", s.id, i)
}

func addSession(t *testing.T, st *store.Store, s sess) string {
	t.Helper()
	if s.origin == "" {
		s.origin = model.OriginHuman
	}
	if s.agent == "" {
		s.agent = model.AgentClaudeCode
	}
	id := s.agent + ":" + s.id
	end := s.start + int64(s.turns)*max(s.minutes, 1)*60_000
	b := store.Batch{
		File:     store.FileState{Path: s.file, Agent: s.agent, SessionID: id},
		Sessions: []model.Session{{ID: id, Agent: s.agent, Cwd: s.cwd, Title: "Task " + s.id, StartedAt: s.start, LastAt: end, FilePath: s.file}},
		Projects: map[string]store.ProjectInfo{s.cwd: {Root: s.cwd, Name: filepath.Base(s.cwd), Kind: project.KindDir}},
	}
	if s.root != "" {
		b.Projects[s.cwd] = store.ProjectInfo{Root: s.root, Name: filepath.Base(s.root), Kind: project.KindRepo}
	}
	ok, minute := true, max(s.minutes, 1)*60_000
	for i := range s.turns {
		ts := s.start + int64(i)*minute
		turn := s.turnID(i)
		cost := s.cost / float64(s.turns)
		b.Turns = append(b.Turns, model.Turn{ID: turn, SessionID: id, Agent: s.agent, StartedAt: ts, DurationMS: &minute, Origin: s.origin, Ended: model.TurnCompleted})
		b.Requests = append(b.Requests, model.Request{ID: fmt.Sprintf("%s:r%d", id, i), SessionID: id, TurnID: turn, Agent: s.agent, TS: ts + 1000,
			Model: s.mdl, Effort: s.effort, Origin: s.origin, Kind: model.KindMessage, InputTokens: 10_000, OutputTokens: 1000, CostUSD: &cost})
		if s.unpriced {
			b.Requests[i].CostUSD = nil
		}
		if i < s.edits {
			b.ToolCalls = append(b.ToolCalls, model.ToolCall{ID: fmt.Sprintf("%s:e%d", id, i), SessionID: id, TurnID: turn, TS: ts + 2000, Name: "Edit",
				Kind: model.ToolEdit, Origin: s.origin, OK: &ok, LinesAdded: &s.lines, Exts: s.exts})
		}
	}
	for i := range s.tools {
		b.ToolCalls = append(b.ToolCalls, model.ToolCall{ID: fmt.Sprintf("%s:x%d", id, i), SessionID: id, TurnID: s.turnID(0), TS: s.start + 3000,
			Name: "Read", Kind: model.ToolRead, Origin: s.origin, OK: &ok})
	}
	if s.commitAt != 0 {
		b.ToolCalls = append(b.ToolCalls, model.ToolCall{ID: id + ":commit", SessionID: id, TurnID: s.turnID(0), TS: s.commitAt, Name: "Bash",
			Kind: model.ToolExec, Origin: s.origin, OK: &ok, GitCommit: true})
	}
	for i := range s.interrupts {
		b.Events = append(b.Events, model.SessionEvent{ID: fmt.Sprintf("%s:i%d", id, i), SessionID: id, TS: s.start + 4000, Kind: model.EventInterrupt})
	}
	if err := st.Apply(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	return id
}

// repo is a git repository with a start commit and a later commit that adds a
// function and a test for it.
type repo struct {
	dir              string
	start, reference string
}

func gitRun(t *testing.T, dir string, when time.Time, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	date := fmt.Sprintf("@%d +0000", when.Unix())
	cmd.Env = append(gitcmd.CleanEnv(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com",
		"GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date, "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func makeRepo(t *testing.T, sessionStart int64) repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := filepath.Join(t.TempDir(), "shop")
	begin := time.UnixMilli(sessionStart)
	write(t, filepath.Join(dir, "price.txt"), "price 10\n")
	write(t, filepath.Join(dir, "ignored.log"), "tracked although ignored\n")
	gitRun(t, dir, begin, "init", "-q", "--initial-branch=main")
	gitRun(t, dir, begin, "add", "-A")
	write(t, filepath.Join(dir, ".gitignore"), "*.log\nbuild/\n")
	write(t, filepath.Join(dir, ".gitattributes"), "price.txt export-ignore\n")
	gitRun(t, dir, begin, "add", "-A")
	gitRun(t, dir, begin.Add(-time.Hour), "commit", "-q", "-m", "start")
	r := repo{dir: dir, start: gitRun(t, dir, begin, "rev-parse", "HEAD")}
	write(t, filepath.Join(dir, "price.txt"), "price 20\nfinalDiscount 5\n")
	write(t, filepath.Join(dir, "tests", "want.txt"), "price 20\n")
	gitRun(t, dir, begin, "add", "-A")
	gitRun(t, dir, begin.Add(3*time.Minute), "commit", "-q", "-m", "raise the price")
	r.reference = gitRun(t, dir, begin, "rev-parse", "HEAD")
	return r
}

// claudeFile writes a session file with one prompt per turn and the given
// shell commands.
func claudeFile(t *testing.T, s sess, branch string, prompts []string, commands ...string) string {
	t.Helper()
	var b strings.Builder
	line := func(v any) {
		j, _ := json.Marshal(v)
		b.Write(append(j, '\n'))
	}
	for i, p := range prompts {
		line(map[string]any{"type": "user", "uuid": fmt.Sprintf("%s-%d", s.id, i), "gitBranch": branch, "message": map[string]any{"role": "user", "content": p}})
	}
	for i, c := range commands {
		line(map[string]any{"type": "assistant", "gitBranch": branch, "message": map[string]any{"id": fmt.Sprint("m", i), "content": []any{
			map[string]any{"type": "tool_use", "id": fmt.Sprint("t", i), "name": "Bash", "input": map[string]any{"command": c}}}}})
	}
	path := filepath.Join(t.TempDir(), s.id+".jsonl")
	write(t, path, b.String())
	return path
}

// fakeRunner stands in for the command lines. Every contestant is a shell
// script chosen by its model name; no real claude or codex is ever started.
type fakeRunner struct {
	t       *testing.T
	scripts map[string]string // model -> what it does in the working copy
	better  func(prompt string) string

	mu     sync.Mutex
	args   [][]string
	judged int
}

func (f *fakeRunner) Available(_ context.Context, agent string) insight.AgentCLI {
	return insight.AgentCLI{Agent: agent, Found: true, Version: "1.2.3"}
}

func (f *fakeRunner) Run(_ context.Context, _ string, opts insight.CallOpts, prompt string, _ []byte, _ time.Duration) (json.RawMessage, insight.CallUsage, error) {
	f.mu.Lock()
	f.judged++
	f.mu.Unlock()
	cost := 0.01
	return json.RawMessage(fmt.Sprintf(`{"reason":"because","better":%q}`, f.better(prompt))), insight.CallUsage{Model: opts.Model, InputTokens: 100, CostUSD: &cost}, nil
}

func (f *fakeRunner) Command(ctx context.Context, agent string, args ...string) (*exec.Cmd, error) {
	f.mu.Lock()
	f.args = append(f.args, append([]string{agent}, args...))
	f.mu.Unlock()
	mdl := ""
	for i, a := range args {
		if (a == "--model" || a == "-m") && i+1 < len(args) {
			mdl = args[i+1]
		}
	}
	body, ok := f.scripts[mdl]
	if !ok {
		return nil, fmt.Errorf("no script for model %q", mdl)
	}
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", body)
	cmd.Env = os.Environ()
	return cmd, nil
}

func (f *fakeRunner) ScriptCommand(ctx context.Context, file string) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, "/bin/sh", file)
	cmd.Env = os.Environ()
	return cmd, nil
}

// claudeSays is the end of a fake Claude Code run.
func claudeSays(steps int, cost float64) string {
	var b strings.Builder
	b.WriteString("cat >/dev/null; echo 'noise from a start-up file'; echo '{\"type\":\"system\",\"subtype\":\"init\"}'\n")
	b.WriteString("echo '{\"type\":\"stream_event\",\"event\":{\"type\":\"content_block_start\"}}'\n")
	for i := range steps {
		fmt.Fprintf(&b, "echo '{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"id\":\"t%d\"}]}}'\n", i)
	}
	fmt.Fprintf(&b, "echo '{\"type\":\"result\",\"subtype\":\"success\",\"total_cost_usd\":%g,\"usage\":{\"input_tokens\":1000,\"output_tokens\":50}}'\n", cost)
	return b.String()
}

type fixture struct {
	*Engine
	st     *store.Store
	runner *fakeRunner
	repo   repo
	id     string // of the one usable session
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake command lines are shell scripts")
	}
	// The original's folders and the agents' own are looked up here.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	st := openStore(t)
	start := at(3, 0)
	r := makeRepo(t, start)
	s := sess{id: "one", mdl: "claude-opus-5-5", effort: "high", cwd: r.dir, root: r.dir, start: start, turns: 2, edits: 2, lines: 3,
		commitAt: start + 170_000, cost: 2}
	s.file = claudeFile(t, s, "main", []string{"raise the price to 20", "keep the file format"}, "git add -A && git commit -m x", "git push origin main")
	f := &fixture{st: st, repo: r, id: addSession(t, st, s)}
	f.runner = &fakeRunner{t: t, scripts: map[string]string{}, better: func(string) string { return "tie" }}
	prices, err := pricing.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	f.Engine = New(context.Background(), Options{Store: st, Prices: prices, Runner: f.runner, DataDir: t.TempDir(), Logger: slog.New(slog.DiscardHandler),
		Now: func() time.Time { return testNow }})
	t.Cleanup(func() { f.Cancel(""); f.Wait() })
	return f
}

// ready makes a set of one validated task from the fixture's session.
func (f *fixture) ready(t *testing.T) Set {
	t.Helper()
	ctx := context.Background()
	if err := f.Confirm(ctx, []string{"claude", "codex"}); err != nil {
		t.Fatal(err)
	}
	set, err := f.CreateSet(ctx, "Daily work", "what I do", "test", []string{f.id})
	if err != nil {
		t.Fatal(err)
	}
	dir := set.Tasks[0].Dir
	write(t, filepath.Join(dir, "instruction.md"), "Raise the price in price.txt to 20. Keep the file format.\n")
	write(t, filepath.Join(dir, "tests", "test.sh"), "grep -q \"$(cat tests/want.txt)\" price.txt\n")
	set, err = f.Validate(ctx, set.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if set.Valid != 1 {
		t.Fatalf("the task does not validate: %+v", set.Tasks[0].Checks)
	}
	return set
}
