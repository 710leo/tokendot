// Command tokendot is the TokenDot core: it collects coding-agent usage and
// serves the interface over local HTTP.
package main

import (
	"fmt"
	"os"
)

var version = "dev"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = runServe(os.Args[2:])
	case "doctor":
		err = runDoctor(os.Args[2:])
	case "sessions":
		os.Exit(runClient(runSessions, os.Args[2:]))
	case "stats":
		os.Exit(runClient(runStats, os.Args[2:]))
	case "eval":
		os.Exit(runClient(runEval, os.Args[2:]))
	case "guide":
		os.Exit(runClient(runGuide, os.Args[2:]))
	case "version", "--version", "-v":
		fmt.Println(version)
	case "help", "--help", "-h":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "tokendot: unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "tokendot:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `Usage: tokendot <command> [flags]

Commands:
  serve     collect usage and serve the interface on 127.0.0.1
  doctor    read every session file once and report what was understood
  sessions  list your recent coding tasks, or show one
  stats     compare models over your recent tasks
  eval      make eval sets from your tasks and run them with several models
  guide     explain sessions, stats and eval to a coding agent
  version   print the version

sessions, stats and eval ask the running TokenDot; add --json for JSON.
Run "tokendot <command> -h" for the flags of a command.
`)
}
