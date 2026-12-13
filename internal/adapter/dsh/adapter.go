// Package dsh reads DeepSeek Harness (dsh) session logs.
//
// dsh keeps one directory per session under <DSH_HOME>/sessions/<project>/,
// holding the session's event log: session.v<N>.jsonl.zstd by default, or
// session.v<N>.jsonl when compression is turned off. N is the log format
// generation. A migrated session keeps its older generations beside the
// newest, so only the newest one is read.
package dsh

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/710leo/tokendot/internal/model"
)

// Adapter parses dsh session logs. It holds no state between calls, so one
// value can parse many files concurrently.
type Adapter struct{}

var _ model.StreamAdapter = (*Adapter)(nil)

// New returns a DeepSeek Harness adapter.
func New() *Adapter { return &Adapter{} }

func (*Adapter) Name() string { return model.AgentDsh }

// Version is bumped whenever parsing changes, so ingest re-reads stored files.
func (*Adapter) Version() int { return 2 }

// HomeDir returns dsh's data directory: DSH_HOME when it is set and not
// blank, otherwise ~/.dsh. A leading ~ is expanded as dsh does.
func HomeDir() string {
	home, _ := os.UserHomeDir()
	if dir := os.Getenv("DSH_HOME"); strings.TrimSpace(dir) != "" {
		switch {
		case dir == "~":
			dir = home
		case strings.HasPrefix(dir, "~/") || strings.HasPrefix(dir, `~\`):
			if home == "" {
				return ""
			}
			dir = filepath.Join(home, dir[2:])
		}
		if abs, err := filepath.Abs(dir); err == nil {
			return abs
		}
		return dir
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".dsh")
}

// Roots returns the dsh sessions directory.
func (*Adapter) Roots() []string {
	home := HomeDir()
	if home == "" {
		return nil
	}
	return []string{filepath.Join(home, "sessions")}
}

// logName matches a session log file name and captures its generation.
// Generation 0 is the unversioned session.jsonl.
var logName = regexp.MustCompile(`^session(?:\.v([1-9][0-9]*))?\.jsonl(\.zstd)?$`)

// generation returns the format generation of a session log file name, or
// -1 when name is not one.
func generation(name string) int {
	m := logName.FindStringSubmatch(name)
	if m == nil {
		return -1
	}
	if m[1] == "" {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return -1
	}
	return n
}

// minGeneration is the oldest log format read. Generations 0 and 1 pack
// several events into one row; dsh migrates them on open, and the
// migration writes a newer generation beside them.
const minGeneration = 2

// Match reports whether path is the newest session log of its session:
// <root>/<project>/<session>/session.v<N>.jsonl[.zstd] with N >= 2 and no
// higher generation in the same directory.
func (a *Adapter) Match(path string) bool {
	gen := generation(filepath.Base(path))
	if gen < minGeneration {
		return false
	}
	inRoot := false
	for _, root := range a.Roots() {
		rel, err := filepath.Rel(root, path)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) == 3 && parts[0] != "" && parts[1] != "" {
			inRoot = true
			break
		}
	}
	return inRoot && newest(path, gen)
}

// newest reports whether no other session log in path's directory has a
// higher generation. An unreadable directory counts path as the newest.
func newest(path string, gen int) bool {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return true
	}
	for _, e := range entries {
		if g := generation(e.Name()); g > gen && !e.IsDir() {
			return false
		}
	}
	return true
}
