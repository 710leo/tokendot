package evals

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

// The files of an eval set, under evals/<set>/ in the data directory:
//
//	set.json
//	<task>/task.toml             source, difficulty, prepare command, failure modes
//	<task>/instruction.md        the request a contestant gets
//	<task>/environment/repo/     the repository as it was, with one commit
//	<task>/environment/cache/    build caches the prepare command filled
//	<task>/tests/test.sh         the hidden check; exit code 0 passes
//	<task>/tests/files/          test files copied over the result before the check
//	<task>/solution/fix.patch    what the user committed
//	<task>/review.md             why the user rejected the task
//	<task>/checks.json           the last validation
//	runs/<run>/<task>/           the answers, test output and judgments
//
// The task folders follow the layout of Harbor tasks.
const (
	fileSet         = "set.json"
	fileTask        = "task.toml"
	fileInstruction = "instruction.md"
	fileReview      = "review.md"
	fileChecks      = "checks.json"
	dirRuns         = "runs"
)

var (
	pathRepo   = filepath.Join("environment", "repo")
	pathCache  = filepath.Join("environment", "cache")
	pathScript = filepath.Join("tests", "test.sh")
	pathFiles  = filepath.Join("tests", "files")
	pathPatch  = filepath.Join("solution", "fix.patch")
)

const (
	defaultTaskTimeout = 1800 // seconds a contestant has for a task
	defaultTestTimeout = 600
	maxTimeout         = 4 * 3600
	// placeholder marks an instruction nobody wrote yet.
	placeholder = "<!-- tokendot: replace this file with the request -->"
	maxText     = 200_000 // characters of a diff the interface shows
)

