// Package agy reads local Google Antigravity App and CLI conversation databases.
package agy

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/710leo/tokendot/internal/model"
	_ "modernc.org/sqlite"
)

type Adapter struct{}

var _ model.SnapshotAdapter = (*Adapter)(nil)

func New() *Adapter { return &Adapter{} }

func (*Adapter) Name() string                { return model.AgentAgy }
func (*Adapter) Version() int                { return 4 }
func (*Adapter) CompanionSuffixes() []string { return []string{"-wal"} }

func (*Adapter) Roots() []string {
	if dir := os.Getenv("AGY_HOME"); dir != "" {
		return []string{filepath.Join(dir, "conversations")}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	dir := filepath.Join(home, ".gemini")
	return []string{
		filepath.Join(dir, "antigravity-cli", "conversations"),
		filepath.Join(dir, "antigravity", "conversations"),
	}
}

var conversationID = regexp.MustCompile(`(?i)^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func (a *Adapter) Match(path string) bool {
	name := filepath.Base(path)
	id, ok := strings.CutSuffix(name, ".db")
	if !ok || !conversationID.MatchString(id) {
		return false
	}
	for _, root := range a.Roots() {
		if filepath.Dir(path) == root {
			return true
		}
	}
	return false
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

// readSnapshot keeps all queries of a session on the same committed SQLite
// snapshot, including data still in an active session's WAL.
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

func (a *Adapter) ParseSnapshot(ctx context.Context, f model.SourceFile, emit func(model.Record)) (model.ParseResult, error) {
	p := parser{
		session: model.Session{
			ID:    idFromPath(f.Path),
			Agent: model.AgentAgy, Client: "agy", FilePath: f.Path,
		},
		unknown: map[string]int{},
	}
	err := readSnapshot(ctx, f.Path, func(tx *sql.Tx) error {
		names, err := tables(ctx, tx)
		if err != nil {
			return err
		}
		if names["trajectory_metadata_blob"] {
			var blob []byte
			err := tx.QueryRowContext(ctx, "SELECT data FROM trajectory_metadata_blob WHERE id = 'main'").Scan(&blob)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("trajectory metadata: %w", err)
			}
			p.readTrajectory(decode(blob))
		}
		if names["steps"] {
			if err := p.readSteps(ctx, tx); err != nil {
				return fmt.Errorf("steps: %w", err)
			}
		}
		if names["gen_metadata"] {
			if err := p.readGenerations(ctx, tx); err != nil {
				return fmt.Errorf("generation metadata: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return model.ParseResult{}, err
	}
	p.finish(ctx, emit)
	if err := ctx.Err(); err != nil {
		return model.ParseResult{}, err
	}
	return model.ParseResult{UnknownTypes: p.unknown}, nil
}

func filePath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Path == "" {
		return ""
	}
	path := u.Path
	if u.Host != "" && u.Host != "localhost" {
		if runtime.GOOS != "windows" {
			return ""
		}
		path = "//" + u.Host + path
	}
	if runtime.GOOS == "windows" && len(path) >= 3 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	return filepath.FromSlash(path)
}

func sessionTitle(ctx context.Context, path, id string) string {
	summary := filepath.Join(filepath.Dir(filepath.Dir(path)), "conversation_summaries.db")
	if info, err := os.Stat(summary); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	db, err := openDB(summary)
	if err != nil {
		return ""
	}
	defer db.Close()
	var title string
	if err := db.QueryRowContext(ctx, "SELECT title FROM conversation_summaries WHERE conversation_id = ?", id).Scan(&title); err != nil {
		return ""
	}
	return title
}
