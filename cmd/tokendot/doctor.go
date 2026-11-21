package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"text/tabwriter"
	"time"

	"github.com/710leo/tokendot/internal/adapter/claudecode"
	"github.com/710leo/tokendot/internal/store"
)

// runDoctor reads every session file once and prints what TokenDot understood:
// what it found per agent, anything it could not parse, and how its numbers
// compare with the totals Claude Code reports itself.
func runDoctor(args []string) error {
	fl := flag.NewFlagSet("doctor", flag.ContinueOnError)
	dataDir := fl.String("data-dir", "", "where the database is kept; defaults to the per-user application data directory")
	noSync := fl.Bool("no-sync", false, "report on the database as it is, without reading session files first")
	asJSON := fl.Bool("json", false, "print JSON instead of tables")
	if err := fl.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	c, err := openCore(ctx, *dataDir, log)
	if err != nil {
		return err
	}
	defer c.close()

	var syncTook time.Duration
	if !*noSync {
		start := time.Now()
		if err := c.ingest.SyncOnce(ctx); err != nil {
			return err
		}
		syncTook = time.Since(start)
	}
	ov, err := c.store.Overview(ctx)
	if err != nil {
		return err
	}
	rec, err := c.store.Reconcile(ctx, store.Filter{})
	if err != nil {
		return err
	}
	files, err := c.store.Files(ctx)
	if err != nil {
		return err
	}
	sl := c.statusline(ctx)
	if *asJSON {
		printJSON(map[string]any{"db_path": c.dbPath, "sync_ms": syncTook.Milliseconds(), "overview": ov, "reconcile": rec, "claude_statusline": sl})
		return nil
	}

	fmt.Printf("database   %s\n", c.dbPath)
	if !*noSync {
		fmt.Printf("sync       %s\n", syncTook.Round(time.Millisecond))
	}
	fmt.Printf("statusline %s (%s)\n", sl.Path, statuslineNote(sl))
	fmt.Println()
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "AGENT\tFILES\tMISSING\tERRORS\tSESSIONS\tREQUESTS\tFIRST\tLAST")
	for _, a := range ov.Agents {
		fmt.Fprintf(w, "%s\t%d\t%d\t%d\t%d\t%d\t%s\t%s\n", a.Agent, a.Files, a.MissingFiles, a.FileErrors, a.Sessions, a.Requests, day(a.FirstTS), day(a.LastTS))
	}
	w.Flush()

	for _, a := range ov.Agents {
		if len(a.UnknownTypes) == 0 {
			continue
		}
		fmt.Printf("\nrecord types %s does not know (skipped):\n", a.Agent)
		keys := make([]string, 0, len(a.UnknownTypes))
		for k := range a.UnknownTypes {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Printf("  %-40s %d\n", k, a.UnknownTypes[k])
		}
	}
	printed := false
	for _, f := range files {
		if f.LastError == "" {
			continue
		}
		if !printed {
			fmt.Println("\nfiles that failed:")
			printed = true
		}
		fmt.Printf("  %s\n    %s\n", f.Path, f.LastError)
	}

	if len(rec) > 0 {
		fmt.Println("\nparsed + unrecorded compared with what Claude Code reported (sessions that have a report):")
		printReconcile(os.Stdout, rec)
	}
	return nil
}

func printReconcile(out io.Writer, rows []store.ReconcileRow) {
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(w, "MODEL\tSESSIONS\tCLASS\tPARSED\tUNRECORDED\tREPORTED\tPARSED/REPORTED\t")
	for _, r := range rows {
		// Models that only appear on error rows have no tokens on either side.
		if r.Parsed == (store.Tokens{}) && r.Unrecorded == (store.Tokens{}) && r.Reported == (store.Tokens{}) {
			continue
		}
		classes := []struct {
			name    string
			p, u, t int64
		}{
			{"input", r.Parsed.Input, r.Unrecorded.Input, r.Reported.Input},
			{"output", r.Parsed.Output, r.Unrecorded.Output, r.Reported.Output},
			{"cache_read", r.Parsed.CacheRead, r.Unrecorded.CacheRead, r.Reported.CacheRead},
			{"cache_write", r.Parsed.CacheWrite, r.Unrecorded.CacheWrite, r.Reported.CacheWrite},
		}
		for i, c := range classes {
			name, sessions := "", ""
			if i == 0 {
				name, sessions = r.Model, fmt.Sprint(r.Sessions)
			}
			ratio := "-"
			if c.t > 0 {
				ratio = fmt.Sprintf("%.1f%%", 100*float64(c.p)/float64(c.t))
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%d\t%d\t%s\t\n", name, sessions, c.name, c.p, c.u, c.t, ratio)
		}
	}
	w.Flush()
}

// statuslineNote says what the Claude Code status line snapshot gave.
func statuslineNote(s claudecode.StatuslineState) string {
	switch {
	case !s.Found:
		return "not found; Claude Code limits come only from rate-limit errors"
	case s.Error != "":
		return "unusable: " + s.Error
	case s.Limits == 0:
		return "no rate_limits in it, updated " + time.UnixMilli(s.UpdatedAt).Format(time.DateTime)
	}
	return fmt.Sprintf("%d limit windows, updated %s", s.Limits, time.UnixMilli(s.UpdatedAt).Format(time.DateTime))
}

func day(ms int64) string {
	if ms == 0 {
		return "-"
	}
	return time.UnixMilli(ms).Format("2006-01-02")
}
