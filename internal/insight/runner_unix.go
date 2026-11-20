//go:build !windows

package insight

import (
	"os/exec"
	"syscall"
)

// killGroup makes a timeout or cancellation kill the command line together
// with any process it started, which would otherwise keep running and hold
// the output pipes open.
func killGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
