//go:build windows

package project

import (
	"path/filepath"
	"syscall"
)

// pathForms returns root followed by its long and its short (8.3) form. TEMP
// is often a short name (C:\Users\LONGUS~1\AppData\Local\Temp) while agents
// record the long one, or the reverse, and a plain comparison misses that.
// Only the root is expanded: it exists, while a recorded path may be gone. A
// form the system cannot give is left out, and duplicates are left to the
// caller.
func pathForms(root string) []string {
	forms := []string{root}
	for _, conv := range []pathConv{syscall.GetLongPathName, syscall.GetShortPathName} {
		if p, ok := convertPath(root, conv); ok {
			forms = append(forms, filepath.Clean(p))
		}
	}
	return forms
}

// pathConv is the shape shared by GetLongPathName and GetShortPathName.
type pathConv func(in, out *uint16, size uint32) (uint32, error)

// convertPath runs conv on path. It reports false when the call fails, for
// instance because path does not exist.
func convertPath(path string, conv pathConv) (string, bool) {
	in, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "", false
	}
	buf := make([]uint16, syscall.MAX_PATH)
	// On success the call returns the length written, without the
	// terminating NUL, so less than the buffer. A buffer too small makes it
	// return the size it needs, NUL included, so the next try fits unless the
	// path changed in between. Zero means failure.
	for range 3 {
		n, err := conv(in, &buf[0], uint32(len(buf)))
		if err != nil || n == 0 {
			return "", false
		}
		if n < uint32(len(buf)) {
			return syscall.UTF16ToString(buf[:n]), true
		}
		buf = make([]uint16, n)
	}
	return "", false
}
