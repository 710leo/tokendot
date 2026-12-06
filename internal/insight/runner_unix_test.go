//go:build !windows

package insight

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// exited reports whether process pid has ended. A process that was killed
// but not yet reaped is a zombie: it no longer runs, but kill -0 still finds
// it. Go reaps only the process it started. The processes that one started
// are orphans, which whoever adopts them reaps in its own time, or never, as
// in a container whose first process is the test itself.
func exited(pid int) (bool, error) {
	err := syscall.Kill(pid, 0)
	if errors.Is(err, syscall.ESRCH) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	var state string
	if runtime.GOOS == "linux" {
		b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			return true, nil // reaped since
		}
		if err != nil {
			return false, err
		}
		// The state follows the command name, which is in parentheses and
		// may itself contain spaces and parentheses.
		s := string(b)
		state = strings.TrimSpace(s[strings.LastIndexByte(s, ')')+1:])
	} else {
		out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(bytes.TrimSpace(out)) == 0 {
			return true, nil // ps finds no such process: reaped since
		}
		if err != nil {
			return false, err
		}
		state = strings.TrimSpace(string(out))
	}
	// Z is a zombie; X, on Linux, a process being removed.
	return strings.HasPrefix(state, "Z") || strings.HasPrefix(state, "X"), nil
}
