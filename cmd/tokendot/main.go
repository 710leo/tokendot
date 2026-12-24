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
	case "usage":
		os.Exit(runClient(runUsage, os.Args[2:]))
	case "findings":
		os.Exit(runClient(runFindings, os.Args[2:]))
	case "changes":
		os.Exit(runClient(runChanges, os.Args[2:]))
	case "compare":
		os.Exit(runClient(runCompare, os.Args[2:]))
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
  usage     tokens and cost by project, agent, model, effort and time
  sessions  list your recent coding tasks, or show where one spent its time
  stats     compare models over your recent tasks
  findings  signs of waste, with the sessions they were found in
  changes   when your instruction files and default models changed
  compare   your tasks before and after such a change
  eval      make eval sets from your tasks and run them with several models
  guide     explain all of these to a coding agent
  version   print the version

usage and the commands below it ask the running TokenDot; add --json for JSON.
Run "tokendot <command> -h" for the flags of a command.
`)
}
