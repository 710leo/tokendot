// Package project maps a session's working directory to a project.
//
// The exported API in this file is a contract used by ingest; see
// docs/implementation-plan.md §5.5 for the rules.
package project

// Kinds for Info.Kind.
const (
	KindRepo = "repo" // a git repository; worktrees resolve to the main repository
	KindDir  = "dir"  // a plain directory
	KindTemp = "temp" // anything under a system temp directory, all one project
)

// TempRoot is the Root of the single project that collects temp directories.
const TempRoot = "temp"

// Info is the project a working directory belongs to. The zero value means
// "no project" and is returned for an empty cwd.
type Info struct {
	Root string // normalized path, or TempRoot
	Name string // last path element of Root, or TempRoot
	Kind string
}

// Resolve maps cwd to its project. It only reads the file system, it never
// runs git. Results are cached for the life of the process.
func Resolve(cwd string) Info { return resolve(cwd) }
