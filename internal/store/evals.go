package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// EvalTask is one row of eval_tasks: where a task came from and what the user
// and the validation said about it.
type EvalTask struct {
	SetID, ID, SessionID, Project, Repo string
	Agent, Model, Effort                string
	SessionAt                           int64
	StartCommit, StartBranch            string
	StartExact                          bool
	Snapshot                            string

	ActiveMS                                                     int64
	CostUSD                                                      float64
	InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens int64
	ToolCalls, HumanTurns, Corrections                           int

	Review, ReviewHash string
	ReviewedAt         int64
	CheckHash          string
	CheckOK            bool
	CheckedAt          int64
}

// EvalSet is one row of eval_sets.
type EvalSet struct {
	ID        string
	Version   int
	Hash      string
	CreatedAt int64
}

// EvalRun is one row of eval_runs. Contestants is opaque JSON.
type EvalRun struct {
	ID, SetID, SetName       string
	SetVersion               int
	State, StopReason, Error string
	StartedAt, FinishedAt    int64
	Contestants              string
	JudgeAgent, JudgeModel   string
	Language                 string
	MaxCostUSD, CostUSD      float64
}

// EvalRunTask is a task as it was when a run began.
type EvalRunTask struct {
	RunID, TaskID, Title, Tier, SessionID string
	Seq                                   int
	Approved, HasTests                    bool
	StartCommit, StartBranch              string
	StartExact                            bool
	ActiveMS                              int64
	CostUSD                               float64
	Tokens                                int64
	ToolCalls, HumanTurns, Corrections    int
}

// EvalCell is one contestant doing one task.
type EvalCell struct {
	RunID, TaskID                   string
	Contestant                      int
	State, Fail, Tests              string
	StartedAt, DurationMS           int64
	TTFTMS                          *int64
	ToolCalls                       int
	Tokens                          int64
	CostUSD                         *float64
	Files, LinesAdded, LinesRemoved int
}

// EvalVote is one answer to "which of the two is better".
type EvalVote struct {
	RunID, TaskID string
	Contestant    int
	Voter, Winner string
	CreatedAt     int64
}

// ErrExists is returned when a row that must not change is already there.
var ErrExists = errors.New("store: already exists")

// SetEvalPick marks or unmarks a session as a candidate for an eval set.
func (s *Store) SetEvalPick(ctx context.Context, sessionID string, on bool) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if !on {
			_, err := tx.ExecContext(ctx, "DELETE FROM eval_picks WHERE session_id = ?", sessionID)
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions WHERE id = ?", sessionID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		_, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO eval_picks(session_id, picked_at) VALUES(?, ?)", sessionID, time.Now().UnixMilli())
		return err
	})
}

// CreateEvalSet stores a new set with its tasks.
func (s *Store) CreateEvalSet(ctx context.Context, set EvalSet, tasks []EvalTask) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO eval_sets(id, version, hash, created_at) VALUES(?, ?, ?, ?)",
			set.ID, set.Version, set.Hash, set.CreatedAt); err != nil {
			return err
		}
		return insertEvalTasks(ctx, tx, tasks)
	})
}

// AddEvalTasks adds tasks to an existing set.
func (s *Store) AddEvalTasks(ctx context.Context, tasks []EvalTask) error {
	return s.write(ctx, func(tx *sql.Tx) error { return insertEvalTasks(ctx, tx, tasks) })
}

