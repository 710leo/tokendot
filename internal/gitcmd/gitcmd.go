// Package gitcmd runs git for the packages that read the user's repositories.
package gitcmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// timeout bounds one git command. Archiving a large repository takes the
// longest.
const timeout = 2 * time.Minute

// Run runs git in dir and returns its standard output. The user's hooks,
// signing and external diff tools never run: the output is parsed, and a
// signing prompt would hang. env is added to the environment, and stdin may be
// nil.
func Run(ctx context.Context, dir string, env []string, stdin []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	pre := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "commit.gpgsign=false", "-c", "core.quotepath=off",
		"-c", "core.fsmonitor=false", "-c", "diff.noprefix=false", "-c", "diff.mnemonicPrefix=false", "-c", "color.ui=false"}
	cmd := exec.CommandContext(ctx, "git", append(pre, args...)...)
	cmd.Dir = dir
	cmd.Env = append(CleanEnv(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	cmd.Env = append(cmd.Env, env...)
	cmd.WaitDelay = 2 * time.Second
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		msg := []rune(strings.TrimSpace(errOut.String()))
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, string(msg[max(len(msg)-300, 0):]))
	}
	return out.Bytes(), nil
}

// CleanEnv is the environment without the variables that point git at a
// repository: TokenDot may have been started from inside one.
func CleanEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return env
}
