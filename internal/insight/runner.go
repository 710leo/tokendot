package insight

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

// CLIRunner runs the user's own claude and codex command lines. It is safe
// for concurrent use.
//
// On macOS and Linux a command line runs through the user's login shell, the
// way the user runs it in a terminal: an app started from the desktop gets
// neither the terminal's PATH nor the aliases, functions and proxy settings
// of the shell's start-up files, and a command line may need all of them (a
// claude that is a shell function exporting a proxy, for example). When the
// shell cannot run it, the binary is executed directly from the login PATH.
type CLIRunner struct {
	log *slog.Logger

	// shell is the login shell to run command lines through; empty means
	// direct execution.
	shell string

	pathOnce sync.Once
	path     string // the search path for direct execution, set by searchPath

	mu    sync.Mutex
	avail map[string]resolved
}

// resolved is how an agent's command line was found.
type resolved struct {
	at       time.Time
	cli      AgentCLI
	viaShell bool
}

// availTTL bounds how long a lookup result is reused. Status is polled, and
// starting a login shell and running --version each time is slow; a minute
// is short enough that a freshly installed command line shows up without a
// restart.
const availTTL = time.Minute

// posixShells are the shells whose -c accepts positional parameters as
// "$@". Others, such as fish, use direct execution.
var posixShells = map[string]bool{"sh": true, "bash": true, "zsh": true, "ksh": true, "mksh": true, "dash": true}

// NewCLIRunner returns a runner that uses the login shell named by $SHELL.
func NewCLIRunner(logger *slog.Logger) *CLIRunner {
	if logger == nil {
		logger = slog.Default()
	}
	r := &CLIRunner{log: logger, avail: map[string]resolved{}}
	if sh := os.Getenv("SHELL"); runtime.GOOS != "windows" && posixShells[filepath.Base(sh)] {
		r.shell = sh
	}
	return r
}

// searchPath returns the directories to look in for direct execution. On
// Unix the login shell is asked once; its answer comes first and the process
// PATH fills in the rest.
func (r *CLIRunner) searchPath() string {
	r.pathOnce.Do(func() {
		if r.path != "" {
			return // set by a test
		}
		r.path = os.Getenv("PATH")
		if runtime.GOOS != "windows" {
			r.path = mergePaths(loginShellPath(), r.path)
		}
	})
	return r.path
}

func loginShellPath() string {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Stdin is the null device, so an interactive shell without a terminal
	// cannot wait for input; stderr is dropped. Startup files may print, so
	// only the last line counts.
	cmd := exec.CommandContext(ctx, shell, "-ilc", `printf %s "$PATH"`)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return lastLine(out)
}

// lastLine is the last non-empty line of a command's output, which is where
// the answer is when start-up files print something first.
func lastLine(out []byte) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func mergePaths(first, second string) string {
	seen := map[string]bool{}
	var out []string
	for _, p := range []string{first, second} {
		for _, d := range filepath.SplitList(p) {
			if d != "" && !seen[d] {
				seen[d] = true
				out = append(out, d)
			}
		}
	}
	return strings.Join(out, string(os.PathListSeparator))
}

// lookup finds a command on the search path.
func (r *CLIRunner) lookup(name string) (string, bool) {
	if runtime.GOOS == "windows" {
		p, err := exec.LookPath(name)
		return p, err == nil
	}
	for _, d := range filepath.SplitList(r.searchPath()) {
		p := filepath.Join(d, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
			return p, true
		}
	}
	return "", false
}

// env is the process environment with PATH set to the search path, so that
// a command line that is a script finds its interpreter. The login shell
// sets its own PATH on top.
func (r *CLIRunner) env() []string {
	if runtime.GOOS == "windows" {
		return os.Environ()
	}
	env := []string{"PATH=" + r.searchPath()}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "PATH=") {
			env = append(env, kv)
		}
	}
	return env
}

// command returns the command that runs name with args. Through the shell,
// the arguments are positional parameters and never part of the script, and
// job control is turned off so that the command line stays in the shell's
// process group, which a timeout kills as a whole.
func (r *CLIRunner) command(ctx context.Context, res resolved, name string, args ...string) *exec.Cmd {
	var cmd *exec.Cmd
	if res.viaShell {
		cmd = exec.CommandContext(ctx, r.shell, append([]string{"-ilc", "set +m; " + name + ` "$@"`, name}, args...)...)
	} else {
		cmd = exec.CommandContext(ctx, res.cli.Path, args...)
	}
	cmd.Env = r.env()
	cmd.WaitDelay = 5 * time.Second
	killGroup(cmd)
	return cmd
}

