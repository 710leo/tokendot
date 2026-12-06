package insight

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

// Sample outputs in the shapes the claude and codex command lines print,
// written by hand.
const claudeOK = `{"type":"result","subtype":"success","is_error":false,"duration_ms":10352,"num_turns":3,"result":"",
"session_id":"x","total_cost_usd":0.0057,
"usage":{"input_tokens":4,"cache_creation_input_tokens":22030,"cache_read_input_tokens":16639,"output_tokens":2211},
"modelUsage":{"claude-haiku-5-5":{"inputTokens":4,"outputTokens":2000,"cacheReadInputTokens":16639,"cacheCreationInputTokens":22030,"costUSD":0.005},
 "claude-tiny":{"inputTokens":1,"outputTokens":211,"cacheReadInputTokens":0,"cacheCreationInputTokens":0,"costUSD":0.0007}},
"structured_output":{"task":"t","outcome":"first_try"}}`

const codexOK = `{"type":"thread.started","thread_id":"abc"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"i0","type":"reasoning","text":"thinking"}}
{"type":"item.completed","item":{"id":"i1","type":"agent_message","text":"draft"}}
{"type":"item.completed","item":{"id":"i2","type":"agent_message","text":"{\"task\":\"t\",\"outcome\":\"rework\"}"}}
{"type":"turn.completed","usage":{"input_tokens":25744,"cached_input_tokens":20000,"output_tokens":1000,"reasoning_output_tokens":644}}
`

func TestParseClaudeOutput(t *testing.T) {
	raw, u, err := parseClaudeOutput([]byte(claudeOK))
	if err != nil || string(raw) != `{"task":"t","outcome":"first_try"}` {
		t.Fatalf("raw %s err %v", raw, err)
	}
	if u.Model != "claude-haiku-5-5" || u.InputTokens != 5 || u.OutputTokens != 2211 || u.CacheReadTokens != 16639 ||
		u.CacheWriteTokens != 22030 || u.CostUSD == nil || *u.CostUSD != 0.0057 {
		t.Fatalf("usage %+v", u)
	}

	// Noise around the object, and only the top-level usage.
	noisy := "warning: something\n" + `{"type":"result","is_error":false,"usage":{"input_tokens":7,"output_tokens":3},"structured_output":{"a":1}}` + "\n"
	raw, u, err = parseClaudeOutput([]byte(noisy))
	if err != nil || string(raw) != `{"a":1}` || u.InputTokens != 7 || u.OutputTokens != 3 || u.CostUSD != nil {
		t.Fatalf("noisy: %s %+v %v", raw, u, err)
	}

	for name, out := range map[string]string{
		"garbage":          "Segmentation fault",
		"empty":            "",
		"not a result":     `{"type":"system"}`,
		"error result":     `{"type":"result","subtype":"error_max_turns","is_error":true,"result":"stopped","total_cost_usd":0.01}`,
		"no structured":    `{"type":"result","is_error":false,"result":"plain text"}`,
		"structured array": `{"type":"result","is_error":false,"structured_output":[1]}`,
	} {
		_, u, err := parseClaudeOutput([]byte(out))
		if err == nil {
			t.Errorf("%s: no error", name)
		}
		if name == "error result" && (u.CostUSD == nil || *u.CostUSD != 0.01) {
			t.Errorf("error result lost its cost: %+v", u)
		}
	}
}