func insertEvalTasks(ctx context.Context, tx *sql.Tx, tasks []EvalTask) error {
	for _, t := range tasks {
		if _, err := tx.ExecContext(ctx, `INSERT INTO eval_tasks(set_id, id, session_id, project, repo, agent, model, effort,
				session_at, start_commit, start_branch, start_exact, snapshot, active_ms, cost_usd, input_tokens, output_tokens,
				cache_read_tokens, cache_write_tokens, tool_calls, human_turns, corrections)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			t.SetID, t.ID, t.SessionID, t.Project, t.Repo, t.Agent, t.Model, t.Effort, t.SessionAt, t.StartCommit, t.StartBranch,
			t.StartExact, t.Snapshot, t.ActiveMS, t.CostUSD, t.InputTokens, t.OutputTokens, t.CacheReadTokens,
			t.CacheWriteTokens, t.ToolCalls, t.HumanTurns, t.Corrections); err != nil {
			return err
		}
	}
	return nil
}

// EvalSets returns every set, newest first.
func (s *Store) EvalSets(ctx context.Context) ([]EvalSet, error) {
	var out []EvalSet
	err := s.each(ctx, "SELECT id, version, hash, created_at FROM eval_sets ORDER BY created_at DESC, id", nil, func(sc func(...any) error) error {
		var r EvalSet
		if err := sc(&r.ID, &r.Version, &r.Hash, &r.CreatedAt); err != nil {
			return err
		}
		out = append(out, r)
		return nil
	})
	return out, err
}

// SetEvalSetVersion records which state of the files a version stands for.
func (s *Store) SetEvalSetVersion(ctx context.Context, id string, version int, hash string) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE eval_sets SET version = ?, hash = ? WHERE id = ?", version, hash, id)
		return err
	})
}

// EvalTasks returns the tasks of a set, or of every set when setID is empty.
func (s *Store) EvalTasks(ctx context.Context, setID string) ([]EvalTask, error) {
	var out []EvalTask
	err := s.each(ctx, `SELECT set_id, id, session_id, project, repo, agent, model, effort, session_at, start_commit, start_branch,
			start_exact, snapshot, active_ms, cost_usd, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
			tool_calls, human_turns, corrections, review, review_hash, reviewed_at, check_hash, check_ok, checked_at
		FROM eval_tasks WHERE ? = '' OR set_id = ? ORDER BY set_id, id`, []any{setID, setID}, func(sc func(...any) error) error {
		var t EvalTask
		if err := sc(&t.SetID, &t.ID, &t.SessionID, &t.Project, &t.Repo, &t.Agent, &t.Model, &t.Effort, &t.SessionAt, &t.StartCommit,
			&t.StartBranch, &t.StartExact, &t.Snapshot, &t.ActiveMS, &t.CostUSD, &t.InputTokens, &t.OutputTokens, &t.CacheReadTokens,
			&t.CacheWriteTokens, &t.ToolCalls, &t.HumanTurns, &t.Corrections, &t.Review, &t.ReviewHash, &t.ReviewedAt,
			&t.CheckHash, &t.CheckOK, &t.CheckedAt); err != nil {
			return err
		}
		out = append(out, t)
		return nil
	})
	return out, err
}

// SetEvalReview stores the user's review of a task for one state of its files.
func (s *Store) SetEvalReview(ctx context.Context, setID, id, review, hash string, at int64) error {
	return s.updateEvalTask(ctx, setID, id, "review = ?, review_hash = ?, reviewed_at = ?", review, hash, at)
}

// SetEvalCheck stores the outcome of validating one state of a task's files.
func (s *Store) SetEvalCheck(ctx context.Context, setID, id, hash string, ok bool, at int64) error {
	return s.updateEvalTask(ctx, setID, id, "check_hash = ?, check_ok = ?, checked_at = ?", hash, ok, at)
}

func (s *Store) updateEvalTask(ctx context.Context, setID, id, set string, args ...any) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE eval_tasks SET "+set+" WHERE set_id = ? AND id = ?", append(args, setID, id)...)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return errors.Join(err, ErrNotFound)
		}
		return nil
	})
}

// DeleteEvalTask removes one task from its set. Runs keep their own copy.
func (s *Store) DeleteEvalTask(ctx context.Context, setID, id string) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM eval_tasks WHERE set_id = ? AND id = ?", setID, id)
		return err
	})
}

// DeleteEvalSet removes a set with its tasks and runs. The usage of the runs
// stays: it is usage like any other.
func (s *Store) DeleteEvalSet(ctx context.Context, id string) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			"DELETE FROM eval_votes WHERE run_id IN (SELECT id FROM eval_runs WHERE set_id = ?)",
			"DELETE FROM eval_cells WHERE run_id IN (SELECT id FROM eval_runs WHERE set_id = ?)",
			"DELETE FROM eval_run_tasks WHERE run_id IN (SELECT id FROM eval_runs WHERE set_id = ?)",
			"DELETE FROM eval_runs WHERE set_id = ?",
			"DELETE FROM eval_tasks WHERE set_id = ?",
			"DELETE FROM eval_sets WHERE id = ?",
		} {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// CreateEvalRun stores a run with its tasks and one pending cell per task and
// contestant.
func (s *Store) CreateEvalRun(ctx context.Context, r EvalRun, tasks []EvalRunTask, contestants int) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO eval_runs(id, set_id, set_name, set_version, state, started_at, contestants,
				judge_agent, judge_model, language, max_cost_usd)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, r.ID, r.SetID, r.SetName, r.SetVersion, r.State, r.StartedAt, r.Contestants,
			r.JudgeAgent, r.JudgeModel, r.Language, r.MaxCostUSD); err != nil {
			return err
		}
		for _, t := range tasks {
			if _, err := tx.ExecContext(ctx, `INSERT INTO eval_run_tasks(run_id, task_id, seq, title, tier, session_id, approved,
					has_tests, start_commit, start_branch, start_exact, active_ms, cost_usd, tokens, tool_calls, human_turns, corrections)
				VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, r.ID, t.TaskID, t.Seq, t.Title, t.Tier, t.SessionID,
				t.Approved, t.HasTests, t.StartCommit, t.StartBranch, t.StartExact, t.ActiveMS, t.CostUSD, t.Tokens, t.ToolCalls,
				t.HumanTurns, t.Corrections); err != nil {
				return err
			}
			for i := range contestants {
				if _, err := tx.ExecContext(ctx, "INSERT INTO eval_cells(run_id, task_id, contestant, state) VALUES(?, ?, ?, 'pending')",
					r.ID, t.TaskID, i); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

const evalRunColumns = `id, set_id, set_name, set_version, state, stop_reason, error, started_at, finished_at, contestants,
	judge_agent, judge_model, language, max_cost_usd, cost_usd`

// EvalRuns returns the runs of a set, or of every set when setID is empty,
// newest first.
func (s *Store) EvalRuns(ctx context.Context, setID string) ([]EvalRun, error) {
	return s.evalRuns(ctx, "? = '' OR set_id = ?", setID, setID)
}

// EvalRun returns one run, ErrNotFound when there is none.
func (s *Store) EvalRun(ctx context.Context, id string) (EvalRun, error) {
	list, err := s.evalRuns(ctx, "id = ?", id)
	if err != nil {
		return EvalRun{}, err
	}
	if len(list) == 0 {
		return EvalRun{}, ErrNotFound
	}
	return list[0], nil
}

func (s *Store) evalRuns(ctx context.Context, where string, args ...any) ([]EvalRun, error) {
	var out []EvalRun
	err := s.each(ctx, "SELECT "+evalRunColumns+" FROM eval_runs WHERE "+where+" ORDER BY started_at DESC, id DESC", args,
		func(sc func(...any) error) error {
			var r EvalRun
			if err := sc(&r.ID, &r.SetID, &r.SetName, &r.SetVersion, &r.State, &r.StopReason, &r.Error, &r.StartedAt, &r.FinishedAt,
				&r.Contestants, &r.JudgeAgent, &r.JudgeModel, &r.Language, &r.MaxCostUSD, &r.CostUSD); err != nil {
				return err
			}
			out = append(out, r)
			return nil
		})
	return out, err
}

// UpdateEvalRun stores what changes while a run goes on: its state, cap, cost
// and end.
func (s *Store) UpdateEvalRun(ctx context.Context, r EvalRun) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE eval_runs SET state = ?, stop_reason = ?, error = ?, finished_at = ?, max_cost_usd = ?,
			cost_usd = ? WHERE id = ?`, r.State, r.StopReason, r.Error, r.FinishedAt, r.MaxCostUSD, r.CostUSD, r.ID)
		return err
	})
}

// InterruptEvalRuns marks the runs a previous process left behind.
func (s *Store) InterruptEvalRuns(ctx context.Context, at int64) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE eval_cells SET state = 'pending', started_at = 0 WHERE state = 'running'`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE eval_runs SET state = 'interrupted', finished_at = ? WHERE state = 'running'", at)
		return err
	})
}