// Available reports whether an agent's command line can be run.
func (r *CLIRunner) Available(ctx context.Context, agent string) AgentCLI {
	return r.resolve(ctx, agent).cli
}

// resolve finds an agent's command line: through the login shell first,
// then on the login PATH. The shell counts only if it both knows the command
// and can run it, which rules out, say, a wrapper function whose binary is
// gone.
func (r *CLIRunner) resolve(ctx context.Context, agent string) resolved {
	r.mu.Lock()
	if e, ok := r.avail[agent]; ok && time.Since(e.at) < availTTL {
		r.mu.Unlock()
		return e
	}
	r.mu.Unlock()

	name := commandName(agent)
	res := resolved{cli: AgentCLI{Agent: agent}}
	if r.shell != "" {
		res = r.resolveInShell(ctx, agent, name)
	}
	if !res.cli.Found {
		if p, ok := r.lookup(name); ok {
			res.cli.Found, res.cli.Path = true, p
			cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			if out, err := r.command(cctx, res, name, "--version").Output(); err == nil {
				res.cli.Version = lastLine(out)
			}
			cancel()
		}
	}
	// A lookup cut short by the caller says nothing about the command line.
	if ctx.Err() == nil {
		res.at = time.Now()
		r.mu.Lock()
		r.avail[agent] = res
		r.mu.Unlock()
	}
	return res
}

// versionMark separates the two answers of the one shell start-up that
// resolve spends: where the command is, and its version.
const versionMark = "--tokendot-version--"

func (r *CLIRunner) resolveInShell(ctx context.Context, agent, name string) resolved {
	res := resolved{cli: AgentCLI{Agent: agent}}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	script := "set +m; command -v " + name + " && printf '\\n%s\\n' " + versionMark + " && " + name + " --version"
	cmd := exec.CommandContext(cctx, r.shell, "-ilc", script)
	cmd.Env = r.env()
	cmd.WaitDelay = time.Second
	killGroup(cmd)
	out, err := cmd.Output()
	where, version, ok := strings.Cut(string(out), versionMark)
	if err != nil || !ok || lastLine([]byte(where)) == "" {
		return res
	}
	res.viaShell, res.cli.Found = true, true
	res.cli.Version = lastLine([]byte(version))
	// A function or an alias prints its name; then show the binary it most
	// likely wraps, if there is one on the PATH.
	res.cli.Path = lastLine([]byte(where))
	if !filepath.IsAbs(res.cli.Path) {
		if p, ok := r.lookup(name); ok {
			res.cli.Path = p
		}
	}
	return res
}

// Run makes one call. It runs in a new empty directory so the command line
// picks up no project context, with the prompt on stdin.
func (r *CLIRunner) Run(ctx context.Context, agent string, opts CallOpts, prompt string, schema []byte, timeout time.Duration) (json.RawMessage, CallUsage, error) {
	mdl := opts.Model
	name := commandName(agent)
	res := r.resolve(ctx, agent)
	if !res.cli.Found {
		return nil, CallUsage{}, fmt.Errorf("insight: %s command line not found", name)
	}
	dir, err := os.MkdirTemp("", "tokendot-insight-")
	if err != nil {
		return nil, CallUsage{}, err
	}
	defer os.RemoveAll(dir)
	// The schema file sits next to the working directory, not in it, so the
	// working directory stays empty.
	work := filepath.Join(dir, "work")
	if err := os.Mkdir(work, 0o700); err != nil {
		return nil, CallUsage{}, err
	}

	var args []string
	switch agent {
	case model.AgentCodex:
		schemaFile := filepath.Join(dir, "schema.json")
		if err := os.WriteFile(schemaFile, schema, 0o600); err != nil {
			return nil, CallUsage{}, err
		}
		args = []string{"exec", "--json", "--ephemeral", "--sandbox", "read-only", "--skip-git-repo-check", "--output-schema", schemaFile}
		if mdl != "" {
			args = append(args, "-m", mdl)
		}
		if opts.Effort != "" {
			args = append(args, "-c", `model_reasoning_effort="`+opts.Effort+`"`)
		}
		args = append(args, "-")
	default:
		args = []string{"-p", "--output-format", "json", "--no-session-persistence", "--tools", "", "--json-schema", string(schema)}
		if mdl != "" {
			args = append(args, "--model", mdl)
		}
		if opts.Effort != "" {
			args = append(args, "--effort", opts.Effort)
		}
		// Even without session persistence, claude creates an empty project
		// directory (with an empty memory/ inside) named after the working
		// directory. One would pile up per call, so it is removed afterwards,
		// but only while nothing in it is a file.
		if p := claudeProjectDir(work); p != "" {
			defer removeEmptyTree(p)
		}
	}

	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := r.command(cctx, res, name, args...)
	cmd.Dir = work
	cmd.Stdin = strings.NewReader(prompt)
	var stdout bytes.Buffer
	stderr := &tailBuffer{max: 2048}
	cmd.Stdout, cmd.Stderr = &stdout, stderr
	runErr := cmd.Run()

	raw, usage, parseErr := parseOutput(agent, stdout.Bytes())
	if usage.Model == "" {
		usage.Model = mdl
	}
	if usage.Model == "" && agent == model.AgentCodex {
		// Codex does not name the model in its output; its configured
		// default is the best guess for pricing the call.
		usage.Model = codexDefaultModel()
	}
	switch {
	case ctx.Err() != nil:
		return nil, usage, ctx.Err()
	case errors.Is(cctx.Err(), context.DeadlineExceeded):
		return nil, usage, fmt.Errorf("insight: %s timed out after %s", name, timeout)
	case runErr != nil:
		detail := strings.TrimSpace(stderr.String())
		if parseErr != nil {
			detail = cmp.Or(detail, parseErr.Error())
		}
		return nil, usage, fmt.Errorf("insight: %s failed: %v: %s", name, runErr, truncate(detail, 300))
	case parseErr != nil:
		return nil, usage, parseErr
	}
	return raw, usage, nil
}

