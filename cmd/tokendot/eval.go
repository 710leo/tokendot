package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/710leo/tokendot/internal/evals"
)

const evalUsage = `Usage: tokendot eval <command> [arguments] [flags]

  candidates                             sessions that can become tasks
  create <name> --sessions <id,...>      make an eval set
  add <set> --sessions <id,...>          add tasks to a set
  remove <set> <task>                    take a task out of a set
  validate <set>                         check the tasks; uses no model
  list                                   all sets
  show <set>                             one set with its tasks and reviews
  estimate <set> --contestants <...>     cost and time of a run
  run <set> --contestants <...> --max-cost <usd>
  status [<run>]                         what is set up, or a run's progress
  results [<run>]                        a run's results; the newest by default
  cancel <run>                           stop a run
  pause <run>                            let the running tasks finish and stop
  continue <run> --max-cost <usd>        run what failed or never started

A set is named by its name or its ID. A contestant is claude:<model>:<effort> or
codex:<model>:<effort>; the first one is the baseline. Reviewing tasks and blind
votes are done in the TokenDot window.
`

func runEval(c *client, args []string) error {
	sub, rest := c.sub(args)
	set := func(name string) string { return "evals/sets/" + url.PathEscape(name) }
	run := func(id string) string { return "evals/runs/" + url.PathEscape(id) }
	switch sub {
	case "", "help", "-h", "--help":
		fmt.Fprint(c.err, evalUsage)
		if sub == "" {
			return usageError("name a command")
		}
		return nil

	case "candidates":
		fl := c.flags("eval candidates", "[flags]")
		days := fl.Int("days", 30, "how far back to look")
		if _, err := c.parse(fl, rest, 0, 0); err != nil {
			return err
		}
		b, err := c.call(http.MethodGet, "evals/candidates", daysQuery(*days), nil)
		if err != nil {
			return err
		}
		return show(c, b, printCandidates)

	case "create", "add":
		fl := c.flags("eval "+sub, "<set> --sessions <id,...> [flags]")
		sessions := fl.String("sessions", "", "the sessions to make tasks from, separated by commas")
		var description, by *string
		if sub == "create" {
			description = fl.String("description", "", "one sentence on what the set is for")
			by = fl.String("by", "", "who makes the set, for example \"Claude Code\"")
		}
		a, err := c.parse(fl, rest, 1, 1)
		if err != nil {
			return err
		}
		body := map[string]any{"sessions": split(*sessions)}
		path := set(a[0]) + "/tasks"
		if sub == "create" {
			body["name"], body["description"], body["created_by"] = a[0], *description, *by
			path = "evals/sets"
		}
		b, err := c.call(http.MethodPost, path, nil, body)
		if err != nil {
			return err
		}
		return show(c, b, printSet)

	case "remove":
		a, err := c.parse(c.flags("eval remove", "<set> <task> [flags]"), rest, 2, 2)
		if err != nil {
			return err
		}
		b, err := c.call(http.MethodDelete, set(a[0])+"/tasks/"+url.PathEscape(a[1]), nil, nil)
		if err != nil {
			return err
		}
		return show(c, b, printSet)

	case "validate":
		fl := c.flags("eval validate", "<set> [flags]")
		task := fl.String("task", "", "check only this task")
		a, err := c.parse(fl, rest, 1, 1)
		if err != nil {
			return err
		}
		b, err := c.call(http.MethodPost, set(a[0])+"/validate", url.Values{"task": {*task}}, nil)
		if err != nil {
			return err
		}
		var s evals.Set
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		if err := show(c, b, printSet); err != nil {
			return err
		}
		for _, t := range s.Tasks {
			if !t.Valid && (*task == "" || t.ID == *task) {
				return &exitError{1}
			}
		}
		return nil

	case "list":
		if _, err := c.parse(c.flags("eval list", "[flags]"), rest, 0, 0); err != nil {
			return err
		}
		b, err := c.call(http.MethodGet, "evals/sets", nil, nil)
		if err != nil {
			return err
		}
		return show(c, b, func(w io.Writer, list []evals.Set) {
			table(w, "ID\tNAME\tVERSION\tTASKS\tVALID\tAPPROVED", func(row func(...any)) {
				for _, s := range list {
					row(s.ID, s.Name, s.Version, len(s.Tasks), s.Valid, s.Approved)
				}
			})
		})

	case "show":
		a, err := c.parse(c.flags("eval show", "<set> [flags]"), rest, 1, 1)
		if err != nil {
			return err
		}
		b, err := c.call(http.MethodGet, set(a[0]), nil, nil)
		if err != nil {
			return err
		}
		return show(c, b, printSet)

	case "estimate", "run":
		fl := c.flags("eval "+sub, "<set> --contestants <baseline>,<candidate> [flags]")
		who := fl.String("contestants", "", "2 to 4 of claude:<model>:<effort> or codex:<model>:<effort>, separated by commas")
		var cost *float64
		var wait *bool
		if sub == "run" {
			cost = fl.Float64("max-cost", 0, "stop when the run has cost this many dollars; required")
			wait = fl.Bool("wait", false, "wait for the end and print the progress")
		}
		a, err := c.parse(fl, rest, 1, 1)
		if err != nil {
			return err
		}
		req := evals.StartRequest{Set: a[0]}
		for _, s := range split(*who) {
			p, err := evals.ParseContestant(s)
			if err != nil {
				return usageError("%s", strings.TrimPrefix(err.Error(), "evals: bad request: "))
			}
			req.Contestants = append(req.Contestants, p)
		}
		if sub == "estimate" {
			b, err := c.call(http.MethodPost, "evals/estimate", nil, req)
			if err != nil {
				return err
			}
			return show(c, b, printEstimate)
		}
		req.MaxCostUSD = *cost
		b, err := c.call(http.MethodPost, "evals/runs", nil, req)
		if err != nil {
			return err
		}
		return c.follow(b, *wait)

	case "continue":
		fl := c.flags("eval continue", "<run> --max-cost <usd> [flags]")
		cost := fl.Float64("max-cost", 0, "the new cap for the whole run, what it already cost included; required")
		wait := fl.Bool("wait", false, "wait for the end and print the progress")
		a, err := c.parse(fl, rest, 1, 1)
		if err != nil {
			return err
		}
		b, err := c.call(http.MethodPost, run(a[0])+"/continue", nil, map[string]float64{"max_cost_usd": *cost})
		if err != nil {
			return err
		}
		return c.follow(b, *wait)

	case "status":
		a, err := c.parse(c.flags("eval status", "[<run>] [flags]"), rest, 0, 1)
		if err != nil {
			return err
		}
		if len(a) == 0 {
			b, err := c.call(http.MethodGet, "evals/status", nil, nil)
			if err != nil {
				return err
			}
			return show(c, b, printStatus)
		}
		b, err := c.run(run(a[0]), http.MethodGet)
		if err != nil {
			return err
		}
		return show(c, b, printRun)

	case "cancel", "pause":
		a, err := c.parse(c.flags("eval "+sub, "<run> [flags]"), rest, 1, 1)
		if err != nil {
			return err
		}
		b, err := c.run(run(a[0])+"/"+sub, http.MethodPost)
		if err != nil {
			return err
		}
		return show(c, b, printRun)

	case "results":
		a, err := c.parse(c.flags("eval results", "[<run>] [flags]"), rest, 0, 1)
		if err != nil {
			return err
		}
		id := "latest"
		if len(a) > 0 {
			id = a[0]
		}
		b, err := c.call(http.MethodGet, run(id), nil, nil)
		if err != nil {
			return err
		}
		return show(c, b, printResults)
	}
	return usageError("unknown command %q; see tokendot eval -h", sub)
}

