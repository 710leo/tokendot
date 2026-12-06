package claudecode

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

func TestParseStatusline(t *testing.T) {
	const mtime = 1795190000000
	cases := []struct {
		name string
		in   string
		want []model.RateLimit
	}{
		{"both windows", `{"model":{"id":"x"},"rate_limits":{"five_hour":{"used_percentage":79,"resets_at":1795194600},"seven_day":{"used_percentage":75.5,"resets_at":1795294800}}}`, []model.RateLimit{
			{Agent: model.AgentClaudeCode, Name: "five_hour", TS: mtime, UsedPercent: 79, WindowMinutes: 300, ResetsAt: 1795194600000},
			{Agent: model.AgentClaudeCode, Name: "seven_day", TS: mtime, UsedPercent: 75.5, WindowMinutes: 10080, ResetsAt: 1795294800000},
		}},
		{"one window, no reset time", `{"rate_limits":{"seven_day":{"used_percentage":3}}}`, []model.RateLimit{
			{Agent: model.AgentClaudeCode, Name: "seven_day", TS: mtime, UsedPercent: 3, WindowMinutes: 10080},
		}},
		{"unknown window and missing value skipped", `{"rate_limits":{"five_hour":{"resets_at":1},"one_day":{"used_percentage":5}}}`, nil},
		{"no rate_limits (API key login)", `{"model":{"id":"x"},"cost":{}}`, nil},
		{"null rate_limits", `{"rate_limits":null}`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ParseStatusline([]byte(c.in), mtime)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v\nwant %+v", got, c.want)
			}
		})
	}
	// A file caught halfway through being rewritten.
	for _, in := range []string{"", `{"rate_limits":{"five_hour":{"used_perc`, `{"rate_limits":[1]}`} {
		if _, err := ParseStatusline([]byte(in), mtime); err == nil {
			t.Errorf("ParseStatusline(%q) gave no error", in)
		}
	}
}

func TestStatuslinePath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	for in, want := range map[string]string{
		"":                       "/tmp/claude-statusline-last.json",
		"  ":                     "/tmp/claude-statusline-last.json",
		"/var/tmp/sl.json":       "/var/tmp/sl.json",
		" /var/tmp/sl.json ":     "/var/tmp/sl.json",
		"~/.claude/sl-last.json": filepath.Join(home, ".claude", "sl-last.json"),
		// Git Bash forms mean nothing special outside Windows.
		"/c/work/sl.json": "/c/work/sl.json",
		`~\sl.json`:       `~\sl.json`,
	} {
		if got := statuslinePath(in, "darwin"); got != want {
			t.Errorf("statuslinePath(%q, darwin) = %q, want %q", in, got, want)
		}
	}
	// On Windows the snippet's /tmp is the temporary folder the script's
	// shell maps it to, and that shell's home and drive forms work too.
	tmp := os.TempDir()
	for in, want := range map[string]string{
		"":                       filepath.Join(tmp, "claude-statusline-last.json"),
		"/tmp/a/sl.json":         filepath.Join(tmp, "a", "sl.json"),
		"/tmpdir/sl.json":        "/tmpdir/sl.json",
		`D:\sl.json`:             `D:\sl.json`,
		"~/.claude/sl-last.json": filepath.Join(home, ".claude", "sl-last.json"),
		`~\sl-last.json`:         filepath.Join(home, "sl-last.json"),
		"/c/work/sl.json":        `C:\work\sl.json`,
		"/D/sl.json":             `D:\sl.json`,
		"/t/sl.json":             `T:\sl.json`,
		"/cc/sl.json":            "/cc/sl.json",
		"/1/sl.json":             "/1/sl.json",
		"/c":                     "/c",
		`~sl.json`:               `~sl.json`,
	} {
		if got := statuslinePath(in, "windows"); got != want {
			t.Errorf("statuslinePath(%q, windows) = %q, want %q", in, got, want)
		}
	}
}

