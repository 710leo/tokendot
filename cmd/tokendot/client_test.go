package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/api"
	"github.com/710leo/tokendot/internal/changes"
	"github.com/710leo/tokendot/internal/detect"
	"github.com/710leo/tokendot/internal/evals"
	"github.com/710leo/tokendot/internal/insight"
	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/pricing"
	"github.com/710leo/tokendot/internal/store"
)

// noAgents is a runner on a machine without any agent command line. The real
// one would find and start the user's.
type noAgents struct{}

func (noAgents) Available(_ context.Context, agent string) insight.AgentCLI {
	return insight.AgentCLI{Agent: agent}
}

func (noAgents) Run(context.Context, string, insight.CallOpts, string, []byte, time.Duration) (json.RawMessage, insight.CallUsage, error) {
	return nil, insight.CallUsage{}, errors.New("no agent")
}

func (noAgents) Command(context.Context, string, ...string) (*exec.Cmd, error) {
	return nil, errors.New("no agent")
}

func (noAgents) ScriptCommand(context.Context, string) (*exec.Cmd, error) {
	return nil, errors.New("no shell")
}

// startCore serves the API over a temporary database with one session in it.
func startCore(t *testing.T) (dataDir, url string) {
	t.Helper()
	ctx := context.Background()
	dataDir = t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dataDir, "tokendot.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.Now().Add(-time.Hour).UnixMilli()
	ok, lines, cost := true, 5, 1.5
	s := model.Session{ID: "claude-code:a/b c", Agent: model.AgentClaudeCode, Cwd: "/w", Title: "Fix it", StartedAt: now, LastAt: now + 1000, FilePath: "/none"}
	if err := st.Apply(ctx, store.Batch{File: store.FileState{Path: "/none", Agent: s.Agent, SessionID: s.ID}, Sessions: []model.Session{s},
		Projects:  map[string]store.ProjectInfo{"/w": {Root: "/w", Name: "w", Kind: "dir"}},
		Turns:     []model.Turn{{ID: "t", SessionID: s.ID, Agent: s.Agent, StartedAt: now, Origin: model.OriginHuman}},
		Requests:  []model.Request{{ID: "r", SessionID: s.ID, TurnID: "t", Agent: s.Agent, TS: now, Model: "m", Origin: model.OriginHuman, Kind: model.KindMessage, CostUSD: &cost}},
		ToolCalls: []model.ToolCall{{ID: "e", SessionID: s.ID, TurnID: "t", TS: now, Name: "Edit", Kind: model.ToolEdit, Origin: model.OriginHuman, OK: &ok, LinesAdded: &lines}},
	}); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	engine := evals.New(ctx, evals.Options{Store: st, Runner: noAgents{}, DataDir: dataDir, Logger: log})
	prices, err := pricing.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	api.IsBadQuery = func(err error) bool { return errors.Is(err, store.ErrBadQuery) }
	api.IsBadRequest = func(err error) bool { return errors.Is(err, detect.ErrBadRequest) }
	srv := httptest.NewServer(api.New(api.Deps{Store: st, Token: "ui", CLIToken: "cli", Evals: engine, Logger: log, Prices: prices,
		Findings: detect.New(st.Reader(), findingStates{st}, prices), Changes: changes.New(changes.Options{Store: st, Home: t.TempDir(), Logger: log})}))
	t.Cleanup(srv.Close)
	conn := connection{Port: srv.Listener.Addr().(*net.TCPAddr).Port, Token: "cli", PID: os.Getpid()}
	if err := conn.write(dataDir); err != nil {
		t.Fatal(err)
	}
	return dataDir, srv.URL
}

// tokendot runs a client command with --json and returns what it printed.
func tokendot(t *testing.T, dataDir string, command func(*client, []string) error, args ...string) (int, map[string]any) {
	t.Helper()
	var out, errOut bytes.Buffer
	c := &client{out: &out, err: &errOut, ctx: context.Background()}
	code := c.finish(command(c, append(args, "--json", "--data-dir", dataDir)))
	var v map[string]any
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		t.Fatalf("%v: output %q, stderr %q", args, out.String(), errOut.String())
	}
	if v["schema_version"] != float64(evals.SchemaVersion) {
		t.Errorf("%v: no schema version in %s", args, out.String())
	}
	return code, v
}

func errorCode(v map[string]any) any {
	e, _ := v["error"].(map[string]any)
	return e["code"]
}