func TestParseCodexOutput(t *testing.T) {
	raw, u, err := parseCodexOutput([]byte(codexOK))
	if err != nil || string(raw) != `{"task":"t","outcome":"rework"}` {
		t.Fatalf("raw %s err %v", raw, err)
	}
	if u.InputTokens != 5744 || u.CacheReadTokens != 20000 || u.OutputTokens != 1000 || u.CostUSD != nil || u.Model != "" {
		t.Fatalf("usage %+v", u)
	}

	withNoise := "Reading prompt from stdin...\n" + codexOK + "not json at all\n"
	if _, _, err := parseCodexOutput([]byte(withNoise)); err != nil {
		t.Fatalf("noise: %v", err)
	}

	noFinal := `{"type":"thread.started","thread_id":"abc"}
{"type":"turn.started"}
{"type":"error","message":"stream disconnected"}
{"type":"turn.failed","error":{"message":"usage limit reached"}}
`
	_, _, err = parseCodexOutput([]byte(noFinal))
	if err == nil || !strings.Contains(err.Error(), "usage limit reached") {
		t.Fatalf("no final message: %v", err)
	}
	notJSON := `{"type":"item.completed","item":{"type":"agent_message","text":"Here you go: {}"}}` + "\n" +
		`{"type":"turn.completed","usage":{"input_tokens":10,"cached_input_tokens":0,"output_tokens":2}}`
	_, u, err = parseCodexOutput([]byte(notJSON))
	if err == nil || u.InputTokens != 10 {
		t.Fatalf("final not JSON: %v %+v", err, u)
	}
	if _, _, err := parseCodexOutput([]byte("garbage\n")); err == nil {
		t.Fatal("garbage accepted")
	}
}

// isolatedRunner is a runner that can reach neither the user's login shell
// nor the real command lines: tests must never make a real call.
func isolatedRunner(t *testing.T) *CLIRunner {
	r := NewCLIRunner(nil)
	r.shell = ""
	r.path = t.TempDir()
	return r
}

// fakeShellScript stands in for a login shell. It prints start-up noise to
// stdout, defines each agent as a shell function that sets a proxy variable
// (as on the machine this was developed on), and runs the script with the
// remaining arguments as positional parameters. It finds commands only in
// $FAKE_BIN.
const fakeShellScript = `#!/bin/sh
[ "$1" = "-ilc" ] || exit 99
script=$2; shift 2
echo "Welcome to the fake shell"
echo '{"type":"noise"}'
PATH="$FAKE_BIN:/bin:/usr/bin"; export PATH
exec /bin/sh -c "claude() { FAKE_PROXY=on command claude \"\$@\"; }; codex() { FAKE_PROXY=on command codex \"\$@\"; }; $script" "$@"
`

