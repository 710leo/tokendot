// Package insight is the optional model analysis: it has the user's own agent
// command line read a small sample of sessions and writes the weekly report.
//
// Nothing here runs unless the user turned it on. The types in this file are
// also JSON bodies of the HTTP API, so their json tags are a contract.
package insight

// Behavior IDs: what the model looks for in one session. Each gets a Mark.
const (
	BehaviorStatesGoal      = "states_goal"            // the opening prompt says what is wanted
	BehaviorGivesScope      = "gives_scope"            // it gives scope and constraints
	BehaviorGivesDoneCrit   = "gives_done_criteria"    // it says what counts as done
	BehaviorGivesExample    = "gives_example"          // it gives an example or a reference to follow
	BehaviorAlignsFirst     = "aligns_first"           // a large task is agreed on before work starts
	BehaviorPointsContext   = "points_missing_context" // the user supplies context the agent lacked
	BehaviorQuestions       = "questions_reasoning"    // the user pushes back on the agent's reasoning or plan
	BehaviorVerifiesClaims  = "verifies_claims"        // the user checks a key claim or asks the agent to verify
	BehaviorIterates        = "iterates"               // the user refines the result instead of taking the first version
	BehaviorClosesLoop      = "closes_loop"            // someone looks at the result after the agent finishes
	BehaviorWritesDownRules = "writes_down_rules"      // a repeated instruction is turned into a rule, skill or memory
)

// Marks.
const (
	MarkDone    = "done"
	MarkPartial = "partial"
	MarkNot     = "not"
	MarkNA      = "na" // does not apply to this session
)

// Dimension IDs, the eight rows of the report.
const (
	DimPrompting = "prompting"
	DimContext   = "context"
	DimTooling   = "tooling"
	DimIteration = "iteration"
	DimWorkflow  = "workflow"
	DimQuality   = "quality"
	DimKnowledge = "knowledge"
	DimAutonomy  = "autonomy"
)

// Verdicts for a dimension, from best to worst.
const (
	VerdictOK       = "ok"        // no systematic problem found
	VerdictOneHabit = "one_habit" // mature, with one habit worth changing
	VerdictWeak     = "weak"      // a clear weak spot
	VerdictCostly   = "costly"    // a weak spot that caused visible rework or cost this period
)

// Review is the structured reading of one session.
type Review struct {
	SessionID string `json:"session_id"`
	Task      string `json:"task"` // one sentence
	// Outcome: first_try | minor_fixes | rework | abandoned | unclear
	Outcome string `json:"outcome"`
	// ReworkCause: spec_unclear | model_error | environment | user_changed_mind | none
	ReworkCause string `json:"rework_cause"`
	// Verification: agent_ran | on_request | none | not_applicable
	Verification string                  `json:"verification"`
	Behaviors    map[string]BehaviorMark `json:"behaviors"`
}

// BehaviorMark is the judgment on one behavior in one session.
type BehaviorMark struct {
	Mark string `json:"mark"`
	// Quote is a short excerpt of the user's own words that the judgment
	// rests on, at most 120 characters; empty for "not" and "na".
	Quote string `json:"quote"`
}

// Report is one weekly report.
type Report struct {
	ID        string `json:"id"`
	From      int64  `json:"from"`
	To        int64  `json:"to"`
	CreatedAt int64  `json:"created_at"`
	Language  string `json:"language"` // one of Languages: the language of the model-written text
	// Eligible is how many sessions qualified for sampling, Sampled how many were read.
	Eligible int `json:"eligible"`
	Sampled  int `json:"sampled"`
	// FailedReviews is how many sampled sessions could not be read by the model.
	FailedReviews int    `json:"failed_reviews"`
	Reviewer      string `json:"reviewer"` // "<agent>/<model>" of the synthesis call
	// Highlights are the three things most worth knowing, written by the model.
	Highlights  []string       `json:"highlights"`
	Autonomy    Autonomy       `json:"autonomy"`
	Dimensions  []Dimension    `json:"dimensions"` // always eight, in the order of the Dim* constants
	Suggestions []Suggestion   `json:"suggestions"`
	Outcomes    map[string]int `json:"outcomes"` // Review.Outcome -> sessions
	Usage       RunUsage       `json:"usage"`
}

// Autonomy is the level label and the measured numbers behind it.
type Autonomy struct {
	Level   int          `json:"level"` // 1 to 5
	Metrics []RuleMetric `json:"metrics"`
}

// Dimension is one row of the report.
type Dimension struct {
	ID      string `json:"id"`
	Verdict string `json:"verdict"`
	Reason  string `json:"reason"` // one sentence, written by the model
	// Metrics are computed from the data, not by the model.
	Metrics   []RuleMetric   `json:"metrics"`
	Behaviors []BehaviorStat `json:"behaviors"`
}

