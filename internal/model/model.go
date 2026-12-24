// Package model holds the types shared by adapters, ingest and the store.
//
// This package is a contract: adapters produce these records, the store
// persists them.
//
// Conventions: timestamps are UTC unix milliseconds, token counts are int64,
// costs are US dollars. Prompt and response text never enters these types.
package model

const (
	AgentClaudeCode = "claude-code"
	AgentCodex      = "codex"
	AgentAgy        = "agy"
	AgentKimiCode   = "kimi-code"
	AgentOpenCode   = "opencode"
	AgentDsh        = "dsh" // DeepSeek Harness, named after its CLI like agy
)

// Origin says who started the work a request belongs to.
type Origin string

const (
	OriginHuman      Origin = "human"      // a person typing in an interactive session
	OriginAutomation Origin = "automation" // headless runs, task notifications, schedulers
	OriginSubagent   Origin = "subagent"   // work delegated by another agent
	OriginTokenDot   Origin = "tokendot"   // TokenDot's own model analysis
)

// RequestKind says where a request row comes from.
type RequestKind string

const (
	// KindMessage is a model request recorded line by line in the session file.
	KindMessage RequestKind = "message"
	// KindAdvisor is a server-side advisor call. Claude Code records its usage
	// inside the parent request as usage.iterations[type=advisor_message].
	KindAdvisor RequestKind = "advisor"
	// KindUnrecorded is usage the agent reported in its session totals but did
	// not record per request. The store derives these rows; adapters never emit them.
	KindUnrecorded RequestKind = "unrecorded"
)

// Error types for Request.ErrorType. Empty means the request succeeded.
const (
	ErrRateLimit   = "rate_limit"
	ErrServerError = "server_error"
	ErrAuth        = "auth"
	ErrOther       = "other"
)

// Tool kinds for ToolCall.Kind.
const (
	ToolRead   = "read"
	ToolSearch = "search"
	ToolEdit   = "edit"
	ToolExec   = "exec"
	ToolWeb    = "web"
	ToolAgent  = "agent"
	ToolMCP    = "mcp"
	ToolOther  = "other"
)

// Turn endings for Turn.Ended.
const (
	TurnCompleted   = "completed"
	TurnInterrupted = "interrupted"
	TurnOpen        = "open" // no end record seen yet
)

// Bits of Turn.PromptFlags.
const (
	PromptHasPath      = 1 << iota // names a file or directory
	PromptHasURL                   // contains an http(s) URL
	PromptHasImage                 // has an attached image
	PromptHasErrorText             // quotes an error, a stack trace or a code block
	PromptIsCommand                // is a slash command or a skill invocation
)

// Session event kinds for SessionEvent.Kind.
const (
	EventCompaction = "compaction"  // Data: {"trigger","pre_tokens","post_tokens"}
	EventInterrupt  = "interrupt"   // Data: {"during_tool":bool}
	EventModeChange = "mode_change" // Data: {"mode":"..."}
)

// Record is one of Session, Request, Turn, ToolCall, SessionEvent,
// ReportedCost or RateLimit.
type Record interface{ isRecord() }

// Session is one agent session, or one subagent run inside a session.
type Session struct {
	ID         string // "<agent>:<raw id>"; subagents append "/<agent file stem>"
	Agent      string
	ParentID   string // parent session for a subagent, otherwise ""
	Cwd        string
	Title      string
	Client     string // Claude Code entrypoint, Codex originator
	CLIVersion string
	StartedAt  int64
	LastAt     int64
	FilePath   string
}

