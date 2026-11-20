package insight

import (
	"context"
	"database/sql"
	"fmt"
)

// querier runs read-only queries row by row.
type querier struct{ db *sql.DB }

func (q querier) each(ctx context.Context, query string, args []any, row func(scan func(...any) error) error) error {
	rows, err := q.db.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("insight: query: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		if err := row(rows.Scan); err != nil {
			return fmt.Errorf("insight: scan: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("insight: query: %w", err)
	}
	return nil
}