// RuleMetric is a measured number for this period and the one before.
type RuleMetric struct {
	ID       string   `json:"id"`
	Unit     string   `json:"unit"` // count | percent | ms | usd
	Current  *float64 `json:"current"`
	Previous *float64 `json:"previous"`
}

// BehaviorStat is one behavior across the sampled sessions.
type BehaviorStat struct {
	ID         string        `json:"id"`
	Marks      []SessionMark `json:"marks"` // one per sampled session, in sampling order
	Done       int           `json:"done"`
	Applicable int           `json:"applicable"` // sampled sessions minus those marked "na"
	// PrevDone and PrevApplicable come from the previous report, when there is one.
	PrevDone       *int `json:"prev_done"`
	PrevApplicable *int `json:"prev_applicable"`
}

// SessionMark is one dot of a behavior strip.
type SessionMark struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
	Mark      string `json:"mark"`
	Quote     string `json:"quote"`
}

// Suggestion is one thing to change, with the metric that will show whether it helped.
type Suggestion struct {
	Text      string `json:"text"`      // written by the model
	Dimension string `json:"dimension"` // a Dim* constant
	Metric    string `json:"metric"`    // a RuleMetric ID or a behavior ID to recheck next period
}

// RunUsage is what the analysis itself consumed.
type RunUsage struct {
	Calls        int     `json:"calls"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
}

// Run states.
const (
	RunRunning   = "running"
	RunDone      = "done"
	RunFailed    = "failed"
	RunCancelled = "cancelled"
)

// Run is the progress of generating one report.
type Run struct {
	ID       string `json:"id"`
	State    string `json:"state"`
	Step     string `json:"step"` // sampling | reviewing | writing
	Done     int    `json:"done"` // sessions read so far
	Total    int    `json:"total"`
	Error    string `json:"error"`
	ReportID string `json:"report_id"` // set when State is done
}

// AgentCLI says whether an agent's command line can be used, and what the
// settings page offers for it. The choices are filled in by Status only.
type AgentCLI struct {
	Agent   string `json:"agent"`
	Found   bool   `json:"found"`
	Path    string `json:"path"`
	Version string `json:"version"`
	// Models are the command line's aliases, then the models this agent ran
	// in the last 90 days, most used first.
	Models []string `json:"models"`
	// DefaultModel is what an empty model setting uses; "" when unknown.
	DefaultModel string `json:"default_model"`
	// Efforts are the reasoning efforts the command line accepts.
	Efforts []string `json:"efforts"`
	// DefaultEffort is the command line's own setting; "" when unknown.
	DefaultEffort string `json:"default_effort"`
}

// Estimate is what the next run would send.
type Estimate struct {
	Eligible int `json:"eligible"`
	Sampled  int `json:"sampled"`
	Cached   int `json:"cached"` // sampled sessions that already have a current review
	Calls    int `json:"calls"`  // model calls the run would make
	// InputTokens is a rough estimate from the size of the digests.
	InputTokens int64 `json:"input_tokens"`
}

// Status is the state of the model analysis.
type Status struct {
	Enabled  bool       `json:"enabled"`
	CLIs     []AgentCLI `json:"clis"`
	Run      *Run       `json:"run"` // the current or most recent run; nil when there was none
	Estimate Estimate   `json:"estimate"`
	Consent  Consent    `json:"consent"`
	Stored   Stored     `json:"stored"`
}

// Consent tells whether the user confirmed where the next run sends the
// summaries. A run starts only when OK is true.
type Consent struct {
	OK bool `json:"ok"`
	// Recipient is the command line the next run sends through: "codex" or
	// "claude". Its vendor receives the summaries.
	Recipient string `json:"recipient"`
	// Scope is what the next run reads: ScopeAll or ScopeSample.
	Scope string `json:"scope"`
}

// Stored counts the model analysis results kept on this machine.
type Stored struct {
	Reviews int `json:"reviews"`
	Reports int `json:"reports"`
}

// Preview lists every session the next run would read and shows exactly
// what would be sent for one of them.
type Preview struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
	Agent     string `json:"agent"`
	// Recipient is the agent command line the digest would go through.
	Recipient string `json:"recipient"`
	Digest    string `json:"digest"`   // the redacted text, verbatim
	Redacted  int    `json:"redacted"` // how many secret-looking strings were masked
	// Scope is what the run reads: ScopeAll or ScopeSample.
	Scope string `json:"scope"`
	// Sessions are all the sessions the run would read, in reading order.
	Sessions []PreviewSession `json:"sessions"`
}

// PreviewSession is one session the next run would read.
type PreviewSession struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
	Agent     string `json:"agent"`
	Project   string `json:"project"`
	// Chars is the length of its summary in characters.
	Chars int `json:"chars"`
	// Cached is true when a current review exists: the run reuses it and
	// does not send this summary again.
	Cached bool `json:"cached"`
}
