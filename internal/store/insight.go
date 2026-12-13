package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Review returns the stored model reading of a session.
func (s *Store) Review(ctx context.Context, sessionID string) (ReviewRow, bool, error) {
	var r ReviewRow
	err := s.r.QueryRowContext(ctx, `SELECT session_id, fingerprint, reviewer, body, input_tokens, output_tokens,
		cost_usd, created_at FROM session_reviews WHERE session_id = ?`, sessionID).
		Scan(&r.SessionID, &r.Fingerprint, &r.Reviewer, &r.Body, &r.InputTokens, &r.OutputTokens, &r.CostUSD, &r.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ReviewRow{}, false, nil
	}
	if err != nil {
		return ReviewRow{}, false, err
	}
	return r, true, nil
}

// SaveReview stores or replaces the reading of a session. A zero CreatedAt
// means now. The body is stored as given.
func (s *Store) SaveReview(ctx context.Context, r ReviewRow) error {
	if r.SessionID == "" {
		return badQuery("review needs a session id")
	}
	if r.CreatedAt == 0 {
		r.CreatedAt = time.Now().UnixMilli()
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO session_reviews(session_id, fingerprint, reviewer, body,
				input_tokens, output_tokens, cost_usd, created_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(session_id) DO UPDATE SET fingerprint = excluded.fingerprint, reviewer = excluded.reviewer,
				body = excluded.body, input_tokens = excluded.input_tokens, output_tokens = excluded.output_tokens,
				cost_usd = excluded.cost_usd, created_at = excluded.created_at`,
			r.SessionID, r.Fingerprint, r.Reviewer, r.Body, r.InputTokens, r.OutputTokens, r.CostUSD, r.CreatedAt)
		return err
	})
}

// Reports returns the metadata of every report, newest first.
func (s *Store) Reports(ctx context.Context) ([]ReportMeta, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT id, period_from, period_to, created_at FROM reports
		ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReportMeta{}
	for rows.Next() {
		var m ReportMeta
		if err := rows.Scan(&m.ID, &m.From, &m.To, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Report returns one report.
func (s *Store) Report(ctx context.Context, id string) (ReportRow, bool, error) {
	var r ReportRow
	err := s.r.QueryRowContext(ctx, "SELECT id, period_from, period_to, created_at, body FROM reports WHERE id = ?", id).
		Scan(&r.ID, &r.From, &r.To, &r.CreatedAt, &r.Body)
	if errors.Is(err, sql.ErrNoRows) {
		return ReportRow{}, false, nil
	}
	if err != nil {
		return ReportRow{}, false, err
	}
	return r, true, nil
}

// SaveReport stores or replaces a report by id. A zero CreatedAt means now.
func (s *Store) SaveReport(ctx context.Context, r ReportRow) error {
	if r.ID == "" {
		return badQuery("report needs an id")
	}
	if r.CreatedAt == 0 {
		r.CreatedAt = time.Now().UnixMilli()
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO reports(id, period_from, period_to, created_at, body)
			VALUES(?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET period_from = excluded.period_from, period_to = excluded.period_to,
				created_at = excluded.created_at, body = excluded.body`,
			r.ID, r.From, r.To, r.CreatedAt, r.Body)
		return err
	})
}

// InsightCounts returns how many session reviews and reports are stored.
func (s *Store) InsightCounts(ctx context.Context) (reviews, reports int, err error) {
	err = s.r.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM session_reviews), (SELECT COUNT(*) FROM reports)`).
		Scan(&reviews, &reports)
	return reviews, reports, err
}

// DeleteInsightData deletes every session review and report. The usage of
// TokenDot's own model calls stays: it is usage like any other.
func (s *Store) DeleteInsightData(ctx context.Context) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{"DELETE FROM session_reviews", "DELETE FROM reports"} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
}

// PruneInsight deletes the reviews of sessions that no longer exist or that
// were made before reviewsBefore, and the reports whose period ended before
// reportsBefore. Reviews are a cache for sessions of the current window, and
// a report carries its own copy of what it shows from them.
func (s *Store) PruneInsight(ctx context.Context, reviewsBefore, reportsBefore int64) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM session_reviews
			WHERE created_at < ? OR session_id NOT IN (SELECT id FROM sessions)`, reviewsBefore); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM reports WHERE period_to < ?", reportsBefore)
		return err
	})
}
