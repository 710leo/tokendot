package evals

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// gitTimeout bounds one git command. Archiving a large repository takes the
// longest.
const gitTimeout = 2 * time.Minute

// git runs git in dir and returns its standard output. The user's hooks,
// signing and external diff tools never run: the output is parsed, and a
// signing prompt would hang.
func git(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	return gitInput(ctx, dir, env, nil, args...)
}

func gitInput(ctx context.Context, dir string, env []string, stdin []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	pre := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "commit.gpgsign=false", "-c", "core.quotepath=off",
		"-c", "core.fsmonitor=false", "-c", "diff.noprefix=false", "-c", "diff.mnemonicPrefix=false", "-c", "color.ui=false"}
	cmd := exec.CommandContext(ctx, "git", append(pre, args...)...)
	cmd.Dir = dir
	cmd.Env = append(cleanGitEnv(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	cmd.Env = append(cmd.Env, env...)
	cmd.WaitDelay = 2 * time.Second
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, tail(strings.TrimSpace(errOut.String()), 300))
	}
	return out.Bytes(), nil
}

// cleanGitEnv is the environment without the variables that point git at a
// repository: TokenDot may have been started from inside one.
func cleanGitEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return env
}

func gitLine(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := git(ctx, dir, nil, args...)
	return strings.TrimSpace(string(out)), err
}

// hexHash guards what goes to git as a revision: a name starting with "-"
// would be read as an option.
var hexHash = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// startCommit finds the commit a session began from. Codex records it. For
// Claude Code it is the last commit on the session's branch before it began.
func startCommit(ctx context.Context, repo, recorded, branch string, at int64) (Start, bool) {
	if hexHash.MatchString(recorded) {
		if h, err := gitLine(ctx, repo, "rev-parse", "-q", "--verify", recorded+"^{commit}"); err == nil {
			return Start{Commit: h, Branch: branch, Exact: true}, true
		}
		return Start{}, false
	}
	ref, ok := branchRef(ctx, repo, branch)
	if !ok {
		return Start{}, false
	}
	h, err := gitLine(ctx, repo, "rev-list", "-1", "--first-parent", "--before="+gitTime(at), ref, "--")
	if err != nil || h == "" {
		return Start{}, false
	}
	return Start{Commit: h, Branch: branch}, true
}

// branchRef is the full name of a local branch, or of its remote copy when the
// local one was deleted.
func branchRef(ctx context.Context, repo, branch string) (string, bool) {
	if branch == "" {
		return "", false
	}
	for _, ref := range []string{"refs/heads/" + branch, "refs/remotes/origin/" + branch} {
		if _, err := git(ctx, repo, nil, "show-ref", "--verify", "--quiet", ref); err == nil {
			return ref, true
		}
	}
	return "", false
}

func gitTime(ms int64) string { return "@" + strconv.FormatInt(ms/1000, 10) + " +0000" }

// commit is one commit after the start.
type commit struct {
	hash string
	at   int64 // unix ms
}

// commitsAfter lists the commits that build on start, were made between from
// and to and are reachable from ref, oldest first.
func commitsAfter(ctx context.Context, repo, start, ref string, from, to int64) ([]commit, error) {
	out, err := git(ctx, repo, nil, "rev-list", "--reverse", "--topo-order", "--ancestry-path", "--timestamp", "--no-merges", start+".."+ref, "--")
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(parseCommits(out), func(c commit) bool { return c.at < from || c.at >= to }), nil
}