// EvalRunTasks returns the tasks of a run in the order they were run.
func (s *Store) EvalRunTasks(ctx context.Context, runID string) ([]EvalRunTask, error) {
	var out []EvalRunTask
	err := s.each(ctx, `SELECT run_id, task_id, seq, title, tier, session_id, approved, has_tests, start_commit, start_branch, start_exact,
			active_ms, cost_usd, tokens, tool_calls, human_turns, corrections
		FROM eval_run_tasks WHERE run_id = ? ORDER BY seq`, []any{runID}, func(sc func(...any) error) error {
		var t EvalRunTask
		if err := sc(&t.RunID, &t.TaskID, &t.Seq, &t.Title, &t.Tier, &t.SessionID, &t.Approved, &t.HasTests, &t.StartCommit,
			&t.StartBranch, &t.StartExact, &t.ActiveMS, &t.CostUSD, &t.Tokens, &t.ToolCalls, &t.HumanTurns, &t.Corrections); err != nil {
			return err
		}
		out = append(out, t)
		return nil
	})
	return out, err
}

// EvalCells returns the cells of a run, or of every run when runID is empty.
func (s *Store) EvalCells(ctx context.Context, runID string) ([]EvalCell, error) {
	var out []EvalCell
	err := s.each(ctx, `SELECT run_id, task_id, contestant, state, fail, tests, started_at, duration_ms, ttft_ms, tool_calls, tokens,
			cost_usd, files, lines_added, lines_removed
		FROM eval_cells WHERE ? = '' OR run_id = ? ORDER BY run_id, task_id, contestant`, []any{runID, runID}, func(sc func(...any) error) error {
		var c EvalCell
		if err := sc(&c.RunID, &c.TaskID, &c.Contestant, &c.State, &c.Fail, &c.Tests, &c.StartedAt, &c.DurationMS, &c.TTFTMS,
			&c.ToolCalls, &c.Tokens, &c.CostUSD, &c.Files, &c.LinesAdded, &c.LinesRemoved); err != nil {
			return err
		}
		out = append(out, c)
		return nil
	})
	return out, err
}

