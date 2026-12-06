//go:build windows

package insight

import "errors"

// exited is not implemented on Windows, where fakeCLI skips the tests that
// start processes.
func exited(int) (bool, error) { return false, errors.ErrUnsupported }