type setFile struct {
	SchemaVersion int    `json:"schema_version"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	CreatedBy     string `json:"created_by"`
}

type taskFile struct {
	Metadata struct {
		Title      string `toml:"title"`
		Difficulty string `toml:"difficulty"`
	} `toml:"metadata"`
	Verifier struct {
		TimeoutSec   float64  `toml:"timeout_sec"`
		FailureModes []string `toml:"failure_modes"`
	} `toml:"verifier"`
	Agent struct {
		TimeoutSec float64 `toml:"timeout_sec"`
	} `toml:"agent"`
	Environment struct {
		Prepare string `toml:"prepare"`
	} `toml:"environment"`
}

// readTask reads task.toml. The agent edits this file by hand, so what is
// wrong with it is said in words it can act on.
func readTask(dir string) (taskFile, error) {
	var t taskFile
	if _, err := toml.DecodeFile(filepath.Join(dir, fileTask), &t); err != nil {
		return t, fmt.Errorf("%s: %w", fileTask, err)
	}
	t.Metadata.Title = strings.TrimSpace(t.Metadata.Title)
	switch {
	case t.Metadata.Title == "":
		return t, fmt.Errorf("%s: metadata.title is empty", fileTask)
	case !slices.Contains(Tiers, t.Metadata.Difficulty):
		return t, fmt.Errorf("%s: metadata.difficulty must be easy, medium or hard", fileTask)
	}
	for _, s := range []struct {
		name string
		v    *float64
		def  float64
	}{{"agent.timeout_sec", &t.Agent.TimeoutSec, defaultTaskTimeout}, {"verifier.timeout_sec", &t.Verifier.TimeoutSec, defaultTestTimeout}} {
		if *s.v == 0 {
			*s.v = s.def
		}
		if *s.v < 1 || *s.v > maxTimeout {
			return t, fmt.Errorf("%s: %s must be from 1 to %d", fileTask, s.name, maxTimeout)
		}
	}
	return t, nil
}

func taskTOML(c Candidate) string {
	q := strconv.Quote
	return fmt.Sprintf(`version = "1.0"

[metadata]
title = %s
difficulty = %s                    # easy, medium or hard
source_session = %s
source_agent = %s
source_model = %s
start_commit = %s
start_exact = %t                       # false: worked out from the branch and the time
reference_commit = %s

[agent]
timeout_sec = %d

[verifier]
timeout_sec = %d
# What went wrong or was corrected in the session. The judging model checks the
# answers for these; the contestants never see them.
failure_modes = []

[environment]
# Runs once in the snapshot, with network access, before anyone starts. It must
# not change tracked files. Example: "go mod download"
prepare = ""
`, tomlString(c.Title), q(c.Tier), q(c.ID), q(c.Agent), q(c.Model), q(c.Start.Commit), c.Start.Exact, q(c.Reference.Commit),
		defaultTaskTimeout, defaultTestTimeout)
}

// tomlString writes s as a basic string. A JSON string without the escapes
// TOML lacks is one.
func tomlString(s string) string {
	b, _ := json.Marshal(strings.ToValidUTF8(s, "?"))
	return strings.ReplaceAll(string(b), "\x7f", `\u007f`)
}

// slug turns a name into a folder name: ASCII letters and digits, or fallback
// when there are none, as in a Chinese name.
func slug(name, fallback string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
		if b.Len() >= 40 {
			break
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) < 3 {
		return fallback
	}
	return s
}

// idPattern is what set, task and run IDs look like. They become path elements,
// so nothing else is ever joined to a path.
var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)

// taskHash identifies the state of the files a review and a validation are
// about.
func taskHash(dir string) (string, error) {
	h := sha256.New()
	add := func(path string) error {
		b, err := os.ReadFile(filepath.Join(dir, path))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", filepath.ToSlash(path), len(b))
		h.Write(b)
		return nil
	}
	for _, p := range []string{fileTask, fileInstruction, pathPatch} {
		if err := add(p); err != nil {
			return "", err
		}
	}
	files, err := listFiles(filepath.Join(dir, "tests"))
	if err != nil {
		return "", err
	}
	for _, f := range files {
		if err := add(filepath.Join("tests", f)); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:16]), nil
}

// listFiles lists the regular files under dir, relative to it, in order. A
// missing dir has none.
func listFiles(dir string) ([]string, error) {
	out := []string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() && d.Name() != ".DS_Store" {
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			out = append(out, rel)
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return []string{}, nil
	}
	return out, err
}

// dirSize adds up the files under dir. What cannot be read counts as nothing.
func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

// copyTree copies a folder with its symbolic links and permissions. dst must
// not exist yet.
func copyTree(src, dst string) error {
	if err := cloneTree(src, dst); err == nil {
		return nil
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(to, info.Mode().Perm()|0o700)
		case d.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(link, to)
		case d.Type().IsRegular():
			return copyFile(p, to, info.Mode().Perm())
		}
		return nil // sockets and the like
	})
}

func copyFile(src, dst string, perm fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm|0o200)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// overlay copies the files under src over a working copy. A contestant may
// have left a symbolic link where a test file goes; it is replaced, not
// followed, so that nothing outside the copy is written.
func overlay(src, dst string) error {
	files, err := listFiles(src)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(src, f))
		if err != nil {
			return err
		}
		info, err := os.Stat(filepath.Join(src, f))
		if err != nil {
			return err
		}
		if err := root.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			return err
		}
		if err := root.RemoveAll(f); err != nil {
			return err
		}
		if err := root.WriteFile(f, b, info.Mode().Perm()); err != nil {
			return err
		}
	}
	return nil
}

func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, append(b, '\n'))
}

// readText reads a file for showing, "" when it is missing.
func readText(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.ToValidUTF8(string(b), "\ufffd")
}

// clip cuts s to n characters and says whether it had to.
func clip(s string, n int) (string, bool) {
	if len(s) <= n || utf8.RuneCountInString(s) <= n {
		return s, false
	}
	for i := range s {
		if n == 0 {
			return s[:i], true
		}
		n--
	}
	return s, false
}