func TestClient(t *testing.T) {
	dir, _ := startCore(t)
	code, v := tokendot(t, dir, runSessions, "list", "--days", "7")
	if items, _ := v["items"].([]any); code != 0 || len(items) != 1 {
		t.Errorf("sessions list: %d %v", code, v)
	}
	if code, v = tokendot(t, dir, runSessions, "show", "claude-code:a/b c"); code != 0 || v["title"] != "Fix it" || v["why"] != "no_repo" {
		t.Errorf("sessions show: %d %v", code, v)
	}
	if code, v = tokendot(t, dir, runStats, "--by", "model"); code != 0 || len(v["rows"].([]any)) != 1 {
		t.Errorf("stats: %d %v", code, v)
	}
	// The general questions.
	if code, v = tokendot(t, dir, runUsage, "--by", "agent", "--bucket", "week", "--project", "W"); code != 0 || len(v["rows"].([]any)) != 1 || v["total"].(map[string]any)["cost_usd"] != 1.5 {
		t.Errorf("usage: %d %v", code, v)
	}
	if code, v = tokendot(t, dir, runFindings, "--days", "7"); code != 0 || v["sessions"] != 1.0 || len(v["signals"].([]any)) == 0 {
		t.Errorf("findings: %d %v", code, v)
	}
	if code, v = tokendot(t, dir, runFindings, "adopt", "unverified_edits"); code != 0 || v["state"] != "adopted" {
		t.Errorf("findings adopt: %d %v", code, v)
	}
	if code, v = tokendot(t, dir, runFindings, "adopt", "unverified_edits"); code != 1 || errorCode(v) != "already_decided" {
		t.Errorf("findings adopt again: %d %v", code, v)
	}
	if code, v = tokendot(t, dir, runChanges); code != 0 || len(v["items"].([]any)) != 0 {
		t.Errorf("changes: %d %v", code, v)
	}
	if code, v = tokendot(t, dir, runCompare, "--at", time.Now().AddDate(0, 0, -1).Format("2006-01-02")); code != 0 || v["enough"] != false || v["changes"] == nil {
		t.Errorf("compare: %d %v", code, v)
	}
	// A bare list and a body without a version are wrapped.
	if code, v = tokendot(t, dir, runEval, "list"); code != 0 || v["items"] == nil {
		t.Errorf("eval list: %d %v", code, v)
	}
	for _, c := range []struct {
		name string
		run  func(*client, []string) error
		args []string
		exit int
		code string
	}{
		{"unknown session", runSessions, []string{"show", "nope"}, 1, "not_found"},
		{"bad grouping", runStats, []string{"--by", "color"}, 1, "bad_request"},
		{"unknown project", runUsage, []string{"--project", "nope"}, 1, "bad_request"},
		{"unknown finding", runFindings, []string{"adopt", "nope"}, 1, "bad_request"},
		{"bad time", runUsage, []string{"--from", "yesterday"}, 2, "usage"},
		{"no time to compare at", runCompare, nil, 2, "usage"},
		{"unusable session", runEval, []string{"create", "x", "--sessions", "claude-code:a/b c"}, 1, "bad_request"},
		{"unknown set", runEval, []string{"run", "我的/任务", "--contestants", "claude:a,claude:b"}, 1, "not_found"},
		{"bad contestant", runEval, []string{"estimate", "x", "--contestants", "gemini:a"}, 2, "usage"},
		{"missing argument", runEval, []string{"show"}, 2, "usage"},
		{"unknown flag", runEval, []string{"list", "--nope"}, 2, "usage"},
		{"unknown command", runEval, []string{"vote"}, 2, "usage"},
	} {
		if code, v := tokendot(t, dir, c.run, c.args...); code != c.exit || errorCode(v) != c.code {
			t.Errorf("%s: exit %d, %v", c.name, code, v)
		}
	}
}

func TestClientWithoutCore(t *testing.T) {
	dir := t.TempDir()
	if code, v := tokendot(t, dir, runStats); code != 1 || errorCode(v) != codeNotRunning {
		t.Errorf("no file: %d %v", code, v)
	}
	// The core crashed and something else answers on its port, or nothing does.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer other.Close()
	for _, port := range []int{other.Listener.Addr().(*net.TCPAddr).Port, 1} {
		if err := (connection{Port: port, PID: 1}).write(dir); err != nil {
			t.Fatal(err)
		}
		if code, v := tokendot(t, dir, runStats); code != 1 || errorCode(v) != codeNotRunning {
			t.Errorf("port %d: %d %v", port, code, v)
		}
	}
}

