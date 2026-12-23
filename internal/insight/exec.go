package insight

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Command returns the command that runs an agent's command line with args,
// found the way Run finds it. The caller sets the directory and the streams.
// Cancelling ctx kills the command together with whatever it started.
func (r *CLIRunner) Command(ctx context.Context, agent string, args ...string) (*exec.Cmd, error) {
	res := r.resolve(ctx, agent)
	if !res.cli.Found {
		return nil, fmt.Errorf("the %s command line was not found", commandName(agent))
	}
	return r.command(ctx, res, commandName(agent), args...), nil
}

// ScriptCommand returns the command that runs a shell script file with the
// PATH of the user's login shell, so that it finds the tools the user's
// terminal finds. On Windows the script needs a bash on the PATH.
func (r *CLIRunner) ScriptCommand(ctx context.Context, file string) (*exec.Cmd, error) {
	shell := "/bin/sh"
	for _, name := range []string{"bash", "sh"} {
		if p, ok := r.lookup(name); ok {
			shell = p
			break
		}
	}
	if runtime.GOOS == "windows" {
		p, ok := r.lookup("bash")
		if !ok {
			return nil, fmt.Errorf("bash was not found")
		}
		shell = p
	}
	var cmd *exec.Cmd
	if r.shell != "" {
		// Through the login shell first, for what its start-up files export
		// besides the PATH.
		cmd = exec.CommandContext(ctx, r.shell, "-ilc", `set +m; exec "$@"`, filepath.Base(r.shell), shell, file)
	} else {
		cmd = exec.CommandContext(ctx, shell, file)
	}
	cmd.Env = r.env()
	killGroup(cmd)
	return cmd, nil
}

// SearchPath is the PATH a new terminal of the user has. The login shell is
// asked for it once.
func (r *CLIRunner) SearchPath() string { return r.searchPath() }

// CommandName is the name of the command line that runs an agent: "claude" or
// "codex".
func CommandName(agent string) string { return commandName(agent) }

// Efforts are the reasoning efforts an agent's command line accepts.
func Efforts(agent string) []string { return efforts[agent] }

// CodexDefaultModel is the model Codex uses when none is named, "" when its
// configuration does not say.
func CodexDefaultModel() string { return codexDefaultModel() }

// ClaudeResult is the last line of `claude -p --output-format stream-json`.
type ClaudeResult struct {
	Subtype string // success, error_max_budget_usd, ...
	IsError bool
	Text    string
	Usage   CallUsage
}

// ParseClaudeResult reads a line of stream-json output; ok is false when it is
// not the result line.
func ParseClaudeResult(line []byte) (r ClaudeResult, ok bool) {
	var res claudeResult
	if json.Unmarshal(line, &res) != nil || res.Type != "result" {
		return r, false
	}
	return ClaudeResult{Subtype: res.Subtype, IsError: res.IsError, Text: strings.TrimSpace(res.Result), Usage: res.usage()}, true
}

// UsedModels is, per agent, the models of its own requests since a time, most
// requests first.
func UsedModels(ctx context.Context, db *sql.DB, since time.Time) (map[string][]string, error) {
	return usedModels(ctx, querier{db}, since)
}

// LanguageName names one of Languages for a model; an unknown one is English.
func LanguageName(language string) string {
	if n, ok := languageNames[language]; ok {
		return n
	}
	return languageNames["en"]
}
