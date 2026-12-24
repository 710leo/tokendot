package changes

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/gitcmd"
	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/project"
	"github.com/710leo/tokendot/internal/store"
)

var ctx = context.Background()

// fixture is a home folder with one project, and a clock.
type fixture struct {
	t *testing.T
	*Engine
	st        *store.Store
	home, dir string
	now       time.Time
	n         int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, st: st, home: filepath.Join(root, "home"), dir: filepath.Join(root, "shop"), now: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)}
	f.Engine = New(Options{Store: st, Home: f.home, Getenv: func(string) string { return "" }, Now: func() time.Time { return f.now }, Zone: time.UTC, Logger: slog.New(slog.DiscardHandler)})
	f.session(f.dir, f.now.Add(-time.Hour), model.AgentClaudeCode)
	return f
}

func (f *fixture) session(dir string, at time.Time, agent string, reqs ...model.Request) string {
	f.t.Helper()
	f.n++
	id := fmt.Sprintf("%s:%d", agent, f.n)
	for i := range reqs {
		r := &reqs[i]
		r.ID, r.SessionID, r.Agent, r.Kind, r.TS = fmt.Sprintf("%s:%d", id, i), id, agent, model.KindMessage, at.UnixMilli()+int64(i)
		if r.Origin == "" {
			r.Origin = model.OriginHuman
		}
	}
	if err := f.st.Apply(ctx, store.Batch{File: store.FileState{Path: "/f/" + id, Agent: agent, SessionID: id}, Requests: reqs,
		Sessions: []model.Session{{ID: id, Agent: agent, Cwd: dir, StartedAt: at.UnixMilli(), LastAt: at.UnixMilli(), FilePath: "/f/" + id}},
		Projects: map[string]store.ProjectInfo{dir: {Root: dir, Name: filepath.Base(dir), Kind: project.KindRepo}}}); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// write changes a file at the current time of the clock.
func (f *fixture) write(path, text string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Chtimes(path, f.now, f.now); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) scan() {
	f.t.Helper()
	if err := f.Scan(ctx); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) list(q Query) []Change {
	f.t.Helper()
	l, err := f.List(ctx, q)
	if err != nil {
		f.t.Fatal(err)
	}
	return l.Items
}

// text writes changes down as "hours ago, where, files, source and edits".
func (f *fixture) text(list []Change) string {
	var out []string
	for _, c := range list {
		s := fmt.Sprintf("%.0fh %s%s %s %s x%d", f.now.Sub(time.UnixMilli(c.At)).Hours(), c.Project, c.Agent, strings.Join(c.Files, "+"), c.Source, c.Edits)
		if c.Deleted {
			s += " deleted"
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

func TestWatch(t *testing.T) {
	f := newFixture(t)
	if l, err := f.List(ctx, Query{}); err != nil || len(l.Items) != 0 || l.WatchedSince != 0 {
		t.Errorf("before the first scan: %+v, %v", l, err)
	}
	agents, global := filepath.Join(f.dir, "AGENTS.md"), filepath.Join(f.home, ".codex", "AGENTS.md")
	f.now = f.now.Add(-48 * time.Hour)
	f.write(agents, "one")
	f.now = f.now.Add(48 * time.Hour)
	f.scan()
	since := f.now
	f.scan() // nothing changed

	f.now = f.now.Add(10 * time.Hour)
	f.write(agents, "two")
	f.write(global, "be brief") // new since the watch began
	f.scan()
	// A second edit soon after belongs to the same round of editing.
	f.now = f.now.Add(20 * time.Minute)
	f.write(agents, "three")
	f.scan()
	// A file that is only touched did not change.
	f.now = f.now.Add(5 * time.Hour)
	f.write(global, "be brief")
	f.scan()
	f.now = f.now.Add(5 * time.Hour)
	if err := os.Remove(agents); err != nil {
		t.Fatal(err)
	}
	f.scan()

	l, err := f.List(ctx, Query{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := f.text(l.Items), "0h shop AGENTS.md watched x1 deleted; 10h codex AGENTS.md watched x1; 10h shop AGENTS.md watched x2; 68h shop AGENTS.md file x1"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if l.WatchedSince != since.UnixMilli() {
		t.Errorf("watched since %d, want %d", l.WatchedSince, since.UnixMilli())
	}
	// Nothing of the content is stored.
	versions, err := f.st.Instructions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range versions {
		if v.Hash != "" && len(v.Hash) != 32 || strings.Contains(v.Hash, "brief") {
			t.Errorf("stored %+v", v)
		}
	}
	if got := f.text(f.list(Query{Agent: model.AgentClaudeCode})); strings.Contains(got, "codex") || !strings.Contains(got, "shop") {
		t.Errorf("for Claude Code: %s", got)
	}
	if got := f.list(Query{From: f.now.Add(-time.Hour).UnixMilli()}); len(got) != 1 {
		t.Errorf("the last hour: %s", f.text(got))
	}
	if _, err := f.List(ctx, Query{From: 5, To: 4}); !errors.Is(err, store.ErrBadQuery) {
		t.Errorf("reversed: %v", err)
	}
}

func TestSharedFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need a privilege")
	}
	f := newFixture(t)
	other := filepath.Join(filepath.Dir(f.dir), "other")
	f.session(other, f.now.Add(-time.Hour), model.AgentClaudeCode)
	f.scan()
	f.now = f.now.Add(time.Hour)
	f.write(filepath.Join(f.dir, "AGENTS.md"), "one")
	f.write(filepath.Join(f.home, ".codex", "AGENTS.md"), "mine")
	f.write(filepath.Join(other, "CLAUDE.md"), "x")
	for link, to := range map[string]string{filepath.Join(f.dir, "CLAUDE.md"): "AGENTS.md", filepath.Join(f.home, ".claude", "CLAUDE.md"): filepath.Join(f.home, ".codex", "AGENTS.md")} {
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(to, link); err != nil {
			t.Fatal(err)
		}
	}
	f.scan()
	// One change with both names, not two; and the user's own file, which two
	// agents read, belongs to neither of them.
	got := strings.Split(f.text(f.list(Query{})), "; ")
	slices.Sort(got)
	if want := []string{"0h  CLAUDE.md+AGENTS.md watched x1", "0h other CLAUDE.md watched x1", "0h shop AGENTS.md+CLAUDE.md watched x1"}; !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	var id int64
	if err := f.st.Reader().QueryRow("SELECT id FROM projects WHERE name = 'shop'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if got := f.list(Query{Project: id}); len(got) != 2 {
		t.Errorf("of one project: %s", f.text(got))
	}
}

func TestGitHistory(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	f := newFixture(t)
	git := func(at time.Time, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = f.dir
		date := fmt.Sprintf("@%d +0000", at.Unix())
		cmd.Env = append(gitcmd.CleanEnv(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com",
			"GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date, "GIT_CONFIG_GLOBAL="+os.DevNull)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	path := filepath.Join(f.dir, "CLAUDE.md")
	f.write(path, "0")
	git(f.now, "init", "-q")
	for i, h := range []int{72, 48, 30} {
		f.write(path, strings.Repeat("x", i+1))
		git(f.now, "add", "-A")
		git(f.now.Add(-time.Duration(h)*time.Hour), "commit", "-q", "-m", "x")
	}
	f.now = f.now.Add(time.Hour)
	f.scan() // of what is already committed
	f.now = f.now.Add(9 * time.Hour)
	f.write(path, "later")
	f.scan()
	// Once it is watched, a commit of the same change adds nothing.
	git(f.now.Add(time.Hour), "commit", "-q", "-a", "-m", "later")
	if got, want := f.text(f.list(Query{})), "0h shop CLAUDE.md watched x1; 40h shop CLAUDE.md git x1; 58h shop CLAUDE.md git x1; 82h shop CLAUDE.md git x1"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := f.list(Query{From: f.now.Add(-60 * time.Hour).UnixMilli()}); len(got) != 3 {
		t.Errorf("the last 60 hours: %s", f.text(got))
	}
}

func TestDefaultModel(t *testing.T) {
	f := newFixture(t)
	day := func(ago, n int, mdl, effort string, more ...model.Request) {
		reqs := more
		for range n {
			reqs = append(reqs, model.Request{Model: mdl, Effort: effort})
		}
		f.session(f.dir, f.now.AddDate(0, 0, -ago).Add(-time.Hour), model.AgentClaudeCode, reqs...)
	}
	day(20, 30, "opus", "high")
	day(19, 30, "opus", "high")
	day(18, 30, "sonnet", "high") // one day of trying it out
	day(17, 30, "opus", "high")
	day(16, 5, "haiku", "") // too little to tell
	day(15, 15, "opus", "high", slices.Repeat([]model.Request{{Model: "sonnet"}}, 14)...)
	day(14, 25, "opus", "medium", slices.Repeat([]model.Request{{Model: "sonnet", Origin: model.OriginAutomation}}, 90)...)
	day(13, 25, "opus", "medium")
	day(1, 30, "fable", "")
	got := f.list(Query{})
	if len(got) != 1 || got[0].Kind != KindModel || got[0].From != "opus/high" || got[0].To != "opus/medium" || got[0].Agent != model.AgentClaudeCode ||
		time.UnixMilli(got[0].At).Day() != f.now.AddDate(0, 0, -14).Day() {
		t.Fatalf("got %+v", got)
	}
	// A second day confirms the last one. The period can begin after the days
	// that tell what the default was.
	day(0, 30, "fable", "")
	if got := f.list(Query{From: f.now.AddDate(0, 0, -5).UnixMilli()}); len(got) != 1 || got[0].From != "opus/medium" || got[0].To != "fable" {
		t.Errorf("got %+v", got)
	}
}

// macOS asks the user when a program looks into some of their folders.
func TestPrivateFolders(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("only macOS guards folders")
	}
	f := newFixture(t)
	dir := filepath.Join(f.home, "Documents", "secret")
	f.session(dir, f.now.Add(-time.Hour), model.AgentClaudeCode)
	f.write(filepath.Join(dir, "CLAUDE.md"), "x")
	f.write(filepath.Join(f.dir, "AGENTS.md"), "x")
	targets, err := f.targets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(targets, func(x target) bool { return strings.HasPrefix(x.path, dir) }) || !slices.ContainsFunc(targets, func(x target) bool { return strings.HasPrefix(x.path, f.dir) }) {
		t.Errorf("targets = %+v", targets)
	}
}
