// Package evals compares models on the user's own work.
//
// It has two halves. The first reads only what is already stored: it sorts the
// recent sessions into three difficulty tiers and compares, per tier, the
// models that did them. The second re-runs: an eval set is a folder of tasks
// taken from past sessions, each a snapshot of the repository before the work,
// a request and a way to check the result, and a run has every contestant do
// every task from the same snapshot.
//
// Nothing is re-run until the user turned that on in the interface. The types
// in this file are JSON bodies of the HTTP API and of the command line's
// --json output, so their json tags are a contract; SchemaVersion changes when
// a field changes its meaning or goes away.
package evals

// SchemaVersion is the version of the JSON shapes below.
const SchemaVersion = 1

// Tiers: how difficult a session was, relative to the user's other sessions
// of the same period.
const (
	TierEasy   = "easy"
	TierMedium = "medium"
	TierHard   = "hard"
)

// Tiers lists the tiers from the hardest down, the order of every table.
var Tiers = []string{TierHard, TierMedium, TierEasy}

// Session is one top-level session a person started that changed files, with
// its subagents folded in.
type Session struct {
	ID        string `json:"id"`
	Agent     string `json:"agent"`
	Title     string `json:"title"`
	ProjectID int64  `json:"project_id"`
	Project   string `json:"project"`
	Model     string `json:"model"`  // the main thread's model with the highest cost
	Effort    string `json:"effort"` // the effort most of its requests used; "" when not recorded
	Tier      string `json:"tier"`
	StartedAt int64  `json:"started_at"`
	LastAt    int64  `json:"last_at"`
	// ActiveMS is the sum of the turns' durations, from the prompt to the end
	// of the answer. It holds time that nobody worked in; WorkedMS is what is
	// left without the waiting and the suspected hangs, and is the time to
	// compare.
	ActiveMS int64     `json:"active_ms"`
	WorkedMS int64     `json:"worked_ms"`
	Time     TimeSplit `json:"time"`
	// CostUSD is null when no request of the session has a price. With
	// UnpricedRequests above 0 it is less than the real cost.
	CostUSD          *float64 `json:"cost_usd"`
	UnpricedRequests int      `json:"unpriced_requests"`
	Tokens           int64    `json:"tokens"`
	HumanTurns       int      `json:"human_turns"`
	ToolCalls        int      `json:"tool_calls"`
	LinesChanged     int      `json:"lines_changed"`
	// Size is small up to 50 changed lines, medium up to 400, else large, and
	// "" when the lines are not known.
	Size string `json:"size"`
	// Languages are those of the changed files, the most edited first; docs
	// and config, which are no languages, come last.
	Languages  []string `json:"languages"`
	Commits    int      `json:"commits"`
	Interrupts int      `json:"interrupts"`
	// Corrections counts how often the user had to step in again: the
	// interruptions, plus the prompts after the first change to a file that
	// made the agent change files once more.
	Corrections int `json:"corrections"`
	// Outcome is the model analysis' reading of the session, "" when it was
	// not read: first_try | minor_fixes | rework | abandoned | unclear.
	Outcome string `json:"outcome"`
	Picked  bool   `json:"picked"` // the user marked it as a candidate for an eval set

	kind, root, cwd, file string // of the project and the session file
	tokens                tokens
	out                   string // why it is not a task, "" when it is
}

func (s *Session) addCost(v float64) {
	if s.CostUSD == nil {
		s.CostUSD = new(float64)
	}
	*s.CostUSD += v
}

// cost is the cost as far as it is known.
func (s *Session) cost() float64 {
	if s.CostUSD == nil {
		return 0
	}
	return *s.CostUSD
}

// priced is whether the cost holds every request.
func (s *Session) priced() bool { return s.CostUSD != nil && s.UnpricedRequests == 0 }

// language is the main one, "" when no file name was recorded.
func (s *Session) language() string {
	if len(s.Languages) == 0 {
		return ""
	}
	return s.Languages[0]
}

// tokens is a session's use by class, to price it with another model.
type tokens struct{ input, output, cacheRead, cacheWrite int64 }

