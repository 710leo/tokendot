package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/710leo/tokendot/internal/adapter/kimicode"
	"github.com/710leo/tokendot/internal/agentkit"
	"github.com/710leo/tokendot/internal/api"
	"github.com/710leo/tokendot/internal/detect"
	"github.com/710leo/tokendot/internal/evals"
	"github.com/710leo/tokendot/internal/insight"
	"github.com/710leo/tokendot/internal/store"
	"github.com/710leo/tokendot/internal/webui"
)

func runServe(args []string) error {
	fl := flag.NewFlagSet("serve", flag.ContinueOnError)
	port := fl.Int("port", 0, "port to listen on; 0 picks a free one")
	token := fl.String("token", "", "access token, which other programs can read from the process list; generated when empty")
	tokenStdin := fl.Bool("token-stdin", false, "read the access token from the first line of standard input")
	parentPID := fl.Int("parent-pid", 0, "exit when this process is gone; 0 disables the check")
	dataDir := fl.String("data-dir", "", "where the database is kept; defaults to the per-user application data directory")
	webDir := fl.String("web-dir", "", "serve the interface from this directory instead of the built-in one (development)")
	static := fl.String("static", "", "serve this single file as the interface (development)")
	desktop := fl.Bool("desktop", false, "prepare the command line and Skill for the desktop app")
	verbose := fl.Bool("verbose", false, "log debug messages")
	if err := fl.Parse(args); err != nil {
		return err
	}
	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	// Logs go to stderr: the first stdout line is reserved for the listening notice.
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	if *tokenStdin {
		t, err := readToken(os.Stdin)
		if err != nil {
			return err
		}
		*token = t
	}
	if *token == "" {
		*token = randomToken()
	}
	cliToken := randomToken()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	c, err := openCore(ctx, *dataDir, log)
	if err != nil {
		return err
	}
	defer c.close()

	// Here and not in openCore: a new engine marks unfinished runs as
	// interrupted, which `doctor` must not do to the app's run.
	runs := evals.New(ctx, evals.Options{Store: c.store, Prices: c.prices, Runner: c.runner, DataDir: c.dataDir, Logger: log})
	kit, err := newKit(c)
	if err != nil {
		return err
	}

	var ui fs.FS
	switch {
	case *static != "":
		ui = singleFile(*static)
	case *webDir != "":
		ui = os.DirFS(*webDir)
	default:
		ui = webui.FS()
	}

	api.IsBadQuery = func(err error) bool { return errors.Is(err, store.ErrBadQuery) }
	api.IsNotFound = func(err error) bool {
		return errors.Is(err, store.ErrNotFound) || errors.Is(err, insight.ErrNotFound)
	}
	api.IsBadRequest = func(err error) bool {
		return errors.Is(err, detect.ErrBadRequest) || errors.Is(err, insight.ErrBadRequest)
	}
	api.IsNotEnabled = func(err error) bool { return errors.Is(err, insight.ErrNotEnabled) }
	api.IsBusy = func(err error) bool { return errors.Is(err, insight.ErrBusy) }
	handler := api.New(api.Deps{
		Store:              c.store,
		Ingest:             c.ingest,
		Findings:           c.detect,
		Insight:            insightAPI{c.insight},
		Prices:             c.prices,
		Version:            version,
		DBPath:             c.dbPath,
		Token:              *token,
		CLIToken:           cliToken,
		Static:             ui,
		RefreshPrices:      c.refreshPrices,
		RefreshAgyLimits:   c.refreshAgyLimits,
		RefreshKimiLimits:  c.refreshKimiLimits,
		KimiQuotaSource:    kimicode.Source,
		CodexResetForecast: c.codexReset.Get,
		GeminiResetStatus:  c.geminiReset.Get,
		UpdateStatus:       c.update.Get,
		UpdateNotes:        c.update.Notes,
		Evals:              runs,
		Changes:            c.changes,
		Kit:                kit,
		Statusline:         c.statusline,
		Logger:             log,
	})

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		return err
	}
	addr := ln.Addr().(*net.TCPAddr)
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		// Open event streams end when this context does; Shutdown alone would wait for them.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	if *parentPID > 0 {
		go watchParent(ctx, *parentPID, stop)
	}
	ingestDone := make(chan error, 1)
	go func() { ingestDone <- c.ingest.Run(ctx) }()
	go c.pruneLoop(ctx)
	go c.changes.Run(ctx)
	// Have the command and Skill ready before the shell opens the interface.
	// Development servers must never repoint a desktop installation.
	if *desktop && *dataDir == "" && *webDir == "" && *static == "" {
		if err := kit.Refresh(ctx); err != nil {
			log.Warn("preparing the command line and Skill", "err", err)
		}
	}
	conn := connection{Port: addr.Port, Token: cliToken, PID: os.Getpid(), Version: version}
	if err := conn.write(c.dataDir); err != nil {
		log.Warn("the tokendot command will not find this process", "err", err)
	}
	defer conn.remove(c.dataDir)

	// The first stdout line is machine-readable so a parent process can find the server.
	printJSON(map[string]any{
		"event": "listening",
		"port":  addr.Port,
		"url":   fmt.Sprintf("http://127.0.0.1:%d/?token=%s", addr.Port, *token),
	})

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()
	select {
	case err := <-serveErr:
		stop()
		<-ingestDone
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}
	shut, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err = srv.Shutdown(shut)
	<-ingestDone
	// A report in progress is abandoned: its model calls are killed with the process group.
	c.insight.Cancel()
	c.insight.Wait()
	// An eval run is cut off too; the next start marks it as interrupted and
	// the user can continue it.
	runs.Quit()
	return err
}

// readToken reads the token the desktop shell writes. Everything in a command
// line can be read by any program of the same user, and a coding agent that
// lists the processes would find the token that is only the interface's.
func readToken(r io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(r, 4096)).ReadString('\n')
	if token := strings.TrimSpace(line); err == nil && token != "" {
		return token, nil
	}
	return "", errors.New("--token-stdin: no token on standard input")
}

func randomToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails
	return hex.EncodeToString(b)
}

func newKit(c *core) (*agentkit.Kit, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return agentkit.New(agentkit.Options{Home: home, DataDir: c.dataDir, Executable: exe, Setting: c.store.Setting, SetSetting: c.store.SetSetting,
		SearchPath: c.runner.SearchPath}), nil
}

// singleFile is a file system that serves one file from disk as index.html.
type singleFile string

func (p singleFile) Open(name string) (fs.File, error) {
	if name == "." {
		return os.Open(".")
	}
	if name != "index.html" {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return os.Open(string(p))
}

// watchParent stops the server when the parent process is gone, so a crashed
// desktop shell never leaves the core running.
func watchParent(ctx context.Context, pid int, stop func()) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if !processAlive(pid) {
				stop()
				return
			}
		}
	}
}
