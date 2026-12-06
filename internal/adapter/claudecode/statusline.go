package claudecode

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/710leo/tokendot/internal/model"
)

// limitWindows are the plan-limit windows TokenDot shows for Claude Code, with
// their length in minutes. limitNames is their display order.
var limitWindows = map[string]int64{"five_hour": 300, "seven_day": 10080}

var limitNames = []string{"five_hour", "seven_day"}

// StatuslineSetting is the settings key holding the path of the status line
// snapshot. Empty means DefaultStatuslinePath.
const StatuslineSetting = "claude_statusline_file"

// DefaultStatuslinePath is where TokenDot looks for the snapshot when the
// setting is empty, written the way the settings page's snippet writes it.
const DefaultStatuslinePath = "/tmp/claude-statusline-last.json"

// maxStatusline caps how much of the snapshot is read; a real one is a few KB.
const maxStatusline = 1 << 20

// StatuslinePath returns the file a setting value points at. A leading "~/"
// is the home directory.
//
// On Windows the shell that runs a status line script (Git Bash, MSYS2) has
// its own path forms, and these name the same file for TokenDot as for the
// script, so a path typed the way that shell writes it works:
//   - "/tmp/..." is the user's temporary folder, which that shell maps /tmp
//     to, so the snippet's default path works unchanged;
//   - "~\..." is the home directory, like "~/...";
//   - "/c/..." (one letter, then a slash) is "C:\...", the way that shell
//     names drives.
//
// "/tmp/..." is checked first. On other systems "/c/..." is an ordinary
// absolute path and "~\..." is left as it is.
func StatuslinePath(setting string) string { return statuslinePath(setting, runtime.GOOS) }

func statuslinePath(setting, goos string) string {
	p := strings.TrimSpace(setting)
	if p == "" {
		p = DefaultStatuslinePath
	}
	windows := goos == "windows"
	if rest, ok := cutHome(p, windows); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	if !windows {
		return p
	}
	if rest, ok := strings.CutPrefix(p, "/tmp/"); ok {
		return filepath.Join(os.TempDir(), rest)
	}
	if len(p) >= 3 && p[0] == '/' && isASCIILetter(p[1]) && p[2] == '/' {
		// Built by hand rather than with filepath, so that tests asking for
		// Windows on another system get the same result.
		return strings.ToUpper(p[1:2]) + `:\` + strings.ReplaceAll(p[3:], "/", `\`)
	}
	return p
}

// cutHome removes a leading "~/", or on Windows also "~\".
func cutHome(p string, windows bool) (string, bool) {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return rest, true
	}
	if windows {
		return strings.CutPrefix(p, `~\`)
	}
	return p, false
}

func isASCIILetter(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }

// ValidStatuslineSetting reports whether a setting value names a file that
// StatuslinePath can locate: empty, or a value it turns into an absolute path
// on this system. "~/..." passes everywhere. On Windows so do drive and UNC
// paths, "~\...", "/tmp/..." and "/c/...". Other paths starting with "/" or
// "\" have no drive there: TokenDot would look on its current drive while the
// script's shell writes under its own root, so Windows refuses them.
func ValidStatuslineSetting(setting string) bool {
	return setting == "" || filepath.IsAbs(StatuslinePath(setting))
}

// ParseStatusline reads a saved copy of the JSON Claude Code passes to the
// status line command on stdin. TokenDot never writes that file: the user's
// own status line script does. The payload carries no time of its own, so
// mtime (unix ms) is the snapshot time. A payload without rate_limits, as
// with an API key login or before a session's first response, yields no
// limits and no error.
func ParseStatusline(b []byte, mtime int64) ([]model.RateLimit, error) {
	var p struct {
		RateLimits map[string]*struct {
			UsedPercentage *float64 `json:"used_percentage"`
			ResetsAt       *float64 `json:"resets_at"`
		} `json:"rate_limits"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	var out []model.RateLimit
	for _, name := range limitNames {
		w := p.RateLimits[name]
		if w == nil || w.UsedPercentage == nil {
			continue
		}
		r := model.RateLimit{Agent: model.AgentClaudeCode, Name: name, TS: mtime, UsedPercent: *w.UsedPercentage, WindowMinutes: limitWindows[name]}
		if w.ResetsAt != nil {
			r.ResetsAt = int64(*w.ResetsAt * 1000)
		}
		out = append(out, r)
	}
	return out, nil
}

// ReadStatusline reads and parses the snapshot at path. It returns
// fs.ErrNotExist (wrapped) when there is no file.
func ReadStatusline(path string) ([]model.RateLimit, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("%s is not a regular file", path)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxStatusline+1))
	if err != nil {
		return nil, 0, err
	}
	if len(b) > maxStatusline {
		return nil, 0, fmt.Errorf("%s is larger than %d bytes", path, maxStatusline)
	}
	mtime := info.ModTime().UnixMilli()
	limits, err := ParseStatusline(b, mtime)
	return limits, mtime, err
}

// StatuslineState is what TokenDot finds at the snapshot path. It is part of
// GET /status, so its json tags are a contract.
type StatuslineState struct {
	Path  string `json:"path"`
	Found bool   `json:"found"`
	// UpdatedAt is the file's modification time, unix ms; 0 when not found.
	UpdatedAt int64 `json:"updated_at"`
	// Limits counts the windows the file has a value for.
	Limits int `json:"limits"`
	// Error says why an existing file could not be used.
	Error string `json:"error,omitempty"`
}

// ProbeStatusline reports on the snapshot at path.
func ProbeStatusline(path string) StatuslineState {
	st := StatuslineState{Path: path}
	limits, mtime, err := ReadStatusline(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return st
	case err != nil:
		// mtime stays 0 when the file is there but cannot be opened.
		st.Found, st.UpdatedAt, st.Error = true, mtime, err.Error()
		return st
	}
	st.Found, st.UpdatedAt, st.Limits = true, mtime, len(limits)
	return st
}