func TestValidStatuslineSetting(t *testing.T) {
	if _, err := os.UserHomeDir(); err != nil {
		t.Skip(err)
	}
	valid := []string{"", "~/sl.json", "~/.claude/sl.json", "/tmp/sl.json", filepath.Join(t.TempDir(), "sl.json")}
	invalid := []string{"sl.json", "./sl.json", "~", "~sl.json"}
	if runtime.GOOS == "windows" {
		valid = append(valid, `C:\Users\me\sl.json`, "c:/Users/me/sl.json", `\\server\share\sl.json`)
		// The home and drive forms of Git Bash and MSYS2.
		valid = append(valid, `~\sl.json`, `~\.claude\sl.json`, "/c/work/sl.json", "/D/sl.json")
		// No drive: TokenDot would look on its current drive, the script's
		// shell under its own root.
		invalid = append(invalid, "/var/tmp/sl.json", `\tmp\sl.json`, `C:sl.json`, "/tmp", "/cc/sl.json", "/c")
	} else {
		valid = append(valid, "/var/tmp/sl.json", "/c/work/sl.json")
		invalid = append(invalid, `C:\Users\me\sl.json`, `\\server\share\sl.json`, `~\sl.json`)
	}
	for _, v := range valid {
		if !ValidStatuslineSetting(v) {
			t.Errorf("ValidStatuslineSetting(%q) = false, want true", v)
		}
	}
	for _, v := range invalid {
		if ValidStatuslineSetting(v) {
			t.Errorf("ValidStatuslineSetting(%q) = true, want false", v)
		}
	}

	// An accepted "/tmp/..." names the file in the temporary folder on
	// Windows, the folder t.TempDir is under.
	if runtime.GOOS == "windows" {
		dir := t.TempDir()
		rel, err := filepath.Rel(os.TempDir(), dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sl.json"), []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		v := "/tmp/" + filepath.ToSlash(rel) + "/sl.json"
		if st := ProbeStatusline(StatuslinePath(v)); !ValidStatuslineSetting(v) || !st.Found || st.Error != "" {
			t.Errorf("%q: valid %v, probe %+v", v, ValidStatuslineSetting(v), st)
		}
	}
}

func TestReadAndProbeStatusline(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.json")
	if _, _, err := ReadStatusline(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: err = %v, want fs.ErrNotExist", err)
	}
	if st := ProbeStatusline(missing); st != (StatuslineState{Path: missing}) {
		t.Errorf("probe missing = %+v", st)
	}

	good := filepath.Join(dir, "good.json")
	if err := os.WriteFile(good, []byte(`{"rate_limits":{"five_hour":{"used_percentage":12,"resets_at":1795194600}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	limits, mtime, err := ReadStatusline(good)
	if err != nil || len(limits) != 1 || mtime == 0 || limits[0].TS != mtime {
		t.Errorf("read good = %+v, %d, %v", limits, mtime, err)
	}
	if st := ProbeStatusline(good); !st.Found || st.Limits != 1 || st.UpdatedAt != mtime || st.Error != "" {
		t.Errorf("probe good = %+v", st)
	}

	empty := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if st := ProbeStatusline(empty); !st.Found || st.Limits != 0 || st.Error == "" || st.UpdatedAt == 0 {
		t.Errorf("probe empty = %+v", st)
	}

	if st := ProbeStatusline(dir); !st.Found || !strings.Contains(st.Error, "not a regular file") {
		t.Errorf("probe dir = %+v", st)
	}
}

func TestQuotaRejection(t *testing.T) {
	line := func(ts, quota string) string {
		return `{"type":"assistant","uuid":"u-` + ts + `","timestamp":"2026-11-09T14:` + ts + `.000Z","sessionId":"s","isApiErrorMessage":true,"error":"rate_limit","apiErrorStatus":429,"message":{"model":"<synthetic>","content":[]},"quotaLimits":` + quota + "}\n"
	}
	in := line("00:00", `{"status":"rejected","resetsAt":1794235800,"rateLimitType":"five_hour"}`) +
		line("01:00", `{"status":"rejected","resetsAt":1794240000,"rateLimitType":"five_hour"}`) +
		line("02:00", `{"status":"allowed_warning","resetsAt":1794250000,"rateLimitType":"seven_day"}`) +
		line("03:00", `{"status":"rejected","resetsAt":1794260000,"rateLimitType":"overage"}`) +
		line("04:00", `{"status":"rejected","rateLimitType":"seven_day"}`)
	recs, _ := parseBytes(t, filepath.Join(t.TempDir(), "p", "s.jsonl"), []byte(in), 0)
	var got []model.RateLimit
	for _, r := range recs {
		if r, ok := r.(model.RateLimit); ok {
			got = append(got, r)
		}
	}
	// Only the latest rejection with a known window and a reset time counts.
	want := []model.RateLimit{{Agent: model.AgentClaudeCode, Name: "five_hour", TS: 1794232860000, UsedPercent: 100, WindowMinutes: 300, ResetsAt: 1794240000000}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}