// fakeCLI installs a shell script under the agent's command name and returns
// a runner that finds it, directly or, with viaShell, only through a fake
// login shell, and the directory where the script leaves what it saw.
func fakeCLI(t *testing.T, agent, body string, viaShell bool) (*CLIRunner, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts")
	}
	bin, out := t.TempDir(), t.TempDir()
	script := "#!/bin/sh\n" +
		`if [ "$1" = "--version" ]; then echo "9.9.9 (fake)"; exit 0; fi` + "\n" +
		`printf '%s\n' "$@" > "$FAKE_OUT/args"; printf '%s' "$FAKE_PROXY" > "$FAKE_OUT/proxy"` + "\n" +
		`pwd -P > "$FAKE_OUT/pwd"; ls -A > "$FAKE_OUT/ls"; cat > "$FAKE_OUT/stdin"` + "\n" + body
	if err := os.WriteFile(filepath.Join(bin, commandName(agent)), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_OUT", out)
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	r := isolatedRunner(t)
	if viaShell {
		shellDir := t.TempDir()
		r.shell = filepath.Join(shellDir, "sh")
		if err := os.WriteFile(r.shell, []byte(fakeShellScript), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("FAKE_BIN", bin)
	} else {
		r.path = bin + string(os.PathListSeparator) + "/bin:/usr/bin"
		t.Setenv("FAKE_BIN", t.TempDir())
	}
	return r, out
}

func readFile(t *testing.T, path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// waitExited fails the test unless process pid ends within a few seconds:
// a killed process takes a moment to end. See exited for why it need not be
// reaped as well.
func waitExited(t *testing.T, name string, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		done, err := exited(pid)
		if err != nil {
			t.Fatalf("%s %d: %v", name, pid, err)
		}
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s %d still running", name, pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// modes runs a test with direct execution and through the fake login shell.
func modes(t *testing.T, f func(t *testing.T, viaShell bool)) {
	t.Run("direct", func(t *testing.T) { f(t, false) })
	t.Run("shell", func(t *testing.T) { f(t, true) })
}

func TestCLIRunnerClaude(t *testing.T) {
	modes(t, func(t *testing.T, viaShell bool) {
		// The script also creates the empty project directory real claude
		// leaves behind, which the runner must remove.
		body := `proj="$CLAUDE_CONFIG_DIR/projects/$(pwd -P | sed 's/[^A-Za-z0-9]/-/g')"; mkdir -p "$proj/memory"; echo "$proj" > "$FAKE_OUT/proj"` + "\n" +
			"cat <<'EOF'\n" + claudeOK + "\nEOF\n"
		r, out := fakeCLI(t, model.AgentClaudeCode, body, viaShell)
		cli := r.Available(context.Background(), model.AgentClaudeCode)
		if !cli.Found || cli.Version != "9.9.9 (fake)" {
			t.Fatalf("available %+v", cli)
		}
		if !viaShell && !strings.HasSuffix(cli.Path, "/claude") {
			t.Fatalf("path %q", cli.Path)
		}
		if c := r.Available(context.Background(), model.AgentCodex); c.Found {
			t.Fatalf("codex found: %+v", c)
		}
		// An argument with shell syntax in it must arrive unchanged.
		raw, u, err := r.Run(context.Background(), model.AgentClaudeCode, CallOpts{Model: "haiku", Effort: "high"}, "the prompt", []byte(`{"type":"object","x":"$(touch pwned); '\"`+"`"+`"}`), 10*time.Second)
		if err != nil || string(raw) != `{"task":"t","outcome":"first_try"}` || u.Model != "claude-haiku-5-5" {
			t.Fatalf("run: %s %+v %v", raw, u, err)
		}
		wantArgs := "-p\n--output-format\njson\n--no-session-persistence\n--tools\n\n--json-schema\n{\"type\":\"object\",\"x\":\"$(touch pwned); '\\\"`\"}\n--model\nhaiku\n--effort\nhigh\n"
		if got := readFile(t, out+"/args"); got != wantArgs {
			t.Fatalf("args %q\nwant %q", got, wantArgs)
		}
		if readFile(t, out+"/stdin") != "the prompt" || readFile(t, out+"/ls") != "" {
			t.Fatal("stdin or working directory")
		}
		// Through the shell the user's function wraps the command line.
		if got := readFile(t, out+"/proxy"); (got == "on") != viaShell {
			t.Fatalf("proxy variable %q", got)
		}
		wd := strings.TrimSpace(readFile(t, out+"/pwd"))
		if _, err := os.Stat(wd); !os.IsNotExist(err) {
			t.Fatalf("temp directory %s left behind", wd)
		}
		if _, err := os.Stat(strings.TrimSpace(readFile(t, out+"/proj"))); !os.IsNotExist(err) {
			t.Fatal("empty claude project directory left behind")
		}

		// Without a model the flag is absent.
		r.Run(context.Background(), model.AgentClaudeCode, CallOpts{}, "p", []byte(`{}`), 10*time.Second)
		if a := readFile(t, out+"/args"); strings.Contains(a, "--model") || strings.Contains(a, "--effort") {
			t.Fatal("--model or --effort passed for the defaults")
		}
	})
}

func TestCLIRunnerCodex(t *testing.T) {
	modes(t, func(t *testing.T, viaShell bool) {
		body := `while [ $# -gt 0 ]; do if [ "$1" = "--output-schema" ]; then cp "$2" "$FAKE_OUT/schema"; fi; shift; done` + "\n" +
			"cat <<'EOF'\n" + codexOK + "EOF\n"
		r, out := fakeCLI(t, model.AgentCodex, body, viaShell)
		raw, u, err := r.Run(context.Background(), model.AgentCodex, CallOpts{Model: "gpt-mini", Effort: "low"}, "codex prompt", reviewSchema, 10*time.Second)
		if err != nil || string(raw) != `{"task":"t","outcome":"rework"}` {
			t.Fatalf("run: %s %v", raw, err)
		}
		// Codex does not name the model in its stream; the requested one is used.
		if u.Model != "gpt-mini" || u.InputTokens != 5744 {
			t.Fatalf("usage %+v", u)
		}
		args := strings.Split(strings.TrimSuffix(readFile(t, out+"/args"), "\n"), "\n")
		want := []string{"exec", "--json", "--ephemeral", "--sandbox", "read-only", "--skip-git-repo-check", "--output-schema", "", "-m", "gpt-mini", "-c", `model_reasoning_effort="low"`, "-"}
		if len(args) != len(want) {
			t.Fatalf("args %q", args)
		}
		for i := range want {
			if want[i] != "" && args[i] != want[i] {
				t.Fatalf("args %q", args)
			}
		}
		if readFile(t, out+"/schema") != string(reviewSchema) || readFile(t, out+"/stdin") != "codex prompt" || readFile(t, out+"/ls") != "" {
			t.Fatal("schema file, stdin or working directory")
		}

		// Without a requested model, the default from config.toml is used.
		home := t.TempDir()
		t.Setenv("CODEX_HOME", home)
		os.WriteFile(filepath.Join(home, "config.toml"), []byte("# settings\nmodel_provider = \"x\"\n  model = \"gpt-5\"  # default\n[profiles.a]\nmodel = \"other\"\n"), 0o600)
		if _, u, _ := r.Run(context.Background(), model.AgentCodex, CallOpts{}, "p", reviewSchema, 10*time.Second); u.Model != "gpt-5" {
			t.Fatalf("default model %q", u.Model)
		}
	})
}

func TestCodexDefaultModel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	if m := codexDefaultModel(); m != "" {
		t.Fatalf("no file: %q", m)
	}
	for content, want := range map[string]string{
		"model = 'gpt-6.2-sol'\n":                        "gpt-6.2-sol",
		"approval = \"never\"\nmodel=\"gpt-5\"\n":        "gpt-5",
		"[profiles.fast]\nmodel = \"gpt-5-mini\"\n":      "", // not top-level
		"models_dir = \"x\"\nmodel_reasoning = \"high\"": "",
		"model = gpt-5\n":                                "", // not a string
	} {
		os.WriteFile(filepath.Join(home, "config.toml"), []byte(content), 0o600)
		if got := codexDefaultModel(); got != want {
			t.Errorf("%q: got %q, want %q", content, got, want)
		}
	}
}

func TestCLIRunnerShellFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts")
	}
	r, out := fakeCLI(t, model.AgentClaudeCode, "cat <<'EOF'\n"+claudeOK+"\nEOF\n", false)
	t.Run("shell does not know the command", func(t *testing.T) {
		r.shell = filepath.Join(t.TempDir(), "sh")
		os.WriteFile(r.shell, []byte(fakeShellScript), 0o755) // FAKE_BIN is empty
		r.avail = map[string]resolved{}
		if _, _, err := r.Run(context.Background(), model.AgentClaudeCode, CallOpts{}, "p", []byte(`{}`), 10*time.Second); err != nil {
			t.Fatal(err)
		}
		if readFile(t, out+"/proxy") != "" {
			t.Fatal("ran through the shell")
		}
	})
	t.Run("shell cannot start", func(t *testing.T) {
		r.shell = "/nonexistent/shell"
		r.avail = map[string]resolved{}
		cli := r.Available(context.Background(), model.AgentClaudeCode)
		if !cli.Found || cli.Version != "9.9.9 (fake)" {
			t.Fatalf("available %+v", cli)
		}
		if _, _, err := r.Run(context.Background(), model.AgentClaudeCode, CallOpts{}, "p", []byte(`{}`), 10*time.Second); err != nil {
			t.Fatal(err)
		}
	})
}