// Top-level keys of Codex's config.toml that TokenDot reads.
const (
	codexModelKey  = "model"
	codexEffortKey = "model_reasoning_effort"
)

// codexConfigLine is a top-level `key = "value"` line of Codex's config.toml.
var codexConfigLine = regexp.MustCompile(`^([A-Za-z0-9_]+)\s*=\s*["']([^"']+)["']`)

// codexDefaultModel is Codex's default model, "" when it is not set.
func codexDefaultModel() string { return codexConfig(codexModelKey) }

// codexConfig reads a top-level string from <CODEX_HOME>/config.toml with a
// line scan: only keys before the first [table] are top-level. It returns ""
// when the file or the key is not there.
func codexConfig(key string) string {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		home = filepath.Join(h, ".codex")
	}
	b, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			return ""
		}
		if m := codexConfigLine.FindStringSubmatch(line); m != nil && m[1] == key {
			return m[2]
		}
	}
	return ""
}

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// claudeProjectDir is where claude keeps the data of a working directory:
// <config dir>/projects/<real path with every other character replaced by ->.
func claudeProjectDir(work string) string {
	real, err := filepath.EvalSymlinks(work)
	if err != nil {
		return ""
	}
	root := os.Getenv("CLAUDE_CONFIG_DIR")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		root = filepath.Join(home, ".claude")
	}
	return filepath.Join(root, "projects", nonAlnum.ReplaceAllString(real, "-"))
}

// removeEmptyTree removes dir if it holds nothing but empty directories.
func removeEmptyTree(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			removeEmptyTree(filepath.Join(dir, e.Name()))
		}
	}
	_ = os.Remove(dir) // fails, as intended, when something is left
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	max int
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return string(t.buf) }

func parseOutput(agent string, out []byte) (json.RawMessage, CallUsage, error) {
	if agent == model.AgentCodex {
		return parseCodexOutput(out)
	}
	return parseClaudeOutput(out)
}