// Coverage says how much of the use in a period a result is about. A session
// counts in the period it started in, with everything it cost.
type Coverage struct {
	Sessions    int     `json:"sessions"` // the tasks in the result
	CostUSD     float64 `json:"cost_usd"`
	AllSessions int     `json:"all_sessions"` // tasks or not
	AllCostUSD  float64 `json:"all_cost_usd"`
	// UnpricedRequests have no price: the costs here are too low by theirs.
	UnpricedRequests int        `json:"unpriced_requests"`
	Excluded         []Excluded `json:"excluded"`
}

// Excluded is a group of sessions that are not in a result, with the reason:
// no_changes (a question), automated, empty, or filtered.
type Excluded struct {
	Reason   string  `json:"reason"`
	Sessions int     `json:"sessions"`
	CostUSD  float64 `json:"cost_usd"`
}

// SessionList is the body of GET /evals/sessions.
type SessionList struct {
	SchemaVersion int       `json:"schema_version"`
	From          int64     `json:"from"`
	To            int64     `json:"to"`
	Days          int       `json:"days"`
	Coverage      Coverage  `json:"coverage"`
	Total         int       `json:"total"` // Items may hold only the first of them
	Items         []Session `json:"items"`
}

// SessionDetail is the body of GET /evals/sessions/{id}: one session with what
// the user asked in it, and what a task made from it would start from.
type SessionDetail struct {
	SchemaVersion int `json:"schema_version"`
	Candidate
	// Turns are the user's own turns, in order, or all of them when a script
	// drove the session. Their text is read from the agent's file and masked;
	// it is empty when that file is gone.
	Turns []SessionTurn `json:"turns"`
}

// SessionTurn is one thing the user asked for and what came of it.
type SessionTurn struct {
	StartedAt  int64     `json:"started_at"`
	DurationMS int64     `json:"duration_ms"`
	Time       TimeSplit `json:"time"`
	// CostUSD is what the session spent from this turn to the next one here,
	// subagents included. It is null when none of it has a price.
	CostUSD   *float64 `json:"cost_usd"`
	Tokens    int64    `json:"tokens"`
	ToolCalls int      `json:"tool_calls"`
	Prompt    string   `json:"prompt"`
	Reply     string   `json:"reply"` // the end of the turn
	Truncated bool     `json:"truncated"`
}

// History is the body of GET /evals/history: what the sessions of a period
// looked like, grouped. The groups did different tasks, so a difference
// between two of them is a correlation and not the effect of the model.
type History struct {
	SchemaVersion int          `json:"schema_version"`
	From          int64        `json:"from"`
	To            int64        `json:"to"`
	Days          int          `json:"days"`
	By            []string     `json:"by"`
	Coverage      Coverage     `json:"coverage"`
	Sessions      int          `json:"sessions"`
	Rows          []HistoryRow `json:"rows"`
}

