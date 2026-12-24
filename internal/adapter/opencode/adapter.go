// Package opencode reads OpenCode's session database. OpenCode 2 keeps every
// session in one SQLite file, in the session_v2, session_message and
// session_part tables; older storage formats are not read.
package opencode

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/710leo/tokendot/internal/model"
	_ "modernc.org/sqlite"
)

// Version 2 reads shell exit codes and interrupted shell commands, and ends
// thinking where the next part of a response starts. Version 3 reads the
// extensions of the files a call changed.
const parserVersion = 3

// lookback is how far before the cursor a read looks for changes. Sessions
// are picked by their activity times, and a write can commit a little after
// a later one, or change a message without touching its session's times.
const lookback int64 = 15 * 60 * 1000

type Adapter struct{}

var _ model.CursorSnapshotAdapter = (*Adapter)(nil)

func New() *Adapter { return &Adapter{} }

func (*Adapter) Name() string                { return model.AgentOpenCode }
func (*Adapter) Version() int                { return parserVersion }
func (*Adapter) CompanionSuffixes() []string { return []string{"-wal"} }

// dataDir is OpenCode's data directory: $XDG_DATA_HOME/opencode, or
// ~/.local/share/opencode, on every system.
func dataDir() string {
	if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
		return filepath.Join(dir, "opencode")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "share", "opencode")
}

// customDB is the database named by OPENCODE_DB, resolved against the data
// directory, or "" when it is not set.
func customDB() string {
	name := os.Getenv("OPENCODE_DB")
	if name == "" || name == ":memory:" {
		return ""
	}
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	dir := dataDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, name)
}

func (*Adapter) Roots() []string {
	var roots []string
	if dir := dataDir(); dir != "" {
		roots = append(roots, dir)
	}
	if db := customDB(); db != "" {
		if dir := filepath.Dir(db); len(roots) == 0 || dir != roots[0] {
			roots = append(roots, dir)
		}
	}
	return roots
}

// channelDB matches the database of a release channel without its own
// name, such as a local build's opencode-local.db.
var channelDB = regexp.MustCompile(`^opencode(-[A-Za-z0-9._-]+)?\.db$`)

func (*Adapter) Match(path string) bool {
	if db := customDB(); db != "" && path == db {
		return true
	}
	dir := dataDir()
	return dir != "" && filepath.Dir(path) == dir && channelDB.MatchString(filepath.Base(path))
}

// SkipDir skips everything below the roots: the database sits at the top,
// and the subdirectories hold snapshots, logs and the old JSON storage.
func (a *Adapter) SkipDir(path string) bool {
	for _, root := range a.Roots() {
		if path == root {
			return false
		}
	}
	return true
}

func openDB(path string) (*sql.DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	p := filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" && !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=trusted_schema(0)&_pragma=busy_timeout(1500)"}
	return sql.Open("sqlite", u.String())
}

// readSnapshot runs every query of one read on the same committed snapshot.
func readSnapshot(ctx context.Context, path string, read func(*sql.Tx) error) error {
	db, err := openDB(path)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return read(tx)
}

func tables(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, "SELECT name FROM sqlite_schema WHERE type = 'table'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out[name] = true
	}
	return out, rows.Err()
}

func columns(ctx context.Context, tx *sql.Tx, table string) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, "SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out[name] = true
	}
	return out, rows.Err()
}

// schema is what one read found in the database.
type schema struct {
	parts    bool            // session_part, OpenCode 2.3 and later
	sessCols map[string]bool // columns of session_v2
}

// col names a session_v2 column, or NULL for one this database lacks.
func (s schema) col(name string) string {
	if s.sessCols[name] {
		return name
	}
	return "NULL"
}

// activity is the SQL for a session's last activity.
func (s schema) activity() string {
	expr := "MAX(time_created, time_updated"
	for _, c := range []string{"time_idle", "time_busy"} {
		if s.sessCols[c] {
			expr += ", COALESCE(" + c + ", 0)"
		}
	}
	return expr + ")"
}

// v1Pending reports whether OpenCode still has 1.x sessions to move into
// the 2.x tables. They arrive with their old times, behind any cursor.
func v1Pending(ctx context.Context, tx *sql.Tx, names map[string]bool) (bool, error) {
	if !names["session"] {
		return false, nil
	}
	if !names["kv"] {
		return true, nil
	}
	var value string
	err := tx.QueryRowContext(ctx, "SELECT value FROM kv WHERE key = 'migration.v1-v2'").Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	var state struct {
		Phase string `json:"phase"`
	}
	return json.Unmarshal([]byte(value), &state) != nil || state.Phase != "completed", nil
}

func (a *Adapter) ParseSnapshot(ctx context.Context, f model.SourceFile, emit func(model.Record)) (model.ParseResult, error) {
	return a.ParseSnapshotSince(ctx, f, 0, emit)
}

// ParseSnapshotSince emits the sessions active since the cursor, a session's
// last activity time in unix ms, less the lookback. Within a session it
// rereads from the end of the last turn that closed before the change.
func (a *Adapter) ParseSnapshotSince(ctx context.Context, f model.SourceFile, cursor int64, emit func(model.Record)) (model.ParseResult, error) {
	res := model.ParseResult{NextOffset: cursor, UnknownTypes: map[string]int{}}
	err := readSnapshot(ctx, f.Path, func(tx *sql.Tx) error {
		names, err := tables(ctx, tx)
		if err != nil {
			return err
		}
		if !names["session_v2"] || !names["session_message"] {
			if names["session"] {
				// OpenCode 1.x: its sessions move to the 2.x tables the
				// first time OpenCode 2 starts.
				res.UnknownTypes["opencode-1.x-tables"]++
			}
			return nil
		}
		sc := schema{parts: names["session_part"]}
		if sc.sessCols, err = columns(ctx, tx, "session_v2"); err != nil {
			return fmt.Errorf("session_v2 columns: %w", err)
		}
		var latest int64
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX("+sc.activity()+"), 0) FROM session_v2").Scan(&latest); err != nil {
			return fmt.Errorf("latest activity: %w", err)
		}
		since := cursor
		if since > 0 && latest < since-lookback {
			since = 0 // the database was replaced by an older one
		}
		var horizon int64
		if since > 0 {
			horizon = since - lookback
		}
		pending, err := v1Pending(ctx, tx, names)
		if err != nil {
			return fmt.Errorf("migration state: %w", err)
		}
		r := reader{ctx: ctx, tx: tx, schema: sc, path: f.Path, horizon: horizon, emit: emit, unknown: res.UnknownTypes}
		if err := r.sessions(); err != nil {
			return err
		}
		res.NextOffset = latest
		if pending {
			res.NextOffset = since
		}
		return nil
	})
	if err != nil {
		return model.ParseResult{NextOffset: cursor}, err
	}
	if err := ctx.Err(); err != nil {
		return model.ParseResult{NextOffset: cursor}, err
	}
	return res, nil
}