// claudeResult is the JSON object `claude -p --output-format json` prints.
type claudeResult struct {
	Type             string          `json:"type"`
	Subtype          string          `json:"subtype"`
	IsError          bool            `json:"is_error"`
	Result           string          `json:"result"`
	StructuredOutput json.RawMessage `json:"structured_output"`
	TotalCostUSD     *float64        `json:"total_cost_usd"`
	Usage            struct {
		InputTokens              int64 `json:"input_tokens"`
		OutputTokens             int64 `json:"output_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	} `json:"usage"`
	ModelUsage map[string]struct {
		InputTokens              int64   `json:"inputTokens"`
		OutputTokens             int64   `json:"outputTokens"`
		CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
		CacheCreationInputTokens int64   `json:"cacheCreationInputTokens"`
		CostUSD                  float64 `json:"costUSD"`
	} `json:"modelUsage"`
}

// usage is what the call consumed, over all the models it used.
func (res *claudeResult) usage() CallUsage {
	var u CallUsage
	if len(res.ModelUsage) > 0 {
		var cost, best float64
		for m, mu := range res.ModelUsage {
			u.InputTokens += mu.InputTokens
			u.OutputTokens += mu.OutputTokens
			u.CacheReadTokens += mu.CacheReadInputTokens
			u.CacheWriteTokens += mu.CacheCreationInputTokens
			cost += mu.CostUSD
			// The call is recorded under the model that cost the most.
			if u.Model == "" || mu.CostUSD > best || (mu.CostUSD == best && m < u.Model) {
				u.Model, best = m, mu.CostUSD
			}
		}
		u.CostUSD = &cost
	} else {
		u.InputTokens, u.OutputTokens = res.Usage.InputTokens, res.Usage.OutputTokens
		u.CacheReadTokens, u.CacheWriteTokens = res.Usage.CacheReadInputTokens, res.Usage.CacheCreationInputTokens
	}
	if res.TotalCostUSD != nil {
		c := *res.TotalCostUSD
		u.CostUSD = &c
	}
	return u
}

// parseClaudeOutput reads the result object. claude prints it as one line,
// but a login shell's start-up files may have printed before it, so the last
// JSON object starting a line with "type":"result" is taken. Decoding from
// the line start also accepts an object that spans lines.
func parseClaudeOutput(out []byte) (json.RawMessage, CallUsage, error) {
	var res claudeResult
	found := false
	for end := len(out); end > 0 && !found; {
		start := bytes.LastIndexByte(out[:end-1], '\n') + 1
		if line := bytes.TrimSpace(out[start:end]); len(line) > 0 && line[0] == '{' {
			res = claudeResult{}
			found = json.NewDecoder(bytes.NewReader(out[start:])).Decode(&res) == nil && res.Type == "result"
		}
		end = start
	}
	if !found {
		return nil, CallUsage{}, errors.New("insight: claude printed no result object")
	}

	u := res.usage()
	if res.IsError {
		return nil, u, fmt.Errorf("insight: claude reported an error (%s): %s", res.Subtype, truncate(res.Result, 200))
	}
	so := bytes.TrimSpace(res.StructuredOutput)
	if len(so) == 0 || so[0] != '{' {
		return nil, u, errors.New("insight: claude returned no structured output")
	}
	return json.RawMessage(so), u, nil
}

// codexEvent is one line of `codex exec --json`.
type codexEvent struct {
	Type string `json:"type"`
	Item *struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"item"`
	Usage *struct {
		InputTokens       int64 `json:"input_tokens"`
		CachedInputTokens int64 `json:"cached_input_tokens"`
		OutputTokens      int64 `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	Message string `json:"message"`
}

// parseCodexOutput reads the event stream: the answer is the text of the last
// completed agent_message, the usage is on turn.completed. Lines that are not
// JSON are skipped.
func parseCodexOutput(out []byte) (json.RawMessage, CallUsage, error) {
	var u CallUsage
	var last, failure string
	for _, line := range bytes.Split(out, []byte("\n")) {
		var ev codexEvent
		if json.Unmarshal(bytes.TrimSpace(line), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "item.completed":
			if ev.Item != nil && ev.Item.Type == "agent_message" {
				last = ev.Item.Text
			}
		case "turn.completed":
			if ev.Usage != nil {
				// Codex counts cache reads inside input_tokens; the request
				// rows keep the four kinds apart.
				u.InputTokens += max(0, ev.Usage.InputTokens-ev.Usage.CachedInputTokens)
				u.CacheReadTokens += ev.Usage.CachedInputTokens
				u.OutputTokens += ev.Usage.OutputTokens
			}
		case "turn.failed":
			if ev.Error != nil {
				failure = ev.Error.Message
			}
		case "error":
			failure = cmp.Or(ev.Message, failure)
		}
	}
	if last == "" {
		msg := "insight: codex returned no final message"
		if failure != "" {
			msg += ": " + truncate(failure, 200)
		}
		return nil, u, errors.New(msg)
	}
	text := bytes.TrimSpace([]byte(last))
	if len(text) == 0 || text[0] != '{' || !json.Valid(text) {
		return nil, u, errors.New("insight: codex's final message is not a JSON object")
	}
	return json.RawMessage(text), u, nil
}