func TestCLIRunnerFailures(t *testing.T) {
	modes(t, func(t *testing.T, viaShell bool) {
		t.Run("non-zero exit", func(t *testing.T) {
			body := "cat <<'EOF'\n" + `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"boom","total_cost_usd":0.02}` + "\nEOF\necho 'auth expired' >&2\nexit 3\n"
			r, _ := fakeCLI(t, model.AgentClaudeCode, body, viaShell)
			_, u, err := r.Run(context.Background(), model.AgentClaudeCode, CallOpts{}, "p", []byte(`{}`), 10*time.Second)
			if err == nil || !strings.Contains(err.Error(), "exit status 3") || !strings.Contains(err.Error(), "auth expired") {
				t.Fatalf("err %v", err)
			}
			if u.CostUSD == nil || *u.CostUSD != 0.02 {
				t.Fatalf("usage of the failed call lost: %+v", u)
			}
		})

		t.Run("garbage output", func(t *testing.T) {
			r, _ := fakeCLI(t, model.AgentClaudeCode, "echo 'hello there'\n", viaShell)
			if _, _, err := r.Run(context.Background(), model.AgentClaudeCode, CallOpts{}, "p", []byte(`{}`), 10*time.Second); err == nil {
				t.Fatal("garbage accepted")
			}
		})

		t.Run("codex without a final message", func(t *testing.T) {
			r, _ := fakeCLI(t, model.AgentCodex, `echo '{"type":"turn.failed","error":{"message":"model refused"}}'`+"\n", viaShell)
			_, _, err := r.Run(context.Background(), model.AgentCodex, CallOpts{}, "p", []byte(`{}`), 10*time.Second)
			if err == nil || !strings.Contains(err.Error(), "model refused") {
				t.Fatalf("err %v", err)
			}
		})

		t.Run("timeout kills the process group", func(t *testing.T) {
			// The child sleep holds stdout open; only killing the group ends it.
			r, out := fakeCLI(t, model.AgentClaudeCode, "echo $$ > \"$FAKE_OUT/pid\"\nsleep 30 &\necho $! > \"$FAKE_OUT/child\"\nwait\n", viaShell)
			start := time.Now()
			_, _, err := r.Run(context.Background(), model.AgentClaudeCode, CallOpts{}, "p", []byte(`{}`), 500*time.Millisecond)
			if err == nil || !strings.Contains(err.Error(), "timed out") {
				t.Fatalf("err %v", err)
			}
			if d := time.Since(start); d > 4*time.Second {
				t.Fatalf("took %s", d)
			}
			for _, f := range []string{"pid", "child"} {
				pid, err := strconv.Atoi(strings.TrimSpace(readFile(t, out+"/"+f)))
				if err != nil {
					t.Fatal(err)
				}
				waitExited(t, f, pid)
			}
		})

		t.Run("cancelled", func(t *testing.T) {
			r, _ := fakeCLI(t, model.AgentClaudeCode, "sleep 30\n", viaShell)
			r.Available(context.Background(), model.AgentClaudeCode)
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(300*time.Millisecond, cancel)
			_, _, err := r.Run(ctx, model.AgentClaudeCode, CallOpts{}, "p", []byte(`{}`), 10*time.Second)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err %v", err)
			}
		})
	})

	t.Run("not installed", func(t *testing.T) {
		r := isolatedRunner(t)
		if _, _, err := r.Run(context.Background(), model.AgentCodex, CallOpts{}, "p", nil, time.Second); err == nil {
			t.Fatal("ran a missing command")
		}
	})
}

func TestMergePaths(t *testing.T) {
	sep := string(os.PathListSeparator)
	got := mergePaths("/a"+sep+"/b"+sep, "/b"+sep+"/c")
	if got != "/a"+sep+"/b"+sep+"/c" {
		t.Fatalf("got %q", got)
	}
}
