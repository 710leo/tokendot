package opencode

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/710leo/tokendot/internal/model"
)

// TurnText is the text of one turn, read for display only.
type TurnText struct{ Prompt, Reply string }

// TurnTexts reads the prompt and the last reply of the given turns.
func TurnTexts(ctx context.Context, path string, turnIDs []string) (map[string]TurnText, error) {
	out := map[string]TurnText{}
	err := readSnapshot(ctx, path, func(tx *sql.Tx) error {
		sc, ok, err := readSchema(ctx, tx)
		if err != nil || !ok {
			return err
		}
		want := map[string]bool{}
		var sessions []string
		seen := map[string]bool{}
		for _, id := range turnIDs {
			msg, ok := strings.CutPrefix(id, "oc:t:")
			if !ok || msg == "" {
				continue
			}
			want[id] = true
			var sid string
			err := tx.QueryRowContext(ctx, "SELECT session_id FROM session_message WHERE id = ?", msg).Scan(&sid)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if !seen[sid] {
				seen[sid] = true
				sessions = append(sessions, sid)
			}
		}
		for _, sid := range sessions {
			msgs, err := readMessages(ctx, tx, sc, sid, -1, true)
			if err != nil {
				return err
			}
			setBounds(msgs, 0)
			p := newParser(sessionRow{id: sid}, path, func(model.Record) {}, map[string]int{})
			p.texts = map[string]TurnText{}
			for _, m := range msgs {
				p.message(m)
			}
			for id, text := range p.texts {
				if want[id] {
					out[id] = text
				}
			}
		}
		return nil
	})
	return out, err
}

// SpanText is what one request or tool call says, read for display only.
// Error is a failed span's error message.
type SpanText struct {
	Input, Output, Error string
	Calls                []string
}

// ReadSpan reads a request ("oc:r:...") or a tool call ("oc:tool:...").
// found is false when the database does not hold it.
func ReadSpan(ctx context.Context, path, id string) (SpanText, bool, error) {
	var msgID, callID string
	if raw, ok := strings.CutPrefix(id, "oc:tool:"); ok {
		msgID, callID, ok = strings.Cut(raw, "/")
		if !ok || callID == "" {
			return SpanText{}, false, nil
		}
	} else if msgID, ok = strings.CutPrefix(id, "oc:r:"); !ok {
		return SpanText{}, false, nil
	}
	if msgID == "" {
		return SpanText{}, false, nil
	}
	var out SpanText
	var found bool
	err := readSnapshot(ctx, path, func(tx *sql.Tx) error {
		sc, ok, err := readSchema(ctx, tx)
		if err != nil || !ok {
			return err
		}
		m, err := readMessage(ctx, tx, sc, msgID)
		if err != nil || m == nil || m.parseErr {
			return err
		}
		c := m.content()
		if callID != "" {
			for _, t := range c.tools {
				if t.id != callID {
					continue
				}
				found = true
				out.Input = string(t.input)
				out.Output = t.result
				if t.status == "error" {
					out.Error = t.result
				}
				return nil
			}
			return nil
		}
		switch m.typ {
		case "assistant":
			out.Output, out.Calls = c.text, c.calls
		case "compaction":
			out.Output = m.env.Summary
		default:
			return nil
		}
		found = true
		if e := m.env.Error; e != nil && e.Type != "aborted" {
			out.Error = e.Message
			out.Output = joinText(out.Output, e.Message)
		}
		return nil
	})
	return out, found, err
}

// readSchema reports whether the database has OpenCode 2's tables.
func readSchema(ctx context.Context, tx *sql.Tx) (schema, bool, error) {
	names, err := tables(ctx, tx)
	if err != nil || !names["session_v2"] || !names["session_message"] {
		return schema{}, false, err
	}
	return schema{parts: names["session_part"]}, true, nil
}

func readMessage(ctx context.Context, tx *sql.Tx, sc schema, id string) (*message, error) {
	var typ string
	var seq, created, updated int64
	var data []byte
	err := tx.QueryRowContext(ctx, `SELECT type, seq, time_created, time_updated, data FROM session_message WHERE id = ?`, id).
		Scan(&typ, &seq, &created, &updated, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m := decodeMessage(id, typ, seq, created, updated, data, true)
	if !sc.parts || m.parseErr {
		return m, nil
	}
	rows, err := tx.QueryContext(ctx, "SELECT time_created, data FROM session_part WHERE message_id = ? ORDER BY ordinal", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var at int64
		var part []byte
		if err := rows.Scan(&at, &part); err != nil {
			return nil, err
		}
		m.parts.add(part, at, true)
	}
	return m, rows.Err()
}