// ownWork finds the commits a session made itself, on whatever branch, by the
// times of its git commit calls. The work is then exactly what lies between
// the parent of the first and the last of them. It goes by the author's time,
// which a later rebase or cherry-pick keeps. others counts the commits in
// between that the session did not make.
func ownWork(ctx context.Context, repo string, calls []int64, from int64) (start, tip string, commits, others int, ok bool) {
	if len(calls) == 0 {
		return
	}
	own := func(at int64) bool {
		return slices.ContainsFunc(calls, func(call int64) bool { return at >= call-1000 && at <= call+ownCommitSlack.Milliseconds() })
	}
	list := func(args ...string) []commit {
		out, err := git(ctx, repo, nil, append([]string{"log", "--format=%at %H"}, args...)...)
		if err != nil {
			return nil
		}
		return parseCommits(out)
	}
	var last []commit // the newest own commit, with its copies on other branches
	for _, c := range list("--all", "--no-merges", "--since="+gitTime(from), "--") {
		switch {
		case !own(c.at), len(last) > 0 && c.at < last[0].at:
		case len(last) > 0 && c.at == last[0].at:
			last = append(last, c)
		default:
			last = []commit{c}
		}
	}
	if len(last) == 0 {
		return
	}
	tip = last[0].hash
	for _, c := range last[1:] {
		if _, err := git(ctx, repo, nil, "merge-base", "--is-ancestor", c.hash, "HEAD"); err == nil {
			tip = c.hash // the copy that was kept
		}
	}
	first, seen, mine := "", 0, 0
	for _, c := range list("--first-parent", "--max-count=500", tip, "--") {
		if c.at < from-ownCommitSlack.Milliseconds() {
			break
		}
		seen++
		if own(c.at) {
			mine++
			first, commits, others = c.hash, seen, seen-mine
		}
	}
	start, err := gitLine(ctx, repo, "rev-parse", "-q", "--verify", first+"^")
	return start, tip, commits, others, err == nil
}

// parseCommits reads lines of "<unix seconds> <hash>".
func parseCommits(out []byte) []commit {
	var list []commit
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		ts, hash, ok := strings.Cut(line, " ")
		if sec, err := strconv.ParseInt(ts, 10, 64); ok && err == nil {
			list = append(list, commit{hash, sec * 1000})
		}
	}
	return list
}

// fileChange is one line of git diff --numstat.
type fileChange struct {
	path           string
	added, removed int
}

func parseNumstat(out []byte) []fileChange {
	var list []fileChange
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.SplitN(line, "\t", 3)
		if len(f) != 3 {
			continue
		}
		// Binary files have "-" for both numbers and count as no lines.
		add, _ := strconv.Atoi(f[0])
		del, _ := strconv.Atoi(f[1])
		list = append(list, fileChange{f[2], add, del})
	}
	return list
}

func totals(list []fileChange) (files, added, removed int) {
	for _, c := range list {
		added += c.added
		removed += c.removed
	}
	return len(list), added, removed
}

// diffArgs are the options every stored diff is made with. Renames are written
// out as a removal and an addition so that a diff applies on its own.
var diffArgs = []string{"diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--binary"}

func diffBetween(ctx context.Context, dir string, env []string, from, to string) (patch []byte, changes []fileChange, err error) {
	if patch, err = git(ctx, dir, env, append(diffArgs, from, to, "--")...); err != nil {
		return nil, nil, err
	}
	num, err := git(ctx, dir, env, "diff", "--no-ext-diff", "--no-renames", "--numstat", from, to, "--")
	return patch, parseNumstat(num), err
}

// testFile matches the paths of test files in the usual layouts.
var testFile = regexp.MustCompile(`(?i)(^|/)(tests?|__tests__|spec|e2e|testdata|fixtures)/|_test\.\w+$|(^|/)test_[^/]*\.py$|\.(test|spec)\.\w+$|(Test|Tests|Spec)\.(java|kt|swift|cs|scala|php)$`)

func testFiles(list []fileChange) []string {
	out := []string{}
	for _, c := range list {
		if testFile.MatchString(c.path) {
			out = append(out, c.path)
		}
	}
	return out
}

