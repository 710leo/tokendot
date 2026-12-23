package evals

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	prepareTimeout = 15 * time.Minute
	outputTail     = 4000 // bytes kept of a command's output
	minInstruction = 20   // characters
)

// cacheEnv points the build caches at dir. A contestant's sandbox cannot write
// to the user's own caches, and sharing them would let one run help the next.
func cacheEnv(dir string) []string {
	return []string{
		"GOCACHE=" + filepath.Join(dir, "go-build"),
		"npm_config_cache=" + filepath.Join(dir, "npm"),
		"PIP_CACHE_DIR=" + filepath.Join(dir, "pip"),
		"UV_CACHE_DIR=" + filepath.Join(dir, "uv"),
		"PYTHONPYCACHEPREFIX=" + filepath.Join(dir, "pycache"),
	}
}

// workspace is a throwaway copy of a task's snapshot and caches, away from the
// eval set, whose folder holds the answer.
type workspace struct{ root, repo, cache string }

func (w workspace) remove() { _ = os.RemoveAll(w.root) }

// newWorkspace copies the snapshot of the task in dir. name is what the folder
// is called: some tools and prompts show it.
func newWorkspace(dir, name string) (workspace, error) {
	root, err := os.MkdirTemp("", "tokendot-eval-")
	if err != nil {
		return workspace{}, err
	}
	// The sandboxes compare real paths; the temporary folder is a link on macOS.
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	w := workspace{root: root, repo: filepath.Join(root, slug(name, "repo")), cache: filepath.Join(root, "cache")}
	if err := copyTree(filepath.Join(dir, pathRepo), w.repo); err != nil {
		w.remove()
		return workspace{}, fmt.Errorf("copying the snapshot: %w", err)
	}
	if _, err := os.Stat(filepath.Join(dir, pathCache)); err == nil {
		err = copyTree(filepath.Join(dir, pathCache), w.cache)
		if err != nil {
			w.remove()
			return workspace{}, fmt.Errorf("copying the caches: %w", err)
		}
	} else if err := os.Mkdir(w.cache, 0o700); err != nil {
		w.remove()
		return workspace{}, err
	}
	return w, nil
}

// script runs a shell script file in dir. ok says whether it exited with 0;
// err is set only when it could not be run to an end that means anything.
func (e *Engine) script(ctx context.Context, dir, file string, env []string, timeout time.Duration) (out string, ok bool, err error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd, err := e.runner.ScriptCommand(cctx, file)
	if err != nil {
		return "", false, err
	}
	cmd.Dir = dir
	cmd.Env = append(cmd.Env, env...)
	cmd.WaitDelay = 5 * time.Second
	buf := &tailWriter{max: outputTail}
	cmd.Stdout, cmd.Stderr = buf, buf
	runErr := cmd.Run()
	out = tail(strings.ToValidUTF8(buf.String(), "\ufffd"), outputTail)
	switch {
	case ctx.Err() != nil:
		return out, false, ctx.Err()
	case errors.Is(cctx.Err(), context.DeadlineExceeded):
		return out + fmt.Sprintf("\n[stopped after %s]", timeout), false, nil
	case runErr == nil:
		return out, true, nil
	case cmd.ProcessState == nil:
		return out, false, runErr
	}
	return out + fmt.Sprintf("\n[exit code %d]", cmd.ProcessState.ExitCode()), false, nil
}

// runTests puts a task's hidden tests into a workspace and runs its check.
func (e *Engine) runTests(ctx context.Context, taskDir string, w workspace, timeout time.Duration) (out string, ok bool, err error) {
	if err := overlay(filepath.Join(taskDir, pathFiles), w.repo); err != nil {
		return "", false, fmt.Errorf("copying the test files: %w", err)
	}
	file := filepath.Join(w.root, "test.sh")
	if err := copyFile(filepath.Join(taskDir, pathScript), file, 0o600); err != nil {
		return "", false, err
	}
	return e.script(ctx, w.repo, file, cacheEnv(w.cache), timeout)
}

// tailWriter keeps the last max bytes written to it, and a little more between
// two trims.
type tailWriter struct {
	max int
	buf []byte
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > 4*t.max {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

func (t *tailWriter) String() string { return string(t.buf[max(0, len(t.buf)-t.max):]) }

func hasTests(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, pathScript))
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

// validate checks one task. It calls no model.
func (e *Engine) validate(ctx context.Context, dir, snapshot string, prompts []string) ([]Check, error) {
	var checks []Check
	add := func(code string, ok bool, detail string) bool {
		checks = append(checks, Check{Code: code, OK: ok, Detail: detail})
		return ok
	}
	tf, err := readTask(dir)
	if err != nil {
		add(CheckFormat, false, err.Error())
		return checks, nil
	}
	instruction := readText(filepath.Join(dir, fileInstruction))
	if text := strings.TrimSpace(instruction); strings.Contains(text, placeholder) || len([]rune(text)) < minInstruction {
		add(CheckFormat, false, fileInstruction+" has no request yet")
		return checks, nil
	}
	add(CheckFormat, true, "")

	repo := filepath.Join(dir, pathRepo)
	head, err := gitLine(ctx, repo, "rev-parse", "HEAD")
	if err != nil || head != snapshot {
		add(CheckSnapshot, false, "environment/repo is not the snapshot TokenDot made")
		return checks, ctx.Err()
	}
	if dirty, err := gitLine(ctx, repo, "status", "--porcelain"); err != nil || dirty != "" {
		add(CheckSnapshot, false, "environment/repo was changed: "+tail(dirty, 300))
		return checks, ctx.Err()
	}
	patch, err := os.ReadFile(filepath.Join(dir, pathPatch))
	if err != nil {
		add(CheckSnapshot, false, "solution/fix.patch is missing")
		return checks, nil
	}
	add(CheckSnapshot, true, "")

	leaks, err := leakedNames(ctx, repo, instruction, string(patch), prompts)
	if err != nil {
		return nil, err
	}
	add(CheckLeak, len(leaks) == 0, strings.Join(leaks, ", "))

	if cmd := strings.TrimSpace(tf.Environment.Prepare); cmd != "" {
		detail, ok, err := e.prepare(ctx, dir, cmd)
		if err != nil {
			return nil, err
		}
		if !add(CheckPrepare, ok, detail) {
			return checks, nil
		}
	}

	files, err := listFiles(filepath.Join(dir, pathFiles))
	if err != nil {
		return nil, err
	}
	if !hasTests(dir) {
		detail := ""
		if len(files) > 0 {
			detail = "tests/files has test files but there is no tests/test.sh to run them"
		}
		checks = append(checks, Check{Code: CheckNoTests, Warn: true, Detail: detail})
		return checks, nil
	}
	timeout := seconds(tf.Verifier.TimeoutSec)
	for _, step := range []struct {
		code  string
		patch []byte
		want  bool
	}{{CheckTestsAtStart, nil, false}, {CheckTestsOnRef, patch, true}} {
		out, passed, err := e.tryTests(ctx, dir, step.patch, timeout)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			add(step.code, false, err.Error())
			continue
		}
		detail := ""
		if passed != step.want {
			detail = out
		}
		add(step.code, passed == step.want, detail)
	}
	return checks, nil
}

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