// exitError ends the program with a status after the output was printed.
type exitError struct{ code int }

func (e *exitError) Error() string { return "" }

// run calls an endpoint that answers with results and returns the run in it.
func (c *client) run(path, method string) (json.RawMessage, error) {
	b, err := c.call(method, path, nil, nil)
	if err != nil {
		return nil, err
	}
	var r struct {
		Run json.RawMessage `json:"run"`
	}
	return r.Run, json.Unmarshal(b, &r)
}

// follow prints a run that was just started, or waits for its end first.
func (c *client) follow(b json.RawMessage, wait bool) error {
	var r evals.Run
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	if !wait {
		return show(c, b, printRun)
	}
	for last := -1; r.State == evals.RunRunning; {
		if r.Done != last {
			last = r.Done
			fmt.Fprintf(c.err, "%d of %d done, %s\n", r.Done, r.Cells, usd(r.CostUSD))
		}
		select {
		case <-c.ctx.Done():
			// The run goes on in TokenDot; only the waiting ends.
			return &cliError{Code: "interrupted", Message: "stopped waiting; the run goes on"}
		case <-time.After(3 * time.Second):
		}
		var err error
		if b, err = c.run("evals/runs/"+url.PathEscape(r.ID), http.MethodGet); err != nil {
			return err
		}
		if err := json.Unmarshal(b, &r); err != nil {
			return err
		}
	}
	if err := show(c, b, printRun); err != nil {
		return err
	}
	if r.State != evals.RunDone {
		return &exitError{1}
	}
	return nil
}

