//go:build windows

package insight

import "os/exec"

// killGroup keeps the default: cancellation kills the process itself.
// WaitDelay in Run bounds the wait for any child holding the pipes.
func killGroup(*exec.Cmd) {}