// HistoryRow is one group. The fields not grouped by are empty.
type HistoryRow struct {
	Size     string `json:"size"`
	Tier     string `json:"tier"`
	Language string `json:"language"` // the main one
	Agent    string `json:"agent"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
	Project  string `json:"project"`
	Sessions int    `json:"sessions"`
	// Few is true when the group is too small to read anything into.
	Few bool `json:"few"`
	// Reviewed is how many of the sessions the model analysis read; FirstTry
	// and Rework are counts among those.
	Reviewed        int     `json:"reviewed"`
	FirstTry        int     `json:"first_try"`
	Rework          int     `json:"rework"`
	CorrectionsMean float64 `json:"corrections_mean"`
	ActiveMSMedian  int64   `json:"active_ms_median"`
	WorkedMSMedian  int64   `json:"worked_ms_median"`
	// CostUSDMedian is over the Priced sessions, in which every request has a
	// price; it is null without any.
	CostUSDMedian     *float64 `json:"cost_usd_median"`
	Priced            int      `json:"priced"`
	UnpricedRequests  int      `json:"unpriced_requests"`
	TokensMedian      int64    `json:"tokens_median"`
	ToolCallsMedian   int      `json:"tool_calls_median"`
	CostUSDTotal      float64  `json:"cost_usd_total"`
	LinesChangedTotal int      `json:"lines_changed_total"`
}

// Reasons why a session cannot become a task.
const (
	WhyAgent       = "agent"        // only Claude Code and Codex sessions can be re-run
	WhyNoRepo      = "no_repo"      // the work was not in a git repository
	WhyRepoGone    = "repo_gone"    // the repository is not there any more
	WhyFileGone    = "file_gone"    // the agent deleted the session file
	WhyNoStart     = "no_start"     // the commit it began from cannot be found
	WhyNoReference = "no_reference" // no commit followed, so there is no reference answer
	WhyDirtyStart  = "dirty_start"  // it began from changes that were never committed
	WhyTooLarge    = "too_large"    // the snapshot or the reference is too large
	WhyNoTask      = "no_task"      // a question or an automated session, so there is nothing to repeat
)

// Candidate is a session that could become a task, or the reason why not.
type Candidate struct {
	Session
	Usable bool   `json:"usable"`
	Why    string `json:"why"` // a Why* constant, "" when usable
	// External is true when the session also acted outside the repository, for
	// example by deploying. A task can ask only for the part inside.
	External  bool       `json:"external"`
	Start     *Start     `json:"start"`
	Reference *Reference `json:"reference"`
}

// Start is the commit a task begins from.
type Start struct {
	Commit string `json:"commit"`
	Branch string `json:"branch"`
	// Exact is true when the agent recorded the commit, false when it was
	// worked out from the session's own commits, or the branch and the time.
	Exact bool `json:"exact"`
}

// Reference is what the user committed at the end.
type Reference struct {
	Commit  string `json:"commit"`
	Commits int    `json:"commits"`
	// Others is how many of the commits the session did not make itself: the
	// reference may then hold work that was not part of the task.
	Others       int      `json:"others"`
	Files        int      `json:"files"`
	LinesAdded   int      `json:"lines_added"`
	LinesRemoved int      `json:"lines_removed"`
	TestFiles    []string `json:"test_files"`
}

// CandidateList is the body of GET /evals/candidates.
type CandidateList struct {
	SchemaVersion int            `json:"schema_version"`
	Days          int            `json:"days"`
	Usable        map[string]int `json:"usable"`   // tier -> usable sessions
	Excluded      map[string]int `json:"excluded"` // Why* -> sessions
	Items         []Candidate    `json:"items"`
}

// Review states of a task.
const (
	ReviewPending  = "pending"
	ReviewApproved = "approved"
	ReviewRejected = "rejected"
)

// Check codes. The first group stops a task from being run, the second only
// informs.
const (
	CheckFormat       = "format"         // task.toml or instruction.md is missing or unusable
	CheckSnapshot     = "snapshot"       // the snapshot is missing or was changed
	CheckLeak         = "leak"           // the instruction names something only the reference has
	CheckPrepare      = "prepare"        // the prepare command failed
	CheckTestsAtStart = "tests_at_start" // the tests already pass before any work
	CheckTestsOnRef   = "tests_on_ref"   // the tests fail on the reference answer

	CheckNoTests    = "no_tests"      // only the model and the user judge this task
	CheckNoTestFile = "no_test_files" // the reference changed no test files
)

// Check is one result of validating a task.
type Check struct {
	Code   string `json:"code"`
	OK     bool   `json:"ok"`
	Warn   bool   `json:"warn"`   // not OK, but does not stop a run
	Detail string `json:"detail"` // names, or the end of a command's output
}

// Task is one task of an eval set.
type Task struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Tier       string  `json:"tier"`
	SessionID  string  `json:"session_id"`
	Project    string  `json:"project"`
	Agent      string  `json:"agent"`
	Model      string  `json:"model"`
	Effort     string  `json:"effort"`
	StartedAt  int64   `json:"started_at"` // of the source session
	Start      Start   `json:"start"`
	HasTests   bool    `json:"has_tests"`
	Review     string  `json:"review"`
	Reason     string  `json:"reason"` // why the user rejected it
	Checked    bool    `json:"checked"`
	Valid      bool    `json:"valid"`
	Checks     []Check `json:"checks"`
	Dir        string  `json:"dir"`
	ReviewedAt int64   `json:"reviewed_at"`
	// Original is what the source session took. It takes no part in a verdict.
	Original Original `json:"original"`
}

// Original is what the source session of a task took.
type Original struct {
	// ActiveMS leaves out the time that waited for the user, as WorkedMS of a
	// Session does. A contestant never waits.
	ActiveMS    int64   `json:"active_ms"`
	CostUSD     float64 `json:"cost_usd"`
	Tokens      int64   `json:"tokens"`
	ToolCalls   int     `json:"tool_calls"`
	HumanTurns  int     `json:"human_turns"`
	Corrections int     `json:"corrections"`
}

// TaskText is what the review page shows of a task besides Task.
type TaskText struct {
	Task
	Instruction  string   `json:"instruction"`
	FailureModes []string `json:"failure_modes"`
	Prepare      string   `json:"prepare"`
	TestScript   string   `json:"test_script"`
	TestFiles    []string `json:"test_files"`
	// Prompts are the user's own prompts in the source session, masked. Empty
	// when the session file is gone.
	Prompts   []string `json:"prompts"`
	Reference string   `json:"reference"` // the reference diff
	Truncated bool     `json:"truncated"` // the diff is longer than what is shown
}

// Set is one eval set.
type Set struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Version goes up when the tasks changed after they were run.
	Version   int            `json:"version"`
	CreatedAt int64          `json:"created_at"`
	CreatedBy string         `json:"created_by"` // the agent that made it, as it named itself
	Dir       string         `json:"dir"`
	Tasks     []Task         `json:"tasks"`
	Tiers     map[string]int `json:"tiers"`
	Approved  int            `json:"approved"`
	Rejected  int            `json:"rejected"`
	Valid     int            `json:"valid"`
	LastRun   string         `json:"last_run"` // the newest run's ID, "" when there is none
	Bytes     int64          `json:"bytes"`
}

// Contestant is what is compared: a command line, a model and an effort.
type Contestant struct {
	Agent   string `json:"agent"` // claude-code | codex
	Model   string `json:"model"`
	Effort  string `json:"effort"` // "" leaves the command line's own setting
	Version string `json:"version"`
}

// Run states.
const (
	RunRunning     = "running"
	RunDone        = "done"
	RunStopped     = "stopped"     // the cost cap or a plan limit ended it early
	RunPaused      = "paused"      // the user let the running tasks finish and started no more
	RunCancelled   = "cancelled"   // the user stopped it at once
	RunInterrupted = "interrupted" // TokenDot quit while it ran
	RunFailed      = "failed"
)

// Why a run stopped before its last task.
const (
	StopBudget    = "budget"
	StopRateLimit = "rate_limit"
)

// Run is one run of an eval set.
type Run struct {
	ID          string       `json:"id"`
	SetID       string       `json:"set_id"`
	SetName     string       `json:"set_name"`
	SetVersion  int          `json:"set_version"`
	State       string       `json:"state"`
	StopReason  string       `json:"stop_reason"`
	Error       string       `json:"error"`
	StartedAt   int64        `json:"started_at"`
	FinishedAt  int64        `json:"finished_at"`
	Contestants []Contestant `json:"contestants"` // the first is the baseline
	Judge       string       `json:"judge"`       // "<agent>/<model>", "" when no model judges
	Tasks       int          `json:"tasks"`
	Unreviewed  int          `json:"unreviewed"` // tasks the user had not approved
	Cells       int          `json:"cells"`
	Done        int          `json:"done"` // cells that ended, failed ones included
	Failed      int          `json:"failed"`
	MaxCostUSD  float64      `json:"max_cost_usd"`
	CostUSD     float64      `json:"cost_usd"`
}

// Cell states.
const (
	CellPending = "pending"
	CellRunning = "running"
	CellDone    = "done"
	CellFailed  = "failed" // the run failed, which says nothing about the model
)

// Why a cell failed.
const (
	FailTimeout   = "timeout"
	FailRateLimit = "rate_limit"
	FailBudget    = "budget"
	FailCLI       = "cli"
	FailSetup     = "setup"
	FailTests     = "tests" // the test script could not be run
)

// Test results.
const (
	TestPass = "pass"
	TestFail = "fail"
	TestNone = "none"
)

// Cell is one contestant doing one task.
type Cell struct {
	Contestant   int      `json:"contestant"` // index into Run.Contestants
	State        string   `json:"state"`
	Fail         string   `json:"fail"`
	Tests        string   `json:"tests"`
	StartedAt    int64    `json:"started_at"`
	DurationMS   int64    `json:"duration_ms"`
	TTFTMS       *int64   `json:"ttft_ms"` // median over its requests; nil when the command line does not tell
	ToolCalls    int      `json:"tool_calls"`
	Tokens       int64    `json:"tokens"`
	CostUSD      *float64 `json:"cost_usd"`
	Files        int      `json:"files"`
	LinesAdded   int      `json:"lines_added"`
	LinesRemoved int      `json:"lines_removed"`
}

// Winners of a comparison, from the candidate's side.
const (
	WinCandidate = "candidate"
	WinBaseline  = "baseline"
	WinTie       = "tie"
	WinNone      = "none" // the user found neither usable
)

// What decided a comparison.
const (
	ByTests = "tests"
	ByHuman = "human"
	ByJudge = "judge"
)

// Pair compares one candidate with the baseline on one task.
type Pair struct {
	Candidate int    `json:"candidate"` // index into Run.Contestants
	Judge     string `json:"judge"`     // a Win* constant, "" when no model judged
	Human     string `json:"human"`     // "" until the user voted
	Overall   string `json:"overall"`   // "" when nothing can tell yet
	By        string `json:"by"`
}

// Flags on a task's results.
const (
	FlagTooEasy = "too_easy" // everyone passed with few steps
	FlagSuspect = "suspect"  // nobody passed: the task itself may be wrong
)

// ResultRow is one task's results.
type ResultRow struct {
	TaskID    string   `json:"task_id"`
	Title     string   `json:"title"`
	Tier      string   `json:"tier"`
	SessionID string   `json:"session_id"`
	Approved  bool     `json:"approved"`
	HasTests  bool     `json:"has_tests"`
	Flag      string   `json:"flag"`
	Cells     []Cell   `json:"cells"`
	Pairs     []Pair   `json:"pairs"`
	Original  Original `json:"original"`
}

// Verdicts on one tier.
const (
	VerdictBetter   = "better"
	VerdictWorse    = "worse"
	VerdictTradeoff = "tradeoff"
	VerdictSame     = "same"
	VerdictFew      = "few" // too few judged tasks to say
)

// Comparison is one candidate against the baseline.
type Comparison struct {
	Candidate int          `json:"candidate"`
	Tiers     []TierResult `json:"tiers"`
	// Agreed of Voted is how often the user and the judging model agreed.
	Voted  int `json:"voted"`
	Agreed int `json:"agreed"`
	// JudgeDoubtful is true when they disagreed too often to rely on the model.
	JudgeDoubtful bool `json:"judge_doubtful"`
}

// TierResult is one tier's row. Medians are over the tasks both finished.
type TierResult struct {
	Tier          string  `json:"tier"`
	Tasks         int     `json:"tasks"`    // tasks of the tier in the run
	Compared      int     `json:"compared"` // tasks both contestants finished
	Verdict       string  `json:"verdict"`
	WithTests     int     `json:"with_tests"`
	PassBaseline  int     `json:"pass_baseline"`
	PassCandidate int     `json:"pass_candidate"`
	Wins          int     `json:"wins"` // overall, from the candidate's side
	Ties          int     `json:"ties"`
	Losses        int     `json:"losses"`
	MSBaseline    int64   `json:"ms_baseline"`
	MSCandidate   int64   `json:"ms_candidate"`
	CostBaseline  float64 `json:"cost_baseline"`
	CostCandidate float64 `json:"cost_candidate"`
	// CostKnown is false when a model has no price.
	CostKnown bool `json:"cost_known"`
}

// Results is the body of GET /evals/runs/{id}.
type Results struct {
	SchemaVersion int          `json:"schema_version"`
	Run           Run          `json:"run"`
	Comparisons   []Comparison `json:"comparisons"`
	Rows          []ResultRow  `json:"rows"`
	// BlindLeft is how many comparisons the user could still vote on.
	BlindLeft int `json:"blind_left"`
}

// Answer is one version of a task's change, as the task page shows it.
type Answer struct {
	Diff      string `json:"diff"` // against the start
	Truncated bool   `json:"truncated"`
	Tests     string `json:"tests"` // the end of the test output
	Error     string `json:"error"` // what the command line said when the cell failed
}

// JudgeNote is the judging model's reading of one comparison.
type JudgeNote struct {
	Candidate int      `json:"candidate"`
	Agree     bool     `json:"agree"` // both orders gave the same answer
	Reasons   []string `json:"reasons"`
}

// TaskResult is the body of GET /evals/runs/{id}/tasks/{task}.
type TaskResult struct {
	Run          Run         `json:"run"`
	Row          ResultRow   `json:"row"`
	Instruction  string      `json:"instruction"`
	FailureModes []string    `json:"failure_modes"`
	Start        Start       `json:"start"`
	Reference    Answer      `json:"reference"`
	Answers      []Answer    `json:"answers"` // by contestant
	VsReference  []Answer    `json:"vs_reference"`
	Notes        []JudgeNote `json:"notes"`
}

// Estimate is what a run would take. It scales what the source sessions took.
type Estimate struct {
	Tasks       int              `json:"tasks"`
	Cells       int              `json:"cells"`
	CostUSD     float64          `json:"cost_usd"`
	DurationMS  int64            `json:"duration_ms"`
	MaxCostUSD  float64          `json:"max_cost_usd"` // the suggested cap
	Judge       string           `json:"judge"`
	Unpriced    bool             `json:"unpriced"`   // a model has no price, so the cost is too low
	Unreviewed  int              `json:"unreviewed"` // tasks the user has not approved
	Skipped     int              `json:"skipped"`    // tasks the user rejected
	Invalid     int              `json:"invalid"`    // tasks that did not pass validation
	Contestants []ContestantCost `json:"contestants"`
}

// ContestantCost is one contestant's part of an estimate.
type ContestantCost struct {
	Contestant
	CostUSD float64 `json:"cost_usd"`
}

// CLI is an agent command line that can take part.
type CLI struct {
	Agent   string   `json:"agent"`
	Found   bool     `json:"found"`
	Version string   `json:"version"`
	Models  []string `json:"models"`
	Efforts []string `json:"efforts"`
}

// Status is the body of GET /evals/status.
type Status struct {
	SchemaVersion int  `json:"schema_version"`
	Enabled       bool `json:"enabled"`
	// Recipients are the command lines the user agreed to; Missing are those
	// installed since, which need a new confirmation before they take part.
	Recipients []string `json:"recipients"`
	Missing    []string `json:"missing"`
	CLIs       []CLI    `json:"clis"`
	// Baseline is the command line and model the user worked with most in the
	// last 30 days, nil when neither command line was used.
	Baseline *Contestant `json:"baseline"`
	Run      *Run        `json:"run"` // the run in progress
	Sets     int         `json:"sets"`
	Runs     int         `json:"runs"`
	Dir      string      `json:"dir"`
	Bytes    int64       `json:"bytes"`
}

// Blind is one comparison put to the user without saying who did which.
type Blind struct {
	TaskID      string `json:"task_id"`
	Candidate   int    `json:"candidate"`
	Title       string `json:"title"`
	Tier        string `json:"tier"`
	Instruction string `json:"instruction"`
	A           Answer `json:"a"`
	B           Answer `json:"b"`
	Position    int    `json:"position"` // 1-based, over all comparisons of the run
	Total       int    `json:"total"`
}

// Choices of a blind vote.
const (
	ChoiceA    = "a"
	ChoiceB    = "b"
	ChoiceTie  = "tie"
	ChoiceNone = "none"
)

// Reveal says who was A and who was B, once the vote is in.
type Reveal struct {
	A int `json:"a"` // index into Run.Contestants
	B int `json:"b"`
}
