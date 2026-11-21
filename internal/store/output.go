package store

import (
	"context"
	"database/sql"
)

// outputCall selects the tool calls OutputStats reads: those with a known
// number of changed lines or a commit or pull request flag. The rest carry no
// output, and leaving them out in SQL keeps them off the scan's result.
const outputCall = "(t.lines_added IS NOT NULL OR t.lines_removed IS NOT NULL OR t.git_commit = 1 OR t.pr_create = 1)"

// OutputStats returns the lines the agents changed in [from, to) and the
// commits and pull requests their commands made, by the time of the call;
// the totals also cover the period before it. §16.15.
//
// Lines count the calls that did not fail (ok is not 0: a call without a
// known outcome counts), as a failed or rejected edit has no patch anyway.
// Commits and pull requests count the successful calls only: a commit command
// that failed, for example with nothing to commit, made none.
func (s *Store) OutputStats(ctx context.Context, q StatsQuery) (OutputStats, error) {
	bs, err := statsBuckets(q)
	if err != nil {
		return OutputStats{}, err
	}
	n := len(bs)
	out := OutputStats{Buckets: bs, LinesAdded: make([]int64, n), LinesRemoved: make([]int64, n),
		Commits: make([]int64, n), PRs: make([]int64, n)}
	span := q.Filter
	span.From = previous(q.Filter).From
	sc := scope{Filter: span}
	w, args := where(sc, toolFilter, outputCall)
	err = s.each(ctx, `SELECT t.ts, t.ok IS NOT 0 AND (t.lines_added IS NOT NULL OR t.lines_removed IS NOT NULL),
			t.lines_added, t.lines_removed, t.ok = 1 AND t.git_commit = 1, t.ok = 1 AND t.pr_create = 1
		FROM tool_calls t`+sessionJoin(sc, "", "t")+w, args, func(scan func(...any) error) error {
		var ts int64
		var edit bool
		var added, removed sql.NullInt64
		var commit, pr sql.NullBool // NULL when ok is
		if err := scan(&ts, &edit, &added, &removed, &commit, &pr); err != nil {
			return err
		}
		cur := ts >= q.From
		t := &out.Previous
		i := 0
		if cur {
			t = &out.Current
			i = bucketIndex(bs, ts)
		}
		if edit {
			t.EditCalls++
			t.LinesAdded += added.Int64
			t.LinesRemoved += removed.Int64
			if cur {
				out.LinesAdded[i] += added.Int64
				out.LinesRemoved[i] += removed.Int64
			}
		}
		if commit.Bool {
			t.Commits++
			if cur {
				out.Commits[i]++
			}
		}
		if pr.Bool {
			t.PRs++
			if cur {
				out.PRs[i]++
			}
		}
		return nil
	})
	if err != nil {
		return OutputStats{}, err
	}
	return out, nil
}
