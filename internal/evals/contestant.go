package evals

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/710leo/tokendot/internal/insight"
	"github.com/710leo/tokendot/internal/model"
)

// ParseContestant reads "claude:<model>[:<effort>]" or "codex:<model>[:<effort>]".
func ParseContestant(s string) (Contestant, error) {
	cli, rest, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok || rest == "" {
		return Contestant{}, fmt.Errorf("%w: contestant %q; write claude:<model>:<effort> or codex:<model>:<effort>", ErrBadRequest, s)
	}
	agent, err := checkedAgent(cli)
	if err != nil {
		return Contestant{}, err
	}
	c := Contestant{Agent: agent, Model: rest}
	if m, effort, ok := strings.Cut(rest, ":"); ok {
		c.Model, c.Effort = m, effort
	}
	return c, checkContestant(c)
}

// modelName is what a model may be called: it goes to a command line.
var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/\[\]-]{0,99}$`)

func checkContestant(c Contestant) error {
	if !slices.Contains(agents, c.Agent) {
		return fmt.Errorf("%w: %q cannot take part; use claude or codex", ErrBadRequest, c.Agent)
	}
	if !modelName.MatchString(c.Model) {
		return fmt.Errorf("%w: model %q", ErrBadRequest, c.Model)
	}
	if c.Effort != "" && !slices.Contains(insight.Efforts(c.Agent), c.Effort) {
		return fmt.Errorf("%w: effort %q; %s accepts %s", ErrBadRequest, c.Effort, insight.CommandName(c.Agent), strings.Join(insight.Efforts(c.Agent), ", "))
	}
	return nil
}

// attempt is what one contestant did with one task.
type attempt struct {
	fail      string // a Fail* constant, "" when it finished
	message   string // what the command line said when it failed
	duration  time.Duration
	ttft      *int64
	toolCalls int
	usage     insight.CallUsage
}

// hidden are the folders a contestant must not read: the original repository
// and the agents' own records of the session, all of which hold the answer.
func (e *Engine) hidden(repo string) []string {
	list := []string{repo, e.data}
	if home, err := os.UserHomeDir(); err == nil {
		claude := cmp.Or(os.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude"))
		codex := cmp.Or(os.Getenv("CODEX_HOME"), filepath.Join(home, ".codex"))
		list = append(list, filepath.Join(claude, "projects"), filepath.Join(claude, "file-history"),
			filepath.Join(codex, "sessions"), filepath.Join(codex, "archived_sessions"))
	}
	var out []string
	for _, p := range list {
		if p == "" {
			continue
		}
		if real, err := filepath.EvalSymlinks(p); err == nil {
			p = real
		} else {
			continue // not there, so nothing to hide
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func claudeArgs(c Contestant, w workspace, hidden []string, budget float64) []string {
	rule := func(tool, dir string) string { return tool + "(/" + filepath.ToSlash(dir) + "/**)" }
	deny := []string{"WebSearch", "WebFetch"}
	for _, h := range hidden {
		deny = append(deny, rule("Read", h), rule("Edit", h))
	}
	settings, _ := json.Marshal(map[string]any{
		"permissions": map[string]any{
			// Edit rules cover every tool that writes files.
			"allow": []string{rule("Edit", w.repo), rule("Read", w.repo), rule("Edit", w.cache), rule("Read", w.cache)},
			"deny":  deny,
		},
		"sandbox": map[string]any{
			"enabled":                  true,
			"failIfUnavailable":        true,
			"autoAllowBashIfSandboxed": true,
			"allowUnsandboxedCommands": false,
			"filesystem":               map[string]any{"allowWrite": []string{w.cache}, "denyRead": hidden},
		},
	})
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages", "--no-session-persistence",
		"--permission-mode", "dontAsk", "--model", c.Model, "--settings", string(settings)}
	if c.Effort != "" {
		args = append(args, "--effort", c.Effort)
	}
	if budget > 0 {
		args = append(args, "--max-budget-usd", strconv.FormatFloat(budget, 'f', 2, 64))
	}
	return args
}

// codexProfile names the permission profile that codexArgs defines.
const codexProfile = "tokendot-eval"

func codexArgs(c Contestant, w workspace, hidden []string) []string {
	// The profile leaves network access off, which is its default. Its paths
	// are TOML keys; a JSON string is a valid one.
	entries := []string{`":root"="read"`, `":tmpdir"="write"`}
	for _, p := range []string{w.repo, w.cache} {
		entries = append(entries, tomlString(p)+`="write"`)
	}
	for _, h := range hidden {
		entries = append(entries, tomlString(h)+`="none"`)
	}
	args := []string{"exec", "--json", "--ephemeral", "--skip-git-repo-check", "-C", w.repo, "-m", c.Model,
		"-c", `default_permissions="` + codexProfile + `"`,
		"-c", "permissions." + codexProfile + ".filesystem={" + strings.Join(entries, ",") + "}",
		"-c", `web_search="disabled"`, "-c", `approval_policy="never"`}
	if c.Effort != "" {
		args = append(args, "-c", `model_reasoning_effort="`+c.Effort+`"`)
	}
	return append(args, "-")
}

// attempt has a contestant do a task in a workspace. budget caps the cost of
// a Claude Code run; Codex reports its use only at the end.
func (e *Engine) attempt(ctx context.Context, c Contestant, w workspace, repo, instruction string, timeout time.Duration, budget float64) (attempt, error) {
	hidden := e.hidden(repo)
	args := claudeArgs(c, w, hidden, budget)
	if c.Agent == model.AgentCodex {
		args = codexArgs(c, w, hidden)
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd, err := e.runner.Command(cctx, c.Agent, args...)
	if err != nil {
		return attempt{}, err
	}
	cmd.Dir = w.repo
	cmd.Env = append(cmd.Env, cacheEnv(w.cache)...)
	cmd.Stdin = strings.NewReader(instruction)
	stderr := &tailWriter{max: outputTail}
	cmd.Stderr = stderr
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	read := newStreamReader(c.Agent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		read.all(pr)
	}()
	began := time.Now()
	runErr := cmd.Run()
	a := attempt{duration: time.Since(began)}
	pw.Close()
	<-done

	a.toolCalls, a.usage, a.ttft = len(read.tools), read.usage, read.ttft()
	if a.usage.Model == "" {
		a.usage.Model = c.Model
	}
	a.message = tail(strings.TrimSpace(cmp.Or(read.failure, stderr.String())), 1000)
	switch {
	case ctx.Err() != nil:
		return a, ctx.Err()
	case errors.Is(cctx.Err(), context.DeadlineExceeded):
		a.fail, a.message = FailTimeout, fmt.Sprintf("stopped after %s", timeout)
	case read.budget:
		a.fail = FailBudget
	case (runErr != nil || !read.finished || read.failure != "") && rateLimited.MatchString(read.failure+"\n"+stderr.String()):
		a.fail = FailRateLimit
	case runErr != nil || !read.finished || read.failure != "":
		a.fail = FailCLI
		if a.message == "" && runErr != nil {
			a.message = runErr.Error()
		}
	default:
		a.message = ""
	}
	return a, nil
}

// rateLimited matches what the command lines say when a plan limit or a rate
// limit ended the run.
var rateLimited = regexp.MustCompile(`(?i)\b429\b|rate.?limit|usage limit|session limit|weekly limit|limit reached|hit your .{0,20}limit|quota|overloaded`)

// streamReader follows the JSON lines a command line prints while it works.
type streamReader struct {
	agent    string
	tools    map[string]bool // tool calls by ID
	usage    insight.CallUsage
	finished bool
	budget   bool
	failure  string

	// Time to first token: from when a request could start to its first event.
	sent    time.Time
	waiting bool
	first   []int64
	now     func() time.Time
}

func newStreamReader(agent string) *streamReader {
	return &streamReader{agent: agent, tools: map[string]bool{}, now: time.Now}
}

func (s *streamReader) all(r io.Reader) {
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 && line[0] == '{' {
			if s.agent == model.AgentCodex {
				s.codex(line)
			} else {
				s.claude(line)
			}
		}
		if err != nil {
			// Keep the pipe drained, or the command line would block on it.
			_, _ = io.Copy(io.Discard, r)
			return
		}
	}
}

func (s *streamReader) claude(line []byte) {
	var ev struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
		Parent  string `json:"parent_tool_use_id"`
		Event   struct {
			Type string `json:"type"`
		} `json:"event"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &ev) != nil {
		return
	}
	switch ev.Type {
	case "system":
		if ev.Subtype == "init" {
			s.sent, s.waiting = s.now(), true
		}
	case "user":
		// A tool's result went back: the next request can start. A
		// subagent's results belong to its own requests.
		if ev.Parent == "" {
			s.sent, s.waiting = s.now(), true
		}
	case "stream_event":
		if ev.Parent == "" && s.waiting && ev.Event.Type == "content_block_start" {
			s.first = append(s.first, s.now().Sub(s.sent).Milliseconds())
			s.waiting = false
		}
	case "assistant":
		var blocks []struct {
			Type string `json:"type"`
			ID   string `json:"id"`
		}
		if json.Unmarshal(ev.Message.Content, &blocks) == nil {
			for _, b := range blocks {
				if b.Type == "tool_use" {
					s.tools[b.ID] = true
				}
			}
		}
	case "result":
		r, ok := insight.ParseClaudeResult(line)
		if !ok {
			return
		}
		s.finished, s.usage = true, r.Usage
		s.budget = r.Subtype == "error_max_budget_usd"
		if r.IsError || r.Subtype != "success" {
			s.failure = cmp.Or(r.Text, r.Subtype)
		}
	}
}