// Request is one model request, or one error response.
type Request struct {
	ID        string // stable dedup key
	SessionID string
	TurnID    string
	Agent     string
	TS        int64
	Model     string
	Effort    string
	Origin    Origin
	Kind      RequestKind

	InputTokens        int64 // excludes cache reads and cache writes
	OutputTokens       int64 // includes reasoning
	CacheReadTokens    int64
	CacheWriteTokens   int64 // all cache-write tiers
	CacheWrite1hTokens int64 // the 1-hour tier part of CacheWriteTokens
	ReasoningTokens    int64 // part of OutputTokens

	// CostUSD is nil when no price is known. Adapters leave it nil; ingest
	// fills it from the price table before the request is stored.
	CostUSD *float64

	// StartedAt is when the request was sent, 0 when the agent's records do
	// not say. DurationMS runs from there to the end of the response. Codex
	// does not record the start, so its adapter takes the end of the previous
	// step in the turn.
	StartedAt   int64
	DurationMS  *int64
	ErrorType   string
	ErrorStatus int
	// TTFTMS is the request's time to first token, derived for Claude Code
	// and Codex and reported by Antigravity, Kimi Code and OpenCode.
	// ThinkingMS is the time spent thinking. Both are nil when the records
	// do not tell.
	TTFTMS     *int64
	ThinkingMS *int64
	// GenTokens counts the tokens after the first token of each timed
	// generation stretch. GenMS is the sum of those stretches' durations
	// measured after their first tokens. Both are nil without a usable sample.
	// Generation speed in tokens/s is GenTokens * 1000 / GenMS.
	GenTokens *int64
	GenMS     *int64
	// BodyBytes is the size of the request body the agent built: the system
	// prompt, the tool definitions and the messages, as JSON. ImageBytes is
	// the part of it in image blocks. Both are nil when the records do not
	// tell; only Claude Code's records are enough to rebuild them.
	BodyBytes  *int64
	ImageBytes *int64
	SrcOff     int64 // byte offset of the last line that contributed
}

// Turn runs from one user prompt until the agent stops.
type Turn struct {
	ID          string
	SessionID   string
	Agent       string
	StartedAt   int64
	DurationMS  *int64
	TTFTMS      *int64 // only Codex reports time to first token
	Model       string // model of the main-thread requests in this turn
	Origin      Origin
	Ended       string
	PromptChars int
	// PromptFlags describes the prompt that started the turn, as a bit set of
	// the Prompt* constants. The prompt text itself is never kept.
	PromptFlags int
	SrcOff      int64
}

// ToolCall is one tool invocation and, once seen, its result.
type ToolCall struct {
	ID        string
	SessionID string
	TurnID    string
	TS        int64
	Name      string
	Kind      string
	Model     string // model that issued the call
	Origin    Origin
	OK        *bool // nil when the outcome cannot be determined
	// DurationMS runs from the call being issued (TS) to its result being
	// recorded, so it includes time spent waiting for the user's approval.
	// Nil until the result is seen.
	DurationMS  *int64
	ResultChars int
	InputHash   string // hash of the tool input, to spot the same call failing repeatedly
	// Verify is true for a command that checks the work: tests, a build, a
	// linter or a type check.
	Verify bool
	// LinesAdded and LinesRemoved count the lines the call changed in files,
	// from its patch; nil when it changed none or they cannot be told.
	// GitCommit and PRCreate mark a command that commits or opens a pull
	// request.
	LinesAdded   *int
	LinesRemoved *int
	// Exts are the extensions of the files the call changed, as FileExts
	// gives them, "" when it changed none or they cannot be told.
	Exts      string
	GitCommit bool
	PRCreate  bool
	SrcOff    int64
}

// SessionEvent is a notable point in a session that is not a request.
type SessionEvent struct {
	ID        string
	SessionID string
	TS        int64
	Kind      string
	Data      string // JSON object, see the Event* constants
	SrcOff    int64
}

// ReportedCost is one model's cumulative usage as reported by the agent
// itself. Only Claude Code writes these (cost-state records). The totals cover
// the session and its subagents up to TS.
type ReportedCost struct {
	SessionID        string
	Seq              int // index of the cost-state record within the file
	TS               int64
	Model            string
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	CostUSD          float64
	SrcOff           int64
}

// RateLimit is the latest plan-limit snapshot of an agent. Codex writes these
// in its session files; for Claude Code they come from rate-limit rejections
// and from the status line snapshot. The store keeps the newest one per
// (Agent, Name), and a history of the changes per agent and window length.
type RateLimit struct {
	Agent         string
	Name          string // Codex: primary/secondary, Claude Code: five_hour/seven_day, agy: gemini-5h/gemini-weekly, kimi-code: limit_5h/limit_7d
	TS            int64
	UsedPercent   float64
	WindowMinutes int64
	ResetsAt      int64 // unix ms
	PlanType      string
}

// ResetSlack is how far apart, in ms, two reset times of one limit window
// can be and still name the same reset: Codex's moves by a second between
// readings.
const ResetSlack = 60_000

func (Session) isRecord()      {}
func (Request) isRecord()      {}
func (Turn) isRecord()         {}
func (ToolCall) isRecord()     {}
func (SessionEvent) isRecord() {}
func (ReportedCost) isRecord() {}
func (RateLimit) isRecord()    {}
