package main

import (
	"cmp"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/710leo/tokendot/internal/agentkit"
	"github.com/710leo/tokendot/internal/evals"
)

func daysQuery(days int) url.Values { return url.Values{"days": {strconv.Itoa(days)}} }

func runSessions(c *client, args []string) error {
	sub, rest := c.sub(args)
	switch sub {
	case "list":
		fl := c.flags("sessions list", "[flags]")
		days := fl.Int("days", 30, "how far back to look")
		if _, err := c.parse(fl, rest, 0, 0); err != nil {
			return err
		}
		b, err := c.call(http.MethodGet, "evals/sessions", daysQuery(*days), nil)
		if err != nil {
			return err
		}
		return show(c, b, func(w io.Writer, l evals.SessionList) {
			table(w, "SESSION\tDATE\tTIER\tMODEL\tTIME\tCOST\tCORRECTIONS\tPROJECT\tTITLE", func(row func(...any)) {
				for _, s := range l.Items {
					row(s.ID, date(s.StartedAt), s.Tier, modelText(s.Agent, s.Model, s.Effort), dur(s.ActiveMS), usd(s.CostUSD), s.Corrections, s.Project, short(s.Title))
				}
			})
		})
	case "show":
		fl := c.flags("sessions show", "<session> [flags]")
		a, err := c.parse(fl, rest, 1, 1)
		if err != nil {
			return err
		}
		b, err := c.call(http.MethodGet, "evals/sessions/"+url.PathEscape(a[0]), nil, nil)
		if err != nil {
			return err
		}
		return show(c, b, printSession)
	}
	return usageError("use tokendot sessions list or tokendot sessions show <session>")
}

func printSession(w io.Writer, s evals.SessionDetail) {
	fmt.Fprintf(w, "%s\n%s · %s · %s · %s\n", cmp.Or(s.Title, s.ID), s.Project, modelText(s.Agent, s.Model, s.Effort), date(s.StartedAt), s.Tier)
	fmt.Fprintf(w, "%s working, %s, %d tool calls, %d lines changed, %d commits, %d corrections\n",
		dur(s.ActiveMS), usd(s.CostUSD), s.ToolCalls, s.LinesChanged, s.Commits, s.Corrections)
	if s.Usable {
		fmt.Fprintf(w, "Can become a task: from %.8s to %.8s, %d files\n", s.Start.Commit, s.Reference.Commit, s.Reference.Files)
	} else {
		fmt.Fprintf(w, "Cannot become a task: %s\n", s.Why)
	}
	for i, t := range s.Turns {
		fmt.Fprintf(w, "\n%d. %s\n", i+1, cmp.Or(t.Prompt, "(the text is gone)"))
	}
}

func runStats(c *client, args []string) error {
	fl := c.flags("stats", "[flags]")
	days := fl.Int("days", 30, "how far back to look")
	by := fl.String("by", "tier,model", "what to group by: tier, agent, model, effort, project")
	if _, err := c.parse(fl, args, 0, 0); err != nil {
		return err
	}
	q := daysQuery(*days)
	q.Set("by", *by)
	b, err := c.call(http.MethodGet, "evals/history", q, nil)
	if err != nil {
		return err
	}
	return show(c, b, func(w io.Writer, h evals.History) {
		table(w, "GROUP\tSESSIONS\tFIRST TRY\tREWORK\tCORRECTIONS\tTIME\tCOST", func(row func(...any)) {
			for _, r := range h.Rows {
				var name []string
				for _, v := range []string{r.Tier, modelText(r.Agent, r.Model, r.Effort), r.Project} {
					if v != "" {
						name = append(name, v)
					}
				}
				few := ""
				if r.Few {
					few = " (few)"
				}
				of := func(n int) string {
					if r.Reviewed == 0 {
						return "-"
					}
					return fmt.Sprintf("%d/%d", n, r.Reviewed)
				}
				row(strings.Join(name, " · "), strconv.Itoa(r.Sessions)+few, of(r.FirstTry), of(r.Rework),
					fmt.Sprintf("%.1f", r.CorrectionsMean), dur(r.ActiveMSMedian), usd(r.CostUSDMedian))
			}
		})
		fmt.Fprintln(w, "\nTime and cost are medians per session. The models did different tasks: this shows a correlation, not an effect.")
	})
}

func runGuide(c *client, args []string) error {
	fl := c.flags("guide", "")
	if _, err := c.parse(fl, args, 0, 0); err != nil {
		return err
	}
	_, err := io.WriteString(c.out, agentkit.Guide())
	return err
}

// sub splits a subcommand from its arguments. It looks for --json already, so
// that an unknown subcommand is reported in the form that was asked for.
func (c *client) sub(args []string) (string, []string) {
	c.json = slices.Contains(args, "--json") || slices.Contains(args, "-json")
	if len(args) == 0 {
		return "", nil
	}
	return args[0], args[1:]
}

func table(w io.Writer, head string, rows func(row func(...any))) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, head)
	rows(func(cells ...any) {
		text := make([]string, len(cells))
		for i, c := range cells {
			text[i] = fmt.Sprint(c)
		}
		fmt.Fprintln(tw, strings.Join(text, "\t"))
	})
	tw.Flush()
}

func date(ms int64) string { return time.UnixMilli(ms).Format("2006-01-02 15:04") }

func dur(ms int64) string { return (time.Duration(ms) * time.Millisecond).Round(time.Second).String() }

func usd(v float64) string { return fmt.Sprintf("$%.2f", v) }

func short(s string) string {
	if r := []rune(s); len(r) > 60 {
		return string(r[:59]) + "…"
	}
	return s
}

// modelText is a contestant or the model of a session in one word.
func modelText(agent, mdl, effort string) string {
	var out []string
	for _, v := range []string{agent, mdl, effort} {
		if v != "" {
			out = append(out, v)
		}
	}
	return strings.Join(out, "/")
}