func (s *streamReader) codex(line []byte) {
	var ev struct {
		Type string `json:"type"`
		Item struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		} `json:"item"`
		Usage struct {
			InputTokens       int64 `json:"input_tokens"`
			CachedInputTokens int64 `json:"cached_input_tokens"`
			OutputTokens      int64 `json:"output_tokens"`
		} `json:"usage"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(line, &ev) != nil {
		return
	}
	switch ev.Type {
	case "item.completed":
		switch ev.Item.Type {
		case "command_execution", "file_change", "mcp_tool_call", "web_search", "collab_tool_call":
			s.tools[ev.Item.ID] = true
		}
	case "turn.completed":
		s.finished, s.failure = true, ""
		// Codex counts cache reads inside input_tokens.
		s.usage.InputTokens += max(0, ev.Usage.InputTokens-ev.Usage.CachedInputTokens)
		s.usage.CacheReadTokens += ev.Usage.CachedInputTokens
		s.usage.OutputTokens += ev.Usage.OutputTokens
	case "turn.failed":
		s.failure = cmp.Or(ev.Error.Message, "the turn failed")
	case "error":
		// Reconnects are reported as errors too; a completed turn clears it.
		s.failure = cmp.Or(ev.Message, s.failure)
	}
}

func (s *streamReader) ttft() *int64 {
	if len(s.first) == 0 {
		return nil
	}
	m := median(s.first, func(v int64) int64 { return v })
	return &m
}