// makeSnapshot unpacks a commit into dir and turns it into a repository of its
// own with a single commit, which it returns. A worktree or a clone would
// carry the later history, and with it the answer.
func makeSnapshot(ctx context.Context, repo, commit, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// Through an index of its own rather than git archive, whose output leaves
	// out the paths marked export-ignore, tests among them in many projects.
	index := filepath.Join(filepath.Dir(dir), "snapshot.index")
	defer os.Remove(index)
	env := []string{"GIT_INDEX_FILE=" + index}
	if _, err := git(ctx, repo, env, "read-tree", commit); err != nil {
		return "", err
	}
	if _, err := git(ctx, repo, env, "checkout-index", "--all", "--force", "--prefix="+filepath.ToSlash(dir)+"/"); err != nil {
		return "", err
	}
	// Tracked files that the project's .gitignore matches were in the start, so
	// they belong in the snapshot too.
	if _, err := git(ctx, dir, nil, "init", "-q", "--initial-branch=main", "--template="); err != nil {
		return "", err
	}
	if _, err := git(ctx, dir, nil, "add", "--all", "--force"); err != nil {
		return "", err
	}
	return commitAll(ctx, dir, "Start")
}

func commitAll(ctx context.Context, dir, message string) (string, error) {
	_, err := git(ctx, dir, []string{"GIT_AUTHOR_NAME=TokenDot", "GIT_AUTHOR_EMAIL=eval@localhost", "GIT_COMMITTER_NAME=TokenDot", "GIT_COMMITTER_EMAIL=eval@localhost"},
		"commit", "-q", "--allow-empty", "--no-verify", "-m", message)
	if err != nil {
		return "", err
	}
	return gitLine(ctx, dir, "rev-parse", "HEAD")
}

// workDiff is everything that changed in a working copy since base, committed
// or not, new files included. Ignored files, such as build output, stay out.
func workDiff(ctx context.Context, dir, base string) (patch []byte, changes []fileChange, err error) {
	if _, err := git(ctx, dir, nil, "add", "--all"); err != nil {
		return nil, nil, err
	}
	tree, err := gitLine(ctx, dir, "write-tree")
	if err != nil {
		return nil, nil, err
	}
	return diffBetween(ctx, dir, nil, base, tree)
}

// applyPatch applies a stored diff to a working copy.
func applyPatch(ctx context.Context, dir string, patch []byte) error {
	if len(bytes.TrimSpace(patch)) == 0 {
		return nil
	}
	_, err := gitInput(ctx, dir, nil, patch, "apply", "--whitespace=nowarn", "--binary", "-")
	return err
}

// patchTrees compares the results of two diffs against the same snapshot. The
// objects it makes go to a folder of their own: written into the snapshot they
// would put the reference answer within a contestant's reach.
func patchTrees(ctx context.Context, repo, base string, from, to []byte) ([]byte, error) {
	tmp, err := os.MkdirTemp("", "tokendot-diff-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	objects := filepath.Join(tmp, "objects")
	if err := os.Mkdir(objects, 0o700); err != nil {
		return nil, err
	}
	shared := []string{"GIT_OBJECT_DIRECTORY=" + objects, "GIT_ALTERNATE_OBJECT_DIRECTORIES=" + filepath.Join(repo, ".git", "objects")}
	tree := func(name string, patch []byte) (string, error) {
		env := append([]string{"GIT_INDEX_FILE=" + filepath.Join(tmp, name)}, shared...)
		if _, err := git(ctx, repo, env, "read-tree", base); err != nil {
			return "", err
		}
		if len(bytes.TrimSpace(patch)) > 0 {
			if _, err := gitInput(ctx, repo, env, patch, "apply", "--cached", "--whitespace=nowarn", "--binary", "-"); err != nil {
				return "", err
			}
		}
		out, err := git(ctx, repo, env, "write-tree")
		return strings.TrimSpace(string(out)), err
	}
	a, err := tree("a", from)
	if err != nil {
		return nil, err
	}
	b, err := tree("b", to)
	if err != nil {
		return nil, err
	}
	return git(ctx, repo, shared, append(diffArgs, a, b, "--")...)
}

// gitAvailable reports whether git can be run at all.
func gitAvailable() error {
	if _, err := exec.LookPath("git"); err != nil {
		return errors.New("git was not found")
	}
	return nil
}

// tail keeps the last n bytes of s, starting at a whole character.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	for len(s) > 0 && s[0]&0xc0 == 0x80 {
		s = s[1:]
	}
	return s
}