// SaveEvalCell stores the state of one cell.
func (s *Store) SaveEvalCell(ctx context.Context, c EvalCell) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE eval_cells SET state = ?, fail = ?, tests = ?, started_at = ?, duration_ms = ?, ttft_ms = ?,
				tool_calls = ?, tokens = ?, cost_usd = ?, files = ?, lines_added = ?, lines_removed = ?
			WHERE run_id = ? AND task_id = ? AND contestant = ?`, c.State, c.Fail, c.Tests, c.StartedAt, c.DurationMS, c.TTFTMS,
			c.ToolCalls, c.Tokens, c.CostUSD, c.Files, c.LinesAdded, c.LinesRemoved, c.RunID, c.TaskID, c.Contestant)
		return err
	})
}

// EvalVotes returns the votes of a run.
func (s *Store) EvalVotes(ctx context.Context, runID string) ([]EvalVote, error) {
	var out []EvalVote
	err := s.each(ctx, "SELECT run_id, task_id, contestant, voter, winner, created_at FROM eval_votes WHERE run_id = ?", []any{runID},
		func(sc func(...any) error) error {
			var v EvalVote
			if err := sc(&v.RunID, &v.TaskID, &v.Contestant, &v.Voter, &v.Winner, &v.CreatedAt); err != nil {
				return err
			}
			out = append(out, v)
			return nil
		})
	return out, err
}

// AddEvalVote stores a vote. A vote is final: a second one for the same
// comparison by the same voter returns ErrExists.
func (s *Store) AddEvalVote(ctx context.Context, v EvalVote) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO eval_votes(run_id, task_id, contestant, voter, winner, created_at)
			VALUES(?, ?, ?, ?, ?, ?)`, v.RunID, v.TaskID, v.Contestant, v.Voter, v.Winner, v.CreatedAt)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return errors.Join(err, ErrExists)
		}
		return nil
	})
}
