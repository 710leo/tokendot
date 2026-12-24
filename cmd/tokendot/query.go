package main

import (
	"cmp"
	"flag"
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
	"github.com/710leo/tokendot/internal/changes"
	"github.com/710leo/tokendot/internal/detect"
	"github.com/710leo/tokendot/internal/evals"
	"github.com/710leo/tokendot/internal/store"
)

func daysQuery(days int) url.Values { return url.Values{"days": {strconv.Itoa(days)}} }

// scope is the period and the filters the query commands share.
type scope struct {
	days                  *int
	from, to              *string
	project, agent        *string
	model, language, size *string
}

func scopeFlags(fl *flag.FlagSet, days int) *scope {
	return &scope{
		days:    fl.Int("days", days, "how far back to look"),
		from:    fl.String("from", "", "start of the period, instead of --days: 2026-12-01, \"2026-12-01 14:00\" or an RFC 3339 time"),
		to:      fl.String("to", "", "end of the period; a date means the end of that day (default now)"),
		project: fl.String("project", "", "only this project: its name, folder or number"),
		agent:   fl.String("agent", "", "only this agent: claude-code, codex, agy, kimi-code, opencode, dsh"),
	}
}

// tasks adds the filters that only the user's own tasks have.
func (s *scope) tasks(fl *flag.FlagSet) *scope {
	s.model = fl.String("model", "", "only models with this in their name")
	s.language = fl.String("language", "", "only tasks that changed files in this language, for example go or typescript")
	s.size = fl.String("size", "", "only small (up to 50 changed lines), medium (up to 400) or large tasks")
	return s
}

func (s *scope) query() (url.Values, error) {
	q := url.Values{}
	if *s.from == "" {
		q.Set("days", strconv.Itoa(*s.days))
	}
	for name, v := range map[string]*string{"from": s.from, "to": s.to} {
		if *v == "" {
			continue
		}
		ms, err := moment(*v, name == "to")
		if err != nil {
			return nil, err
		}
		q.Set(name, strconv.FormatInt(ms, 10))
	}
	for name, v := range map[string]*string{"project": s.project, "agent": s.agent, "model": s.model, "language": s.language, "size": s.size} {
		if v != nil && *v != "" {
			q.Set(name, *v)
		}
	}
	return q, nil
}

// moment reads a time as a person writes it, in this machine's zone. With end,
// a day stands for the end of it.
func moment(s string, end bool) (int64, error) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.UnixMilli(), nil
		}
	}
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		return 0, usageError("cannot read the time %q; write it like 2026-12-01 or \"2026-12-01 14:00\"", s)
	}
	if end {
		t = t.AddDate(0, 0, 1)
	}
	return t.UnixMilli(), nil
}

func runSessions(c *client, args []string) error {
	sub, rest := c.sub(args)
	switch sub {
	case "list":
		fl := c.flags("sessions list", "[flags]")
		sc := scopeFlags(fl, 30).tasks(fl)
		sort := fl.String("sort", "started", "started, worked, active, waiting, stalled, cost, tokens, lines or corrections; the largest first")
		limit := fl.Int("limit", 20, "how many to print, 0 for all")
		if _, err := c.parse(fl, rest, 0, 0); err != nil {
			return err
		}
		q, err := sc.query()
		if err != nil {
			return err
		}
		q.Set("sort", *sort)
		q.Set("limit", strconv.Itoa(*limit))
		b, err := c.call(http.MethodGet, "evals/sessions", q, nil)
		if err != nil {
			return err
		}
		return show(c, b, func(w io.Writer, l evals.SessionList) {
			table(w, "SESSION\tDATE\tSIZE\tMODEL\tWORKED\tWAITED\tCOST\tCORRECTIONS\tPROJECT\tTITLE", func(row func(...any)) {
				for _, s := range l.Items {
					row(s.ID, date(s.StartedAt), cmp.Or(s.Size, "-"), modelText(s.Agent, s.Model, s.Effort), dur(s.WorkedMS), dur(s.Time.WaitingMS+s.Time.StalledMS),
						cost(s.CostUSD, s.UnpricedRequests), s.Corrections, s.Project, short(s.Title))
				}
			})
			if len(l.Items) < l.Total {
				fmt.Fprintf(w, "\n%d of %d; --limit 0 prints all\n", len(l.Items), l.Total)
			}
			printCoverage(w, l.Coverage)
		})
	case "show":
		fl := c.flags("sessions show", "<session> [flags]")
		full := fl.Bool("full", false, "print up to 4000 characters of each prompt and reply instead of 300")
		a, err := c.parse(fl, rest, 1, 1)
		if err != nil {
			return err
		}
		q := url.Values{}
		if *full {
			q.Set("text", "full")
		}
		b, err := c.call(http.MethodGet, "evals/sessions/"+url.PathEscape(a[0]), q, nil)
		if err != nil {
			return err
		}
		return show(c, b, printSession)
	}
	return usageError("use tokendot sessions list or tokendot sessions show <session>")
}

