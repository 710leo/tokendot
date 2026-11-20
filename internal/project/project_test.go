package project

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// mkdirs creates dir and its parents under base and returns its path.
func mkdirs(t *testing.T, base string, elem ...string) string {
	t.Helper()
	p := filepath.Join(append([]string{base}, elem...)...)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func check(t *testing.T, r *resolver, cwd string, want Info) {
	t.Helper()
	if got := r.resolve(cwd); got != want {
		t.Errorf("resolve(%q) = %+v, want %+v", cwd, got, want)
	}
}

func TestPlainDirectory(t *testing.T) {
	base := t.TempDir()
	dir := mkdirs(t, base, "plain", "sub")
	check(t, newResolver(nil), dir, Info{Root: dir, Name: "sub", Kind: KindDir})
}

func TestRepository(t *testing.T) {
	base := t.TempDir()
	repo := mkdirs(t, base, "myrepo")
	mkdirs(t, repo, ".git")
	nested := mkdirs(t, repo, "a", "b")
	want := Info{Root: repo, Name: "myrepo", Kind: KindRepo}

	r := newResolver(nil)
	check(t, r, repo, want)
	check(t, r, nested, want)
}

func TestWorktree(t *testing.T) {
	base := t.TempDir()
	main := mkdirs(t, base, "src", "main-repo")
	mkdirs(t, main, ".git", "worktrees", "feature")
	wt := mkdirs(t, base, "elsewhere", "feature-wt")
	gitdir := filepath.Join(main, ".git", "worktrees", "feature")
	// Git writes forward slashes even on Windows.
	writeFile(t, filepath.Join(wt, ".git"), "gitdir: "+filepath.ToSlash(gitdir)+"\n")
	sub := mkdirs(t, wt, "pkg")

	want := Info{Root: main, Name: "main-repo", Kind: KindRepo}
	r := newResolver(nil)
	check(t, r, wt, want)
	check(t, r, sub, want)
}

func TestWorktreeRelativeGitdir(t *testing.T) {
	base := t.TempDir()
	main := mkdirs(t, base, "main")
	mkdirs(t, main, ".git", "worktrees", "wt")
	wt := mkdirs(t, base, "trees", "wt")
	writeFile(t, filepath.Join(wt, ".git"), "gitdir: ../../main/.git/worktrees/wt\r\n")

	check(t, newResolver(nil), wt, Info{Root: main, Name: "main", Kind: KindRepo})
}

func TestSubmodule(t *testing.T) {
	base := t.TempDir()
	super := mkdirs(t, base, "super")
	mkdirs(t, super, ".git", "modules", "lib")
	lib := mkdirs(t, super, "lib")
	writeFile(t, filepath.Join(lib, ".git"), "gitdir: ../.git/modules/lib\n")
	inner := mkdirs(t, lib, "src")

	want := Info{Root: lib, Name: "lib", Kind: KindRepo}
	r := newResolver(nil)
	check(t, r, lib, want)
	check(t, r, inner, want)
}

func TestGitFileWithoutGitdir(t *testing.T) {
	base := t.TempDir()
	dir := mkdirs(t, base, "odd")
	writeFile(t, filepath.Join(dir, ".git"), "garbage\n")
	check(t, newResolver(nil), dir, Info{Root: dir, Name: "odd", Kind: KindRepo})
}

func TestLookalikeWorktreeSegments(t *testing.T) {
	base := t.TempDir()
	dir := mkdirs(t, base, "proj")
	// "my.git/worktrees" is not a ".git/worktrees" segment pair.
	writeFile(t, filepath.Join(dir, ".git"), "gitdir: "+filepath.ToSlash(filepath.Join(base, "my.git", "worktrees", "x"))+"\n")
	check(t, newResolver(nil), dir, Info{Root: dir, Name: "proj", Kind: KindRepo})
}

func TestMissingDirectory(t *testing.T) {
	base := t.TempDir()
	repo := mkdirs(t, base, "repo")
	mkdirs(t, repo, ".git")
	// A deleted directory is its own project even inside a repository: there
	// is nothing on disk left to walk from.
	gone := filepath.Join(repo, "deleted", "dir")
	check(t, newResolver(nil), gone, Info{Root: gone, Name: "dir", Kind: KindDir})
}

func TestTempRoots(t *testing.T) {
	base := t.TempDir()
	tmp := mkdirs(t, base, "tmp")
	repo := mkdirs(t, tmp, "repo")
	mkdirs(t, repo, ".git")
	temp := Info{Root: TempRoot, Name: TempRoot, Kind: KindTemp}

	r := newResolver([]string{tmp + string(filepath.Separator), ""})
	check(t, r, tmp, temp)
	check(t, r, repo, temp) // a repository inside temp is still temp
	check(t, r, filepath.Join(tmp, "missing", "x"), temp)
	other := mkdirs(t, base, "tmpfoo")
	check(t, r, other, Info{Root: other, Name: "tmpfoo", Kind: KindDir})
	// An empty root must not turn into "." and claim relative paths.
	check(t, r, "rel", Info{Root: "rel", Name: "rel", Kind: KindDir})
}

func TestDefaultTempRoots(t *testing.T) {
	temp := Info{Root: TempRoot, Name: TempRoot, Kind: KindTemp}
	for _, p := range []string{
		"/tmp/tokendot-does-not-exist/x",
		"/private/tmp",
		"/var/folders/ab/cd/T/x",
		"/private/var/folders/ab",
		filepath.Join(os.TempDir(), "tokendot-does-not-exist"),
		t.TempDir(),
	} {
		if got := Resolve(p); got != temp {
			t.Errorf("Resolve(%q) = %+v, want temp", p, got)
		}
	}
}

func TestEmpty(t *testing.T) {
	check(t, newResolver(nil), "", Info{})
	if got := Resolve(""); got != (Info{}) {
		t.Errorf("Resolve(\"\") = %+v, want zero", got)
	}
}

func TestPathCleaning(t *testing.T) {
	base := t.TempDir()
	repo := mkdirs(t, base, "repo")
	mkdirs(t, repo, ".git")
	mkdirs(t, repo, "a", "b")
	want := Info{Root: repo, Name: "repo", Kind: KindRepo}

	r := newResolver(nil)
	sep := string(filepath.Separator)
	check(t, r, repo+sep, want)
	check(t, r, repo+sep+filepath.Join("a", "b", "..", "..")+sep, want)
	check(t, r, filepath.Join(repo, "a")+sep+".."+sep+"a", want)

	plain := mkdirs(t, base, "plain")
	check(t, r, plain+sep+"x"+sep+"..", Info{Root: plain, Name: "plain", Kind: KindDir})
}

func TestCache(t *testing.T) {
	base := t.TempDir()
	repo := mkdirs(t, base, "repo")
	mkdirs(t, repo, ".git")
	want := Info{Root: repo, Name: "repo", Kind: KindRepo}

	r := newResolver(nil)
	check(t, r, repo, want)
	if err := os.RemoveAll(repo); err != nil {
		t.Fatal(err)
	}
	// Without the cache this would now be a missing plain directory. The
	// cache key is the cleaned path, so a different spelling also hits it.
	check(t, r, repo, want)
	check(t, r, repo+string(filepath.Separator), want)
}

func TestConcurrent(t *testing.T) {
	base := t.TempDir()
	var dirs []string
	for i := range 4 {
		repo := mkdirs(t, base, fmt.Sprintf("repo%d", i))
		mkdirs(t, repo, ".git")
		dirs = append(dirs, repo, mkdirs(t, repo, "sub"))
	}
	r := newResolver(nil)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 100 {
				d := dirs[(g+i)%len(dirs)]
				if got := r.resolve(d); got.Kind != KindRepo {
					t.Errorf("resolve(%q) = %+v", d, got)
				}
			}
		}()
	}
	wg.Wait()
}

func TestWorktreeMain(t *testing.T) {
	sep := string(filepath.Separator)
	cases := []struct {
		gitdir string
		main   string
		ok     bool
	}{
		{filepath.FromSlash("/r/main/.git/worktrees/x"), filepath.FromSlash("/r/main"), true},
		{filepath.FromSlash("/r/main/.git/worktrees/x/extra"), filepath.FromSlash("/r/main"), true},
		{filepath.FromSlash("/.git/worktrees/x"), sep, true},
		{filepath.FromSlash("/r/main/.git/worktrees"), "", false},
		{filepath.FromSlash("/r/main/.git/modules/x"), "", false},
		{filepath.FromSlash("/r/main.git/worktrees/x"), "", false},
	}
	for _, c := range cases {
		main, ok := worktreeMain(c.gitdir)
		if main != c.main || ok != c.ok {
			t.Errorf("worktreeMain(%q) = %q, %v; want %q, %v", c.gitdir, main, ok, c.main, c.ok)
		}
	}
}