// A coding agent has the command line's token. What is the user's to decide
// must stay out of its reach.
func TestClientTokenIsLimited(t *testing.T) {
	_, url := startCore(t)
	do := func(token, method, path string) int {
		req, _ := http.NewRequest(method, url+path, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, c := range [][2]string{
		{"POST", "/api/v1/evals/consent"},
		{"POST", "/api/v1/evals/sets/x/tasks/y/review"},
		{"GET", "/api/v1/evals/runs/x/blind"},
		{"POST", "/api/v1/evals/runs/x/votes"},
		{"DELETE", "/api/v1/evals/sets/x"},
		{"DELETE", "/api/v1/evals/data"},
		{"PUT", "/api/v1/evals/picks/x"},
		{"PUT", "/api/v1/settings"},
		{"GET", "/api/v1/findings"},
		{"POST", "/api/v1/findings/advisor_cost/state"},
		{"GET", "/api/v1/cli"},
		{"POST", "/api/v1/cli/install"},
		{"POST", "/api/v1/cli/uninstall"},
		{"GET", "/api/v1/sessions"},
		{"GET", "/"},
		{"GET", "/api/v1/evals/../settings"},
	} {
		if got := do("cli", c[0], c[1]); got != http.StatusForbidden {
			t.Errorf("%s %s with the command line's token: %d", c[0], c[1], got)
		}
	}
	if got := do("cli", "GET", "/api/v1/evals/status"); got != http.StatusOK {
		t.Errorf("status: %d", got)
	}
	if got := do("ui", "POST", "/api/v1/evals/consent"); got != http.StatusOK {
		t.Errorf("the interface's token: %d", got)
	}
	// The token does not become a cookie, which would open the interface.
	if got := do("", "GET", "/?token=cli"); got != http.StatusUnauthorized {
		t.Errorf("as a link: %d", got)
	}
}

// Without --json the commands print tables for a person.
func TestClientTables(t *testing.T) {
	dir, _ := startCore(t)
	for _, c := range []struct {
		run  func(*client, []string) error
		args []string
		want []string
	}{
		{runUsage, []string{"--bucket", "day"}, []string{"w · m", "$1.50", "100%", "human $1.50"}},
		{runSessions, []string{"list"}, []string{"claude-code:a/b c", "small", "About 1 of 1 sessions and 100% of their cost"}},
		{runSessions, []string{"show", "claude-code:a/b c"}, []string{"Fix it", "waiting for you", "Cannot become a task: no_repo"}},
		{runStats, nil, []string{"small · claude-code/m", "1 (few)", "a correlation, not an effect"}},
		{runFindings, nil, []string{"unverified_edits", "do not add up their costs"}},
		{runCompare, []string{"--at", time.Now().AddDate(0, 0, -1).Format("2006-01-02")}, []string{"cost_usd", "unclear", "too few"}},
	} {
		var out, errOut bytes.Buffer
		cl := &client{out: &out, err: &errOut, ctx: context.Background()}
		if code := cl.finish(c.run(cl, append(c.args, "--data-dir", dir))); code != 0 {
			t.Errorf("%v: exit %d, %s", c.args, code, errOut.String())
		}
		for _, w := range c.want {
			if !strings.Contains(out.String(), w) {
				t.Errorf("%v: no %q in\n%s", c.args, w, out.String())
			}
		}
	}
}

func TestMoment(t *testing.T) {
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
	for _, c := range []struct {
		in   string
		end  bool
		want time.Time
	}{
		{"2026-12-01", false, day},
		{"2026-12-01", true, day.AddDate(0, 0, 1)},
		{"2026-12-01 14:30", true, day.Add(14*time.Hour + 30*time.Minute)},
		{"2026-12-01T14:30:05", false, day.Add(14*time.Hour + 30*time.Minute + 5*time.Second)},
		{"2026-12-01T14:30:00Z", false, time.Date(2026, 12, 1, 14, 30, 0, 0, time.UTC)},
	} {
		if got, err := moment(c.in, c.end); err != nil || got != c.want.UnixMilli() {
			t.Errorf("moment(%q, %v) = %d, %v", c.in, c.end, got, err)
		}
	}
}

func TestReadToken(t *testing.T) {
	if got, err := readToken(strings.NewReader("abc\nrest")); err != nil || got != "abc" {
		t.Errorf("got %q, %v", got, err)
	}
	// A cut-off line would be another token than the shell uses.
	for _, in := range []string{"", "\n", "abc", strings.Repeat("x", 5000) + "\n"} {
		if got, err := readToken(strings.NewReader(in)); err == nil {
			t.Errorf("%.10q: got %q", in, got)
		}
	}
}

func TestConnectionFile(t *testing.T) {
	dir := t.TempDir()
	c := connection{Port: 1, Token: "t", PID: 42}
	if err := c.write(dir); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(connectionPath(dir)); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", info.Mode(), err)
	}
	connection{PID: 41}.remove(dir)
	if got, err := readConnection(dir); err != nil || got != c {
		t.Errorf("an older process removed the file: %+v, %v", got, err)
	}
	c.remove(dir)
	if _, err := readConnection(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("still there: %v", err)
	}
}
