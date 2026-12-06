package project

import (
	"os"
	"syscall"
	"testing"
)

// TestTempRootInLongAndShortForm checks that a folder under the temp folder
// counts as temp whether its path and the temp root use long or short (8.3)
// names. GitHub's Windows runners set TEMP to a short name.
func TestTempRootInLongAndShortForm(t *testing.T) {
	dir := mkdirs(t, t.TempDir(), "project")
	longDir, ok := convertPath(dir, syscall.GetLongPathName)
	if !ok {
		t.Fatalf("no long form of %s", dir)
	}
	shortDir, ok := convertPath(dir, syscall.GetShortPathName)
	if !ok {
		t.Fatalf("no short form of %s", dir)
	}
	paths := []string{longDir}
	if shortDir == longDir {
		t.Logf("short names are off on this volume; only the long form %s is checked", longDir)
	} else {
		paths = append(paths, shortDir)
	}

	tmp := os.TempDir()
	roots := []string{tmp}
	for _, conv := range []pathConv{syscall.GetLongPathName, syscall.GetShortPathName} {
		if p, ok := convertPath(tmp, conv); ok {
			roots = append(roots, p)
		}
	}
	temp := Info{Root: TempRoot, Name: TempRoot, Kind: KindTemp}
	for _, root := range roots {
		r := newResolver([]string{root})
		for _, p := range paths {
			if got := r.resolve(p); got != temp {
				t.Errorf("with the temp root %s, resolve(%s) = %+v, want temp", root, p, got)
			}
		}
	}
}
