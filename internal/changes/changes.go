// Package changes keeps track of when the user changed what their coding
// agents work with: the instruction files, and the model and effort they use
// by default. A comparison of the time before with the time after needs that
// moment, and nobody writes it down.
//
// Of an instruction file only the time, the size and a hash are stored, never
// its content.
package changes

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/710leo/tokendot/internal/gitcmd"
	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/project"
	"github.com/710leo/tokendot/internal/store"
)

const (
	scanEvery = 5 * time.Minute
	// activeFor is how long after its last session a project is still looked at.
	activeFor = 60 * 24 * time.Hour
	// burst joins the saves of one round of editing into one change.
	burst = time.Hour
	// maxFile is the largest instruction file that is hashed. Agents cut off
	// far smaller ones.
	maxFile = 4 << 20

	maxDays = 365
	dayMS   = 24 * 60 * 60 * 1000
)

// Kinds of changes.
const (
	KindInstructions = "instructions"
	KindModel        = "model"
)

// Where the time of an instruction change comes from.
const (
	SourceWatched = "watched" // TokenDot saw the file change
	SourceGit     = "git"     // a commit, from before TokenDot watched the file
	SourceFile    = "file"    // the file's own time, from before TokenDot watched it
)

// Change is one thing the user changed, and when.
type Change struct {
	At   int64  `json:"at"`
	Kind string `json:"kind"`
	// Project is empty for what applies to all projects.
	ProjectID int64  `json:"project_id,omitempty"`
	Project   string `json:"project,omitempty"`
	// Agent is set when only one agent uses it.
	Agent string `json:"agent,omitempty"`

	// Of an instruction file. Files has several names when they are links to
	// the same file.
	Files   []string `json:"files,omitempty"`
	Path    string   `json:"path,omitempty"`
	Source  string   `json:"source,omitempty"`
	Edits   int      `json:"edits,omitempty"` // changes within an hour of the one before count as one
	Deleted bool     `json:"deleted,omitempty"`

	// Of the default model, as model/effort.
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`

	lastAt int64 // of the last edit
}

// List is the body of GET /changes.
type List struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
	// WatchedSince is when TokenDot began to watch the files. Before it only
	// commits tell of a change. 0 when it has not begun yet.
	WatchedSince int64    `json:"watched_since"`
	Items        []Change `json:"items"` // newest first
}

// Store is the part of the database this package needs.
type Store interface {
	Reader() *sql.DB
	Instructions(ctx context.Context) ([]store.InstructionVersion, error)
	SaveInstruction(ctx context.Context, v store.InstructionVersion) error
}

// Options configures New.
type Options struct {
	Store  Store
	Home   string
	Getenv func(string) string // nil means os.Getenv
	Now    func() time.Time    // nil means time.Now
	Zone   *time.Location      // for the days of the default model; nil means local
	Logger *slog.Logger
}

// Engine watches the instruction files and lists the changes.
type Engine struct {
	o  Options
	mu sync.Mutex // one scan at a time
}

// New returns an Engine. Nothing is watched until Run.
func New(o Options) *Engine {
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Zone == nil {
		o.Zone = time.Local
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Engine{o: o}
}

// Run looks at the files now and then until ctx is done.
func (e *Engine) Run(ctx context.Context) {
	t := time.NewTicker(scanEvery)
	defer t.Stop()
	for {
		if err := e.Scan(ctx); err != nil && ctx.Err() == nil {
			e.o.Logger.Warn("changes: looking at the instruction files", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// target is an instruction file that is watched.
type target struct {
	path      string   // with links resolved
	files     []string // the names it has, "AGENTS.md"
	projectID int64
	project   string
	agent     string
}

// projectFiles are the names in the root of a project.
var projectFiles = []string{"AGENTS.md", "CLAUDE.md", filepath.Join(".claude", "CLAUDE.md"), "GEMINI.md"}

// targets lists the files to watch: the user's own, and those in the projects
// that had a session lately.
func (e *Engine) targets(ctx context.Context) ([]target, error) {
	byPath := map[string]*target{}
	var order []string
	add := func(path string, t target) {
		name := filepath.Base(path)
		if e.private(path) {
			return
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			real = path // gone, or never there
		}
		if e.private(real) {
			return
		}
		if have := byPath[real]; have != nil {
			if !slices.Contains(have.files, name) {
				have.files = append(have.files, name)
			}
			if t.projectID == 0 && have.agent != t.agent {
				have.agent = "" // two agents share it
			}
			return
		}
		t.path, t.files = real, []string{name}
		byPath[real] = &t
		order = append(order, real)
	}
	home := func(env string, parts ...string) string {
		if env != "" {
			if dir := e.o.Getenv(env); dir != "" {
				return dir
			}
		}
		return filepath.Join(append([]string{e.o.Home}, parts...)...)
	}
	add(filepath.Join(home("CLAUDE_CONFIG_DIR", ".claude"), "CLAUDE.md"), target{agent: model.AgentClaudeCode})
	add(filepath.Join(home("CODEX_HOME", ".codex"), "AGENTS.md"), target{agent: model.AgentCodex})
	add(filepath.Join(home("", ".gemini"), "GEMINI.md"), target{agent: model.AgentAgy})
	add(filepath.Join(home("", ".config", "opencode"), "AGENTS.md"), target{agent: model.AgentOpenCode})

	rows, err := e.o.Store.Reader().QueryContext(ctx, `SELECT p.id, p.name, p.root FROM projects p WHERE p.kind != ? AND EXISTS (
		SELECT 1 FROM sessions s WHERE s.project_id = p.id AND s.started_at >= ?) ORDER BY p.id`,
		project.KindTemp, e.o.Now().Add(-activeFor).UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t target
		var root string
		if err := rows.Scan(&t.projectID, &t.project, &root); err != nil {
			return nil, err
		}
		if !filepath.IsAbs(root) {
			continue
		}
		for _, f := range projectFiles {
			add(filepath.Join(root, f), t)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]target, len(order))
	for i, p := range order {
		out[i] = *byPath[p]
	}
	return out, nil
}

// private reports a folder that macOS guards: looking into it would make the
// system ask the user whether TokenDot may, out of nowhere.
func (e *Engine) private(path string) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	for _, dir := range []string{"Desktop", "Documents", "Downloads", "Library", "Music", "Movies", "Pictures"} {
		if strings.HasPrefix(path, filepath.Join(e.o.Home, dir)+string(filepath.Separator)) {
			return true
		}
	}
	return strings.HasPrefix(path, "/Volumes/")
}

// Scan looks at every file once and records those that changed.
func (e *Engine) Scan(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	targets, err := e.targets(ctx)
	if err != nil {
		return err
	}
	versions, err := e.o.Store.Instructions(ctx)
	if err != nil {
		return err
	}
	last := map[string]store.InstructionVersion{}
	for _, v := range versions {
		last[v.Path] = v // in order of time
	}
	for _, t := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		prev, known := last[t.path]
		next, ok := e.look(t.path, prev, known)
		if !ok {
			continue
		}
		if err := e.o.Store.SaveInstruction(ctx, next); err != nil {
			return err
		}
	}
	return nil
}

// look returns the row to store for a file, and false when there is nothing new.
func (e *Engine) look(path string, prev store.InstructionVersion, known bool) (store.InstructionVersion, bool) {
	now := e.o.Now().UnixMilli()
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if !known || prev.Hash == "" {
			return prev, false
		}
		return store.InstructionVersion{Path: path, SeenAt: now, At: now}, true
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxFile {
		return prev, false
	}
	mtime := info.ModTime().UnixNano()
	if known && prev.Hash != "" && prev.Mtime == mtime && prev.Size == info.Size() {
		return prev, false
	}
	hash, err := hashFile(path)
	if err != nil {
		return prev, false // the next scan tries again
	}
	if known && prev.Hash == hash {
		prev.Mtime, prev.Size = mtime, info.Size()
		return prev, true
	}
	at := info.ModTime().UnixMilli()
	// A copy can keep an older time than that of the content it replaced.
	if at > now || known && at < prev.At {
		at = now
	}
	return store.InstructionVersion{Path: path, SeenAt: now, At: at, Hash: hash, Size: info.Size(), Mtime: mtime}, true
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, maxFile)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil))[:32], nil
}

// Query selects changes.
type Query struct {
	From, To int64 // unix ms; 0 means 90 days back, and now
	Project  int64 // also lists what applies to all projects; 0 for everything
	Agent    string
}

// List returns the changes in a period, newest first.
func (e *Engine) List(ctx context.Context, q Query) (List, error) {
	if q.To == 0 {
		q.To = e.o.Now().UnixMilli() + 1
	}
	if q.From == 0 {
		q.From = q.To - 1 - 90*dayMS
	}
	if q.From < 0 || q.From >= q.To || q.To-q.From > (maxDays+1)*dayMS {
		return List{}, fmt.Errorf("%w: from must be before to, and at most %d days", store.ErrBadQuery, maxDays)
	}
	out := List{From: q.From, To: q.To, Items: []Change{}}
	files, since, err := e.instructions(ctx, q)
	if err != nil {
		return List{}, err
	}
	out.WatchedSince = since
	models, err := e.defaults(ctx, q)
	if err != nil {
		return List{}, err
	}
	for _, c := range append(files, models...) {
		if c.At >= q.From && c.At < q.To && (q.Agent == "" || c.Agent == "" || c.Agent == q.Agent) {
			out.Items = append(out.Items, c)
		}
	}
	slices.SortStableFunc(out.Items, func(a, b Change) int { return cmp.Compare(b.At, a.At) })
	return out, nil
}

// instructions returns the changes of instruction files and since when they
// are watched.
func (e *Engine) instructions(ctx context.Context, q Query) ([]Change, int64, error) {
	targets, err := e.targets(ctx)
	if err != nil {
		return nil, 0, err
	}
	versions, err := e.o.Store.Instructions(ctx)
	if err != nil {
		return nil, 0, err
	}
	byPath := map[string][]store.InstructionVersion{}
	var since int64
	for _, v := range versions {
		byPath[v.Path] = append(byPath[v.Path], v)
		if since == 0 || v.SeenAt < since {
			since = v.SeenAt
		}
	}
	if q.Project != 0 {
		targets = slices.DeleteFunc(targets, func(t target) bool { return t.projectID != 0 && t.projectID != q.Project })
	}
	found := make([][]Change, len(targets))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, t := range targets {
		vs := byPath[t.path]
		if len(vs) == 0 {
			continue // never there
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			found[i] = fileChanges(ctx, t, vs, since, q.From)
		})
	}
	wg.Wait()
	return slices.Concat(found...), since, ctx.Err()
}

// fileChanges lists the changes of one file: the commits from before it was
// watched, then what was seen.
func fileChanges(ctx context.Context, t target, vs []store.InstructionVersion, since, from int64) []Change {
	var out []Change
	add := func(at int64, source string, deleted bool) {
		if n := len(out); n > 0 && at-out[n-1].lastAt < burst.Milliseconds() {
			c := &out[n-1]
			c.Edits++
			c.lastAt, c.Deleted = at, deleted
			return
		}
		out = append(out, Change{At: at, Kind: KindInstructions, ProjectID: t.projectID, Project: t.project, Agent: t.agent, Files: t.files, Path: t.path,
			Source: source, Edits: 1, Deleted: deleted, lastAt: at})
	}
	first := vs[0]
	commits, tracked := commitTimes(ctx, t.path, from, first.SeenAt)
	for _, at := range commits {
		add(at, SourceGit, false)
	}
	switch {
	case first.At >= since:
		add(first.At, SourceWatched, false) // written after the watch began
	case !tracked:
		add(first.At, SourceFile, false)
	}
	for _, v := range vs[1:] {
		add(v.At, SourceWatched, v.Hash == "")
	}
	return out
}

// commitTimes are the times of the commits that changed a file in [from, to),
// in order. tracked is false when no repository has the file.
func commitTimes(ctx context.Context, path string, from, to int64) (at []int64, tracked bool) {
	dir, name := filepath.Dir(path), filepath.Base(path)
	if out, err := gitcmd.Run(ctx, dir, nil, nil, "ls-files", "--", name); err != nil || len(out) == 0 {
		return nil, false
	}
	out, err := gitcmd.Run(ctx, dir, nil, nil, "log", "--format=%at", "--since="+strconv.FormatInt(from/1000, 10), "--", name)
	if err != nil {
		return nil, true
	}
	for line := range strings.Lines(string(out)) {
		if s, err := strconv.ParseInt(strings.TrimSpace(line), 10, 64); err == nil && s*1000 >= from && s*1000 < to {
			at = append(at, s*1000)
		}
	}
	slices.Sort(at)
	return at, true
}
