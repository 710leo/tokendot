package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/710leo/tokendot/internal/evals"
)

// The commands in this file and the next ones are clients of the running
// core: they do nothing by themselves, so that a coding agent and the
// interface always see the same thing.

// Error codes the client adds to those of the API.
const (
	codeNotRunning = "not_running"
	codeUsage      = "usage"
)

// cliError is an error with a fixed code for scripts and agents.
type cliError struct {
	Code     string          `json:"code"`
	Message  string          `json:"message"`
	Estimate json.RawMessage `json:"estimate,omitempty"`
}

func (e *cliError) Error() string { return e.Message }

func usageError(format string, a ...any) error {
	return &cliError{Code: codeUsage, Message: fmt.Sprintf(format, a...)}
}

// client calls the running core and prints what it says.
type client struct {
	out, err io.Writer
	json     bool
	dataDir  string
	ctx      context.Context
}

// runClient runs one of the client commands and returns the exit status.
func runClient(command func(c *client, args []string) error, args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	c := &client{out: os.Stdout, err: os.Stderr, ctx: ctx}
	return c.finish(command(c, args))
}

func (c *client) finish(err error) int {
	if err == nil {
		return 0
	}
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	var exit *exitError
	if errors.As(err, &exit) {
		return exit.code
	}
	var ce *cliError
	if !errors.As(err, &ce) {
		ce = &cliError{Code: "internal", Message: err.Error()}
	}
	if c.json {
		b, _ := json.Marshal(map[string]any{"schema_version": evals.SchemaVersion, "error": ce})
		fmt.Fprintln(c.out, string(b))
	} else {
		fmt.Fprintln(c.err, "tokendot:", ce.Message)
	}
	if ce.Code == codeUsage {
		return 2
	}
	return 1
}

// flags returns the flag set of a command with the flags all of them have.
func (c *client) flags(name, usage string) *flag.FlagSet {
	fl := flag.NewFlagSet(name, flag.ContinueOnError)
	fl.SetOutput(c.err)
	fl.BoolVar(&c.json, "json", false, "print JSON, errors included")
	fl.StringVar(&c.dataDir, "data-dir", "", "data directory of the running TokenDot; defaults to the app's")
	fl.Usage = func() {
		fmt.Fprintf(c.err, "Usage: tokendot %s %s\n\nFlags:\n", name, usage)
		fl.PrintDefaults()
	}
	return fl
}

// parse reads flags before, between and after the arguments and checks how
// many arguments there are.
func (c *client) parse(fl *flag.FlagSet, args []string, atLeast, atMost int) ([]string, error) {
	// Errors about the flags themselves are JSON too when that was asked for.
	for _, a := range args {
		if a == "--json" || a == "-json" {
			c.json = true
			fl.SetOutput(io.Discard)
		}
	}
	var rest []string
	for {
		if err := fl.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, usageError("%v", err)
		}
		args = fl.Args()
		if len(args) == 0 {
			break
		}
		rest, args = append(rest, args[0]), args[1:]
	}
	if len(rest) < atLeast || len(rest) > atMost {
		return nil, usageError("wrong number of arguments; see tokendot %s -h", fl.Name())
	}
	return rest, nil
}

var errNotRunning = &cliError{Code: codeNotRunning, Message: "TokenDot is not running; open the app, or start `tokendot serve`"}

// call sends a request to the running core and returns the body.
func (c *client) call(method, path string, query url.Values, body any) (json.RawMessage, error) {
	dir := c.dataDir
	if dir == "" {
		d, err := defaultDataDir()
		if err != nil {
			return nil, err
		}
		dir = d
	}
	conn, err := readConnection(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errNotRunning
	}
	if err != nil {
		return nil, err
	}
	var in io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		in = bytes.NewReader(b)
	}
	target := fmt.Sprintf("http://127.0.0.1:%d/api/v1/%s", conn.Port, path)
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(c.ctx, method, target, in)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+conn.Token)
	// Never through a proxy: the address is this machine's.
	resp, err := (&http.Client{Transport: &http.Transport{}}).Do(req)
	if err != nil {
		if c.ctx.Err() != nil {
			return nil, &cliError{Code: "interrupted", Message: "interrupted"}
		}
		return nil, errNotRunning // it crashed and left its file behind
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusOK {
		return b, nil
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, errNotRunning // another program has the port now
	}
	var e struct {
		Error *cliError `json:"error"`
	}
	if json.Unmarshal(b, &e) != nil || e.Error == nil {
		return nil, fmt.Errorf("unexpected answer: HTTP %d", resp.StatusCode)
	}
	e.Error.Message = strings.TrimPrefix(e.Error.Message, "evals: ")
	return nil, e.Error
}

// versioned adds the schema version to a body that does not carry it, and
// puts a list into an object.
func versioned(b json.RawMessage) json.RawMessage {
	b = bytes.TrimSpace(b)
	head := fmt.Sprintf(`{"schema_version":%d,`, evals.SchemaVersion)
	switch {
	case len(b) > 0 && b[0] == '[':
		return append(append([]byte(head+`"items":`), b...), '}')
	case bytes.HasPrefix(b, []byte(`{"schema_version"`)) || len(b) < 3:
		return b
	}
	return append([]byte(head), b[1:]...)
}

// show prints a body: as JSON when that was asked for, otherwise the way text
// lays it out.
func show[T any](c *client, b json.RawMessage, text func(w io.Writer, v T)) error {
	if c.json {
		_, err := fmt.Fprintln(c.out, string(versioned(b)))
		return err
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	text(c.out, v)
	return nil
}