func split(s string) []string {
	out := []string{}
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func printCandidates(w io.Writer, l evals.CandidateList) {
	table(w, "SESSION\tTIER\tMODEL\tCORRECTIONS\tTESTS\tPROJECT\tTITLE", func(row func(...any)) {
		for _, s := range l.Items {
			if s.Usable {
				id := s.ID
				if s.Picked {
					id += " (picked)"
				}
				row(id, s.Tier, modelText(s.Agent, s.Model, s.Effort), s.Corrections, len(s.Reference.TestFiles), s.Project, short(s.Title))
			}
		}
	})
	for _, why := range slices.Sorted(maps.Keys(l.Excluded)) {
		fmt.Fprintf(w, "%d left out: %s\n", l.Excluded[why], why)
	}
}

func printSet(w io.Writer, s evals.Set) {
	fmt.Fprintf(w, "%s (%s), version %d\n%s\n\n", s.Name, s.ID, s.Version, s.Dir)
	table(w, "TASK\tTIER\tVALID\tREVIEW\tTITLE", func(row func(...any)) {
		for _, t := range s.Tasks {
			valid := "not checked"
			if t.Checked {
				valid = "no"
			}
			if t.Valid {
				valid = "yes"
			}
			row(t.ID, t.Tier, valid, t.Review, short(t.Title))
		}
	})
	for _, t := range s.Tasks {
		for _, k := range t.Checks {
			if !k.OK {
				fmt.Fprintf(w, "\n%s: %s\n%s\n", t.ID, k.Code, strings.TrimSpace(k.Detail))
			}
		}
		if t.Reason != "" {
			fmt.Fprintf(w, "\n%s: rejected: %s\n", t.ID, t.Reason)
		}
	}
}

func printEstimate(w io.Writer, e evals.Estimate) {
	fmt.Fprintf(w, "%d tasks, %d runs of an agent: about %s and %s\n", e.Tasks, e.Cells, usd(e.CostUSD), dur(e.DurationMS))
	for _, c := range e.Contestants {
		fmt.Fprintf(w, "  %s: %s\n", modelText(c.Agent, c.Model, c.Effort), usd(c.CostUSD))
	}
	fmt.Fprintf(w, "Judge: %s\nSuggested cap: %s\n", cmp.Or(e.Judge, "none"), usd(e.MaxCostUSD))
	if e.Unpriced {
		fmt.Fprintln(w, "A model has no known price, so the cost may be wrong.")
	}
	if e.Unreviewed > 0 {
		fmt.Fprintf(w, "The user has not approved %d tasks.\n", e.Unreviewed)
	}
	if e.Invalid > 0 {
		fmt.Fprintf(w, "%d tasks do not pass validation; a run will not start.\n", e.Invalid)
	}
}

func printStatus(w io.Writer, s evals.Status) {
	if s.Enabled {
		fmt.Fprintf(w, "Re-running tasks is on for %s.\n", strings.Join(s.Recipients, ", "))
	} else {
		fmt.Fprintln(w, "Re-running tasks is off. The user turns it on in TokenDot, on the Evals page.")
	}
	fmt.Fprintf(w, "%d sets, %d runs in %s\n", s.Sets, s.Runs, s.Dir)
	for _, c := range s.CLIs {
		if c.Found {
			fmt.Fprintf(w, "%s %s: %s\n", c.Agent, c.Version, strings.Join(c.Models, ", "))
		}
	}
	if s.Run != nil {
		printRun(w, *s.Run)
	}
}

func printRun(w io.Writer, r evals.Run) {
	state := r.State
	if r.StopReason != "" {
		state += " (" + r.StopReason + ")"
	}
	fmt.Fprintf(w, "%s: %s, %d of %d done, %d failed, %s of %s\n", r.ID, state, r.Done, r.Cells, r.Failed, usd(r.CostUSD), usd(r.MaxCostUSD))
}

func printResults(w io.Writer, r evals.Results) {
	printRun(w, r.Run)
	name := func(i int) string { p := r.Run.Contestants[i]; return modelText(p.Agent, p.Model, p.Effort) }
	for _, c := range r.Comparisons {
		fmt.Fprintf(w, "\n%s against %s\n", name(c.Candidate), name(0))
		table(w, "TIER\tTASKS\tVERDICT\tTESTS PASSED\tWON-TIED-LOST\tTIME\tCOST", func(row func(...any)) {
			for _, t := range c.Tiers {
				row(t.Tier, t.Compared, t.Verdict, fmt.Sprintf("%d → %d of %d", t.PassBaseline, t.PassCandidate, t.WithTests),
					fmt.Sprintf("%d-%d-%d", t.Wins, t.Ties, t.Losses), dur(t.MSBaseline)+" → "+dur(t.MSCandidate), usd(t.CostBaseline)+" → "+usd(t.CostCandidate))
			}
		})
	}
	if r.Run.Unreviewed > 0 {
		fmt.Fprintf(w, "\nThe user had not approved %d of the %d tasks.\n", r.Run.Unreviewed, r.Run.Tasks)
	}
}
