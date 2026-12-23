package evals

import "golang.org/x/sys/unix"

// cloneTree copies a folder as an APFS clone, which takes no time and no space
// until a copy is written to. It fails across volumes and on other file
// systems.
func cloneTree(src, dst string) error { return unix.Clonefile(src, dst, unix.CLONE_NOFOLLOW) }