func printCoverage(w io.Writer, c evals.Coverage) {
	share := 100.0
	if c.AllCostUSD > 0 {
		share = 100 * c.CostUSD / c.AllCostUSD
	}
	fmt.Fprintf(w, "\nAbout %d of %d sessions and %.0f%% of their cost.", c.Sessions, c.AllSessions, share)
	reasons := map[string]string{"no_changes": "changed no files", "automated": "driven by a script", "empty": "without an answer", "filtered": "another language or size"}
	for i, x := range c.Excluded {
		fmt.Fprintf(w, "%s %d %s (%s)", []string{",", " Not included:"}[btoi(i == 0)], x.Sessions, cmp.Or(reasons[x.Reason], x.Reason), usd(x.CostUSD))
	}
	fmt.Fprintln(w)
	if c.UnpricedRequests > 0 {
		fmt.Fprintf(w, "%d requests have no price: costs marked + are too low.\n", c.UnpricedRequests)
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func printSession(w io.Writer, s evals.SessionDetail) {
	fmt.Fprintf(w, "%s\n%s · %s · %s · %s · %s\n", cmp.Or(s.Title, s.ID), s.Project, modelText(s.Agent, s.Model, s.Effort), date(s.StartedAt),
		cmp.Or(s.Size, "size unknown"), cmp.Or(strings.Join(s.Languages, ", "), "no files known"))
	fmt.Fprintf(w, "%s working (model %s, tools %s, other %s), %s waiting for you, %s suspected hangs\n", dur(s.WorkedMS), dur(s.Time.ModelMS), dur(s.Time.ToolMS),
		dur(s.Time.OtherMS), dur(s.Time.WaitingMS), dur(s.Time.StalledMS))
	fmt.Fprintf(w, "%s, %d tool calls, %d lines changed, %d commits, %d corrections\n",
		cost(s.CostUSD, s.UnpricedRequests), s.ToolCalls, s.LinesChanged, s.Commits, s.Corrections)
	if s.Usable {
		fmt.Fprintf(w, "Can become a task: from %.8s to %.8s, %d files\n", s.Start.Commit, s.Reference.Commit, s.Reference.Files)
	} else {
		fmt.Fprintf(w, "Cannot become a task: %s\n", s.Why)
	}
	for i, t := range s.Turns {
		fmt.Fprintf(w, "\n%d. [%s, %s waited, %s] %s\n", i+1, dur(t.DurationMS), dur(t.Time.WaitingMS+t.Time.StalledMS), cost(t.CostUSD, 0), cmp.Or(t.Prompt, "(the text is gone)"))
	}
}

func runStats(c *client, args []string) error {
	fl := c.flags("stats", "[flags]")
	sc := scopeFlags(fl, 30).tasks(fl)
	by := fl.String("by", "size,model", "what to group by: size, tier, language, agent, model, effort, project")
	if _, err := c.parse(fl, args, 0, 0); err != nil {
		return err
	}
	q, err := sc.query()
	if err != nil {
		return err
	}
	q.Set("by", *by)
	b, err := c.call(http.MethodGet, "evals/history", q, nil)
	if err != nil {
		return err
	}
	return show(c, b, func(w io.Writer, h evals.History) {
		table(w, "GROUP\tSESSIONS\tFIRST TRY\tREWORK\tCORRECTIONS\tWORKED\tCOST", func(row func(...any)) {
			for _, r := range h.Rows {
				var name []string
				for _, v := range []string{r.Size, r.Tier, r.Language, modelText(r.Agent, r.Model, r.Effort), r.Project} {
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
				row(cmp.Or(strings.Join(name, " · "), "unknown"), strconv.Itoa(r.Sessions)+few, of(r.FirstTry), of(r.Rework),
					fmt.Sprintf("%.1f", r.CorrectionsMean), dur(r.WorkedMSMedian), cost(r.CostUSDMedian, 0))
			}
		})
		fmt.Fprintln(w, "\nTime and cost are medians per session. The models did different tasks: this shows a correlation, not an effect.")
		printCoverage(w, h.Coverage)
	})
}

func runUsage(c *client, args []string) error {
	fl := c.flags("usage", "[flags]")
	sc := scopeFlags(fl, 30)
	sc.model = fl.String("model", "", "only models with this in their name")
	by := fl.String("by", "project,model", "what to split by: project, agent, model, effort, origin, kind")
	bucket := fl.String("bucket", "", "also split by time: hour, day or week")
	origin := fl.String("origin", "", "only human, automation, subagent or tokendot")
	limit := fl.Int("limit", 20, "how many groups to print, 0 for all")
	if _, err := c.parse(fl, args, 0, 0); err != nil {
		return err
	}
	q, err := sc.query()
	if err != nil {
		return err
	}
	for name, v := range map[string]string{"by": *by, "bucket": *bucket, "origin": *origin} {
		if v != "" {
			q.Set(name, v)
		}
	}
	q.Set("limit", strconv.Itoa(*limit))
	q.Set("tz", "Local")
	b, err := c.call(http.MethodGet, "usage/by", q, nil)
	if err != nil {
		return err
	}
	return show(c, b, func(w io.Writer, u store.Usage) {
		head := "GROUP\tCOST\tSHARE\tTOKENS\tREQUESTS\tSESSIONS"
		for _, t := range u.Buckets {
			head += "\t" + time.UnixMilli(t).Format(map[bool]string{true: "01-02 15:04", false: "01-02"}[*bucket == store.BucketHour])
		}
		table(w, head, func(row func(...any)) {
			for _, r := range u.Rows {
				name := []string{}
				for _, g := range u.By {
					v := map[string]string{"project": r.Project, "agent": r.Agent, "model": r.Model, "effort": r.Effort, "origin": r.Origin, "kind": r.Kind}[g]
					name = append(name, cmp.Or(v, "no "+g))
				}
				cells := []any{cmp.Or(strings.Join(name, " · "), "all"), cost(r.CostUSD, int(r.UnpricedRequests)), fmt.Sprintf("%.0f%%", 100*r.CostShare), count(r.Tokens), r.Requests, r.Sessions}
				for _, v := range r.CostUSDByBucket {
					cells = append(cells, usd(v))
				}
				row(cells...)
			}
		})
		if n := u.Groups - len(u.Rows); n > 0 {
			fmt.Fprintf(w, "\nand %d more groups with %s; --limit 0 prints all\n", n, cost(u.Rest.CostUSD, int(u.Rest.UnpricedRequests)))
		}
		fmt.Fprintf(w, "\nTotal %s, %s tokens, %d sessions.", cost(u.Total.CostUSD, int(u.Total.UnpricedRequests)), count(u.Total.Tokens), u.Total.Sessions)
		for i, o := range u.Origins {
			fmt.Fprintf(w, "%s %s %s", []string{",", " Of it:"}[btoi(i == 0)], o.Origin, cost(o.CostUSD, int(o.UnpricedRequests)))
		}
		fmt.Fprintln(w)
		if u.Total.UnpricedRequests > 0 {
			fmt.Fprintf(w, "%d requests have no price: costs marked + are too low.\n", u.Total.UnpricedRequests)
		}
		if u.DetailFrom > u.From {
			fmt.Fprintf(w, "Detail from before %s was deleted, so the period is not complete.\n", date(u.DetailFrom))
		}
	})
}

func runFindings(c *client, args []string) error {
	if sub, rest := c.sub(args); sub == "adopt" {
		fl := c.flags("findings adopt", "<finding> [flags]")
		a, err := c.parse(fl, rest, 1, 1)
		if err != nil {
			return err
		}
		b, err := c.call(http.MethodPost, "findings/"+url.PathEscape(a[0])+"/adopt", url.Values{"tz": {"Local"}}, nil)
		if err != nil {
			return err
		}
		return show(c, b, func(w io.Writer, f detect.Finding) {
			fmt.Fprintf(w, "%s is marked as adopted. TokenDot compares it again in 7 days.\n", f.ID)
		})
	}
	fl := c.flags("findings", "[adopt <finding>] [flags]")
	sc := scopeFlags(fl, 30)
	if _, err := c.parse(fl, args, 0, 0); err != nil {
		return err
	}
	q, err := sc.query()
	if err != nil {
		return err
	}
	q.Set("tz", "Local")
	b, err := c.call(http.MethodGet, "findings/scan", q, nil)
	if err != nil {
		return err
	}
	return show(c, b, func(w io.Writer, s detect.Scan) {
		table(w, "FINDING\tVALUE\tCOST\tWHERE", func(row func(...any)) {
			for _, x := range s.Signals {
				value := "-"
				if x.Value != nil {
					value = strconv.FormatFloat(*x.Value, 'f', -1, 64)
					if x.Unit == "percent" {
						value = fmt.Sprintf("%.0f%%", *x.Value)
					}
				}
				impact := map[string]string{
					detect.ImpactConfirmed:  usd(x.Impact.USD) + " spent on it",
					detect.ImpactEstimated:  usd(x.Impact.Low) + " to " + usd(x.Impact.High) + " could be saved",
					detect.ImpactUpperBound: "at most " + usd(x.Impact.High),
				}[x.Impact.Kind]
				var where []string
				for _, p := range x.Projects[:min(len(x.Projects), 3)] {
					where = append(where, fmt.Sprintf("%s %d", cmp.Or(p.Project, "no project"), p.Count))
				}
				row(x.ID, value, cmp.Or(impact, "-"), strings.Join(where, ", "))
			}
		})
		fmt.Fprintf(w, "\nOver %d sessions. The findings overlap: do not add up their costs.\n", s.Sessions)
	})
}

func runCompare(c *client, args []string) error {
	fl := c.flags("compare", "--at <time> [flags]")
	at := fl.String("at", "", "the time of the change, for example 2026-12-01 or \"2026-12-01 14:00\"")
	days := fl.Int("days", 30, "how many days to compare on each side")
	project := fl.String("project", "", "only this project: its name, folder or number")
	agent := fl.String("agent", "", "only this agent")
	mdl := fl.String("model", "", "only models with this in their name")
	language := fl.String("language", "", "only tasks that changed files in this language")
	if _, err := c.parse(fl, args, 0, 0); err != nil {
		return err
	}
	if *at == "" {
		return usageError("--at is required: the time of the change; tokendot changes lists them")
	}
	ms, err := moment(*at, false)
	if err != nil {
		return err
	}
	q := daysQuery(*days)
	q.Set("at", strconv.FormatInt(ms, 10))
	for name, v := range map[string]string{"project": *project, "agent": *agent, "model": *mdl, "language": *language} {
		if v != "" {
			q.Set(name, v)
		}
	}
	b, err := c.call(http.MethodGet, "evals/compare", q, nil)
	if err != nil {
		return err
	}
	return show(c, b, func(w io.Writer, r struct {
		evals.BeforeAfter
		Changes        []changes.Change `json:"changes"`
		ProjectChanges int              `json:"project_changes"`
	}) {
		table(w, "PER TASK\tCHANGE\tCHANCE\tVERDICT", func(row func(...any)) {
			for _, m := range r.Metrics {
				change, p := "-", "-"
				if m.Change != nil {
					change = fmt.Sprintf("%+.0f%%", 100**m.Change)
					if m.Metric == "corrections" {
						change = fmt.Sprintf("%+.1f", *m.Change)
					}
				}
				if m.P != nil {
					p = fmt.Sprintf("p=%.2f", *m.P)
				}
				row(m.Metric, change, p, m.Verdict)
			}
		})
		fmt.Fprintf(w, "\n%d tasks before and %d after with the same agent and model and of a similar size, of %d and %d.\n", r.MatchedBefore, r.MatchedAfter,
			r.Before.Sessions, r.After.Sessions)
		if !r.Enough {
			fmt.Fprintln(w, "That is too few to tell anything: at least 8 on each side are needed.")
		}
		if len(r.Changes) > 0 {
			fmt.Fprintln(w, "\nWhat changed in these days, any of which can be the reason:")
			printChanges(w, r.Changes)
		}
		if r.ProjectChanges > 0 {
			fmt.Fprintf(w, "\nand %d changes to the instruction files of single projects; --project looks at one\n", r.ProjectChanges)
		}
	})
}

func runChanges(c *client, args []string) error {
	fl := c.flags("changes", "[flags]")
	sc := scopeFlags(fl, 90)
	if _, err := c.parse(fl, args, 0, 0); err != nil {
		return err
	}
	q, err := sc.query()
	if err != nil {
		return err
	}
	b, err := c.call(http.MethodGet, "changes", q, nil)
	if err != nil {
		return err
	}
	return show(c, b, func(w io.Writer, l changes.List) {
		printChanges(w, l.Items)
		if l.WatchedSince > l.From {
			fmt.Fprintf(w, "\nTokenDot watches the files since %s. Older changes are known from commits only.\n", date(l.WatchedSince))
		}
	})
}

func printChanges(w io.Writer, list []changes.Change) {
	table(w, "DATE\tWHERE\tWHAT", func(row func(...any)) {
		for _, x := range list {
			what := strings.Join(x.Files, ", ")
			switch {
			case x.Kind == changes.KindModel:
				what = x.From + " -> " + x.To
			case x.Deleted:
				what += " deleted"
			}
			row(date(x.At), cmp.Or(x.Project, x.Agent, "all projects"), what)
		}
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

// cost is an amount that may not be known: "?" without any price, and with a
// + when requests without a price are missing from it.
func cost(v *float64, unpriced int) string {
	switch {
	case v == nil:
		return "?"
	case unpriced > 0:
		return usd(*v) + "+"
	}
	return usd(*v)
}

// count shortens a large number: 1.2M.
func count(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(n)/1e9)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fK", float64(n)/1e3)
	}
	return strconv.FormatInt(n, 10)
}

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