// tryTests runs the hidden tests on the snapshot with a patch applied.
func (e *Engine) tryTests(ctx context.Context, dir string, patch []byte, timeout time.Duration) (string, bool, error) {
	w, err := newWorkspace(dir, "repo")
	if err != nil {
		return "", false, err
	}
	defer w.remove()
	if err := applyPatch(ctx, w.repo, patch); err != nil {
		return "", false, err
	}
	return e.runTests(ctx, dir, w, timeout)
}

// prepare runs a task's prepare command in its snapshot, once per command.
// What it adds is hidden from git, so it never shows up in an answer; changing
// a tracked file is refused, because that would show up in every answer.
func (e *Engine) prepare(ctx context.Context, dir, command string) (detail string, ok bool, err error) {
	repo, cache := filepath.Join(dir, pathRepo), filepath.Join(dir, pathCache)
	marker := filepath.Join(dir, "environment", "prepared")
	if readText(marker) == command {
		return "", true, nil
	}
	_ = os.Remove(marker)
	exclude := filepath.Join(repo, ".git", "info", "exclude")
	if err := writeFile(exclude, nil); err != nil {
		return "", false, err
	}
	// Start from the bare snapshot: an earlier command may have left things.
	if _, err := git(ctx, repo, nil, "clean", "-ffdxq"); err != nil {
		return "", false, err
	}
	if err := os.RemoveAll(cache); err != nil {
		return "", false, err
	}
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return "", false, err
	}
	file := filepath.Join(dir, "environment", "prepare.sh")
	if err := writeFile(file, []byte("set -e\n"+command+"\n")); err != nil {
		return "", false, err
	}
	defer os.Remove(file)
	out, ok, err := e.script(ctx, repo, file, cacheEnv(cache), prepareTimeout)
	if err != nil || !ok {
		return out, false, err
	}
	if changed, err := gitLine(ctx, repo, "diff", "--name-only", "HEAD", "--"); err != nil {
		return "", false, err
	} else if changed != "" {
		if _, err := git(ctx, repo, nil, "reset", "-q", "--hard", "HEAD"); err != nil {
			return "", false, err
		}
		return "the prepare command changes tracked files: " + strings.ReplaceAll(changed, "\n", ", "), false, nil
	}
	left, err := git(ctx, repo, nil, "ls-files", "--others", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return "", false, err
	}
	var lines strings.Builder
	for _, p := range strings.Split(string(left), "\x00") {
		if p != "" {
			lines.WriteString("/" + excludeEscaper.Replace(p) + "\n")
		}
	}
	if err := writeFile(exclude, []byte(lines.String())); err != nil {
		return "", false, err
	}
	return "", true, writeFile(marker, []byte(command))
}

var excludeEscaper = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`)

var word = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]{3,}`)

// leakedNames lists the names in the instruction that give the answer away:
// they are in what the reference adds, but neither in the snapshot nor in what
// the user said.
func leakedNames(ctx context.Context, repo, instruction, patch string, prompts []string) ([]string, error) {
	added := map[string]bool{}
	for _, line := range strings.Split(patch, "\n") {
		if strings.HasPrefix(line, "+") {
			for _, w := range word.FindAllString(line, -1) {
				added[w] = true
			}
		}
	}
	said := strings.Join(prompts, "\n")
	out := []string{}
	for _, w := range word.FindAllString(instruction, -1) {
		if !added[w] || !identifier(w) || slices.Contains(out, w) || strings.Contains(said, w) {
			continue
		}
		// Exit code 1, the usual answer here, means no match.
		if _, err := git(ctx, repo, nil, "grep", "-q", "-w", "-F", "-e", w); err == nil {
			continue
		} else if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		out = append(out, w)
	}
	return out, nil
}

// identifier tells a name from an ordinary word: it has an underscore, a digit
// or a capital after the first letter, and is not written in capitals only.
func identifier(w string) bool {
	if strings.ContainsAny(w, "_0123456789") {
		return true
	}
	lower := false
	for i, r := range w {
		if i > 0 && unicode.IsUpper(r) && lower {
			return true
		}
		lower = lower || unicode.IsLower(r)
	}
	return false
}
