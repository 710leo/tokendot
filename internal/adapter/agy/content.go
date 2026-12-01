package agy

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type TurnText struct{ Prompt, Reply string }

func TurnTexts(ctx context.Context, path string) (map[string]TurnText, error) {
	var out map[string]TurnText
	var readErr error
	for _, source := range snapshotPaths(path) {
		texts, err := readTurnTexts(ctx, source)
		if err != nil {
			readErr = err
			continue
		}
		if out == nil {
			out = texts
			continue
		}
		for id, text := range texts {
			old := out[id]
			out[id] = TurnText{Prompt: firstText(old.Prompt, text.Prompt), Reply: firstText(old.Reply, text.Reply)}
		}
	}
	if out != nil {
		return out, nil
	}
	return out, readErr
}

func readTurnTexts(ctx context.Context, path string) (map[string]TurnText, error) {
	out := map[string]TurnText{}
	err := readSnapshot(ctx, path, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT idx, step_type, step_format, metadata, step_payload FROM steps
			WHERE step_type IN (14, 15) ORDER BY idx`)
		if err != nil {
			return err
		}
		defer rows.Close()
		var current string
		for rows.Next() {
			var idx int64
			var kind, format int
			var md, data []byte
			if err := rows.Scan(&idx, &kind, &format, &md, &data); err != nil {
				return err
			}
			if kind == userInput {
				current = turnID(stepKey(idFromPath(path), idx, decode(md)))
				if format == 0 {
					out[current] = TurnText{Prompt: promptText(decode(data))}
				}
			} else if current != "" && format == 0 {
				if reply := replyText(decode(data).sub(20)); reply != "" {
					t := out[current]
					t.Reply = reply
					out[current] = t
				}
			}
		}
		return rows.Err()
	})
	return out, err
}

// A conversation can have an App and a CLI copy, each holding steps the
// other no longer has. Try the stored path first.
func snapshotPaths(path string) []string {
	out := []string{path}
	adapter := New()
	if !adapter.Match(path) {
		return out
	}
	for _, root := range adapter.Roots() {
		other := filepath.Join(root, filepath.Base(path))
		if other == path {
			continue
		}
		if info, err := os.Lstat(other); err == nil && info.Mode().IsRegular() {
			out = append(out, other)
		}
	}
	return out
}

func idFromPath(path string) string {
	return "agy:" + strings.TrimSuffix(filepath.Base(path), ".db")
}

func replyText(m message) string { return firstText(m.text(8), m.text(1)) }

// SpanText is read for display only. agy stores some tool results externally,
// so the conversation database can supply the call arguments and error text.
type SpanText struct {
	Input, Output string
	Calls         []string
}

func ReadSpan(ctx context.Context, path, id string, tool bool) (SpanText, bool, error) {
	var readErr error
	for _, source := range snapshotPaths(path) {
		span, found, err := readSpan(ctx, source, id, tool)
		if found && err == nil {
			return span, true, nil
		}
		if err != nil {
			readErr = err
		}
	}
	return SpanText{}, false, readErr
}

func readSpan(ctx context.Context, path, id string, tool bool) (SpanText, bool, error) {
	if _, err := os.Stat(path); err != nil {
		return SpanText{}, false, err
	}
	var out SpanText
	var found bool
	err := readSnapshot(ctx, path, func(tx *sql.Tx) error {
		query := "SELECT idx, metadata, step_payload FROM steps WHERE step_type = 15 AND step_format = 0"
		if tool {
			query = "SELECT idx, metadata, error_details FROM steps WHERE step_type NOT IN (14, 15)"
		}
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var idx int64
			var md, data []byte
			if err := rows.Scan(&idx, &md, &data); err != nil {
				return err
			}
			m := decode(md)
			key := stepKey(idFromPath(path), idx, m)
			if tool {
				call := m.sub(4)
				if call.text(2) == "" || id != "agy:tool:"+firstText(call.text(1), key) {
					continue
				}
				failure := decode(data)
				out.Input, out.Output = call.text(3), firstText(failure.text(2), failure.text(1))
			} else {
				u := readUsage(m.sub(9))
				if !slices.Contains(requestKeys(u, "agy:r:"+key), id) {
					continue
				}
				reply := decode(data).sub(20)
				out.Output = replyText(reply)
				for _, f := range reply {
					if f.num == 7 {
						if name := decode(f.data).text(2); name != "" {
							out.Calls = append(out.Calls, name)
						}
					}
				}
			}
			found = true
			break
		}
		return rows.Err()
	})
	return out, found, err
}
