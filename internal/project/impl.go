package project

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// defaultResolver serves Resolve. It is built on first use so that the temp
// directories reflect the environment of the running process.
var defaultResolver = sync.OnceValue(func() *resolver {
	return newResolver(systemTempRoots())
})

func resolve(cwd string) Info { return defaultResolver().resolve(cwd) }

// systemTempRoots lists the directories whose contents count as throwaway
// work. The fixed Unix paths are included on every system: on Windows they
// can only match a drive-less path, which session files never contain.
func systemTempRoots() []string {
	roots := []string{os.TempDir(), "/tmp", "/private/tmp", "/var/folders", "/private/var/folders"}
	if runtime.GOOS == "windows" {
		roots = append(roots, os.Getenv("TEMP"), os.Getenv("TMP"))
	}
	return roots
}

// resolver maps working directories to projects and remembers the answers.
// Tests build their own with explicit temp roots, because t.TempDir() is
// itself under a system temp directory.
type resolver struct {
	tempRoots []string

	mu    sync.RWMutex
	cache map[string]Info
}

func newResolver(tempRoots []string) *resolver {
	r := &resolver{cache: make(map[string]Info)}
	seen := make(map[string]bool)
	for _, root := range tempRoots {
		// An unset variable must not become "." and swallow relative paths.
		if root == "" {
			continue
		}
		// On Windows a folder also has a long and a short name, and a
		// recorded path may use either; the forms are worked out once here
		// rather than for every path compared.
		for _, form := range pathForms(filepath.Clean(root)) {
			if !seen[form] {
				seen[form] = true
				r.tempRoots = append(r.tempRoots, form)
			}
		}
	}
	return r
}

func (r *resolver) resolve(cwd string) Info {
	if cwd == "" {
		return Info{}
	}
	p := filepath.Clean(cwd)

	r.mu.RLock()
	info, ok := r.cache[p]
	r.mu.RUnlock()
	if ok {
		return info
	}

	info = r.compute(p)
	r.mu.Lock()
	r.cache[p] = info
	r.mu.Unlock()
	return info
}

func (r *resolver) compute(p string) Info {
	for _, root := range r.tempRoots {
		if isUnder(p, root) {
			return Info{Root: TempRoot, Name: TempRoot, Kind: KindTemp}
		}
	}
	if _, err := os.Stat(p); err != nil {
		return dirInfo(p, KindDir)
	}
	for dir := p; ; {
		if root, ok := repoRootAt(dir); ok {
			return dirInfo(root, KindRepo)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return dirInfo(p, KindDir)
		}
		dir = parent
	}
}

func dirInfo(root, kind string) Info {
	return Info{Root: root, Name: filepath.Base(root), Kind: kind}
}

// repoRootAt reports whether dir holds a .git entry and, if so, which
// directory is the project root for it.
func repoRootAt(dir string) (string, bool) {
	gitPath := filepath.Join(dir, ".git")
	fi, err := os.Stat(gitPath)
	if err != nil {
		return "", false
	}
	if fi.IsDir() {
		return dir, true
	}
	// A .git file points elsewhere. For a worktree that is
	// <main>/.git/worktrees/<name>, and the main repository is the project.
	// For a submodule or anything unrecognized the directory itself is.
	gitdir := readGitdir(gitPath)
	if gitdir == "" {
		return dir, true
	}
	gitdir = filepath.FromSlash(gitdir)
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(dir, gitdir)
	}
	if main, ok := worktreeMain(filepath.Clean(gitdir)); ok {
		return main, true
	}
	return dir, true
}

// readGitdir returns the path from the "gitdir:" line of a .git file, or ""
// when the file cannot be read or has no such line.
func readGitdir(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "gitdir:"); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

// worktreeMain finds a ".git/worktrees/<name>" run of path segments in a
// cleaned gitdir and returns what precedes it. Matching whole segments keeps
// names such as "my.git" or "worktrees-old" from being mistaken for it.
func worktreeMain(gitdir string) (string, bool) {
	sep := string(filepath.Separator)
	marker := sep + ".git" + sep + "worktrees" + sep
	i := strings.LastIndex(gitdir, marker)
	if i < 0 {
		return "", false
	}
	name, _, _ := strings.Cut(gitdir[i+len(marker):], sep)
	if name == "" {
		return "", false
	}
	main := gitdir[:i]
	// The main repository sat at the filesystem root, e.g. "/.git/worktrees/x".
	if main == "" || main == filepath.VolumeName(gitdir) {
		main += sep
	}
	return main, true
}

// isUnder reports whether p is root or inside it, comparing whole path
// segments so that /tmpfoo is not inside /tmp. Both must be cleaned.
func isUnder(p, root string) bool {
	if runtime.GOOS == "windows" {
		// Windows paths are case-insensitive, and TEMP often differs in case
		// from the paths agents record.
		p, root = strings.ToLower(p), strings.ToLower(root)
	}
	if p == root {
		return true
	}
	if !strings.HasSuffix(root, string(filepath.Separator)) {
		root += string(filepath.Separator)
	}
	return strings.HasPrefix(p, root)
}
