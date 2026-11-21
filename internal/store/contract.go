package store

import (
	"context"
	"database/sql"

	"github.com/710leo/tokendot/internal/model"
)

// This file is a contract. The query result types below are also the JSON
// bodies of the HTTP API, so their json tags are part of the contract.
// Change docs/implementation-plan.md before changing it.

// Pricer estimates the cost of a request from its model and token counts. It
// returns nil when the model has no price.
type Pricer func(r model.Request) *float64

// API is everything ingest and the HTTP layer need from the store.
// *Store implements it.
type API interface {
	// ---- ingest side ----

	// File returns the stored state for a source file.
	File(ctx context.Context, path string) (FileState, bool, error)
	// Files returns the stored state of every known source file.
	Files(ctx context.Context) ([]FileState, error)
	// Apply stores one parsed batch in a single transaction: it upserts every
	// record, resolves projects, re-derives the unrecorded rows of the Claude
	// Code sessions it touched, recomputes the hourly rollups those changes
	// affect, and saves b.File.
	Apply(ctx context.Context, b Batch) error
	// ResetFile deletes everything that came from one source file and sets its
	// committed offset back to zero, so the file can be read again from the start.
	ResetFile(ctx context.Context, path string) error
	// MarkMissing records that a source file no longer exists. Its data stays.
	MarkMissing(ctx context.Context, path string, at int64) error
	// SetPricer installs the function used to price derived (unrecorded) rows
	// and to reprice. It must be set before Apply is called.
	SetPricer(p Pricer)
	// Reprice recomputes cost_usd for every request and rebuilds the rollups.
	Reprice(ctx context.Context) error
	// RebuildRollups recomputes rollup_hourly for every hour at or after the
	// retention cutoff.
	RebuildRollups(ctx context.Context) error
	// Prune deletes requests, turns, tool calls and events older than before.
	// Rollups are kept. It records before as the retention cutoff.
	Prune(ctx context.Context, before int64) error

	// ---- query side ----

	Summary(ctx context.Context, f Filter) (Summary, error)
	Series(ctx context.Context, q SeriesQuery) (Series, error)
	Table(ctx context.Context, q TableQuery) ([]TableRow, error)
	Spans(ctx context.Context, q SpanQuery) (SpanStats, error)
	SpanSeries(ctx context.Context, q SpanSeriesQuery) (Series, error)
	Sessions(ctx context.Context, q SessionQuery) (SessionPage, error)
	Session(ctx context.Context, id string) (SessionDetail, error)
	// TurnSpans lists the model requests and tool calls of one turn in the
	// order they started.
	TurnSpans(ctx context.Context, turnID string) ([]Span, error)
	// SessionFiles returns the session file of a top-level session and of
	// each of its subagents, with the turns each file holds.
	SessionFiles(ctx context.Context, id string) ([]SessionFile, error)
	// SpanSource says which session file holds a span. ok is false for an
	// unknown span.
	SpanSource(ctx context.Context, spanID string) (src SpanSource, ok bool, err error)
	// ErrorGroups counts the failed spans in scope by group. The counts add
	// up to Totals.APIErrors + Totals.ToolFailures for the same filter.
	ErrorGroups(ctx context.Context, f Filter) ([]ErrorGroup, error)
	// ErrorSpans lists the failed spans in scope, newest first.
	ErrorSpans(ctx context.Context, q ErrorQuery) (ErrorList, error)
	Today(ctx context.Context, q TodayQuery) (Today, error)
	Projects(ctx context.Context) ([]Project, error)
	Models(ctx context.Context) ([]string, error)
	Overview(ctx context.Context) (Overview, error)
	Reconcile(ctx context.Context, f Filter) ([]ReconcileRow, error)

	// ---- prices and settings ----

	PriceOverrides(ctx context.Context) ([]PriceOverride, error)
	SetPriceOverride(ctx context.Context, p PriceOverride) error
	DeletePriceOverride(ctx context.Context, model string) error
	Setting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string) error

	// ---- findings ----

	// FindingStates returns the user's decisions about findings.
	FindingStates(ctx context.Context) ([]FindingState, error)
	// SetFindingState stores a decision. An empty State deletes the row.
	SetFindingState(ctx context.Context, f FindingState) error
	// Reader returns a handle for read-only queries by the detectors, which
	// own their SQL. It must not be used to write.
	Reader() *sql.DB

	// ---- model analysis ----

	// Review returns the stored reading of a session, if any.
	Review(ctx context.Context, sessionID string) (ReviewRow, bool, error)
	// SaveReview stores or replaces the reading of a session.
	SaveReview(ctx context.Context, r ReviewRow) error
	// Reports lists stored reports, newest first, without their bodies.
	Reports(ctx context.Context) ([]ReportMeta, error)
	// Report returns one report with its body.
	Report(ctx context.Context, id string) (ReportRow, bool, error)
	// SaveReport stores or replaces a report.
	SaveReport(ctx context.Context, r ReportRow) error
	// RecordRequests stores usage that did not come from a session file:
	// TokenDot's own model calls. It upserts the session and the requests and
	// recomputes the rollups they affect, like Apply, but involves no source
	// file and no reconciliation. Costs must already be set by the caller.
	RecordRequests(ctx context.Context, session model.Session, requests []model.Request) error

	Close() error
}

// ---------------------------------------------------------------- ingest

// FileState is the row of one source file.
type FileState struct {
	Path          string         `json:"path"`
	Agent         string         `json:"agent"`
	SessionID     string         `json:"session_id"`
	Size          int64          `json:"size"`
	MtimeMS       int64          `json:"mtime_ms"`
	CommittedOff  int64          `json:"committed_off"`
	ParserVersion int            `json:"parser_version"`
	UnknownTypes  map[string]int `json:"unknown_types,omitempty"`
	LastError     string         `json:"last_error,omitempty"`
	MissingSince  int64          `json:"missing_since,omitempty"`
}

// ProjectInfo is how a working directory maps to a project.
type ProjectInfo struct {
	Root string // normalized path; the unique key
	Name string
	Kind string // repo | dir | temp
}

// Batch is the output of parsing one source file.
type Batch struct {
	File FileState
	// Projects maps each session Cwd in this batch to its project. A cwd the
	// user mapped by hand (cwd_projects.manual = 1) is not overwritten.
	Projects   map[string]ProjectInfo
	Sessions   []model.Session
	Requests   []model.Request
	Turns      []model.Turn
	ToolCalls  []model.ToolCall
	Events     []model.SessionEvent
	Reported   []model.ReportedCost
	RateLimits []model.RateLimit
}

// ----------------------------------------------------------------- query

// Filter scopes a query. Empty strings and zero mean "all".
type Filter struct {
	From      int64  `json:"from"` // inclusive, unix ms
	To        int64  `json:"to"`   // exclusive
	Agent     string `json:"agent,omitempty"`
	Origin    string `json:"origin,omitempty"`
	Model     string `json:"model,omitempty"`
	ProjectID int64  `json:"project_id,omitempty"`
}

// Tokens are the four token classes. They never overlap.
type Tokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
}

// Totals are the metrics of one scope: a period, or one group within a period.
type Totals struct {
	CostUSD float64 `json:"cost_usd"`
	// UnpricedRequests counts successful requests whose model has no price.
	// Their tokens are counted, their cost is not.
	UnpricedRequests int64 `json:"unpriced_requests"`
	// AdvisorCostUSD and UnrecordedCostUSD are parts of CostUSD.
	AdvisorCostUSD    float64 `json:"advisor_cost_usd"`
	UnrecordedCostUSD float64 `json:"unrecorded_cost_usd"`
	Tokens            Tokens  `json:"tokens"`
	Requests          int64   `json:"requests"`
	// APIErrors is nil when no agent in scope records API errors (Codex does not).
	APIErrors    *int64 `json:"api_errors"`
	ToolFailures int64  `json:"tool_failures"`
	Turns        int64  `json:"turns"`
	// TurnP50MS is the median turn duration. Nil when there are no finished turns.
	TurnP50MS *int64 `json:"turn_p50_ms"`
	// RequestP50MS is the median duration of a model request. Nil when no
	// request in scope has a known duration.
	RequestP50MS *int64 `json:"request_p50_ms"`
	// TTFTP50MS is the median time to first token. Nil when no agent in scope reports it.
	TTFTP50MS *int64 `json:"ttft_p50_ms"`
}

// Summary compares a period with the period of equal length right before it.
type Summary struct {
	From     int64  `json:"from"`
	To       int64  `json:"to"`
	Current  Totals `json:"current"`
	Previous Totals `json:"previous"`
}

// Measures for SeriesQuery.Measure.
const (
	MeasureCost         = "cost"          // unit usd
	MeasureTokens       = "tokens"        // unit tokens; narrowed by TokenType
	MeasureRequests     = "requests"      // unit count
	MeasureErrors       = "errors"        // unit count; API errors plus tool failures
	MeasureAPIErrors    = "api_errors"    // unit count
	MeasureToolFailures = "tool_failures" // unit count
	MeasureTurnP50      = "turn_p50"      // unit ms
	MeasureTTFTP50      = "ttft_p50"      // unit ms
)

// Groups for SeriesQuery.Group and TableQuery.Group.
const (
	GroupModel   = "model"
	GroupAgent   = "agent"
	GroupProject = "project"
	GroupOrigin  = "origin"
	GroupKind    = "kind"
)

// Buckets for SeriesQuery.Bucket. The minute buckets always read the detail
// tables, so they suit ranges of hours, not months.
const (
	Bucket5Min  = "5m"
	Bucket15Min = "15m"
	BucketHour  = "hour"
	BucketDay   = "day"
	BucketWeek  = "week" // weeks start on Monday
)

// Token types for SeriesQuery.TokenType. Empty means all four.
const (
	TokenInput      = "input"
	TokenOutput     = "output"
	TokenCacheRead  = "cache_read"
	TokenCacheWrite = "cache_write"
)

// MaxSeries is how many groups a series result keeps. The rest are summed
// into one item with Key "other".
const MaxSeries = 8

// SeriesQuery asks for one measure over time, split by one dimension.
type SeriesQuery struct {
	Filter
	Measure   string `json:"measure"`
	Group     string `json:"group"`
	Bucket    string `json:"bucket"`
	TokenType string `json:"token_type,omitempty"`
	// TZ is an IANA zone name used for day and week boundaries. Empty means UTC.
	// Additive measures come from hourly rollups, so boundaries are exact only
	// for zones with whole-hour offsets.
	TZ string `json:"tz,omitempty"`
}

// Series is a measure over time. Buckets cover the whole requested range,
// including buckets with no data.
type Series struct {
	Buckets []int64      `json:"buckets"` // start of each bucket, unix ms
	Unit    string       `json:"unit"`    // usd | tokens | count | ms
	Series  []SeriesItem `json:"series"`  // ordered by total, largest first
	// Other lists the group names folded into the "other" item, if any.
	Other []string `json:"other,omitempty"`
}

// SeriesItem is one group's values. Additive measures use 0 for an empty
// bucket; medians use nil.
type SeriesItem struct {
	Key    string     `json:"key"`  // stable identifier of the group; color follows it
	Name   string     `json:"name"` // display name
	Values []*float64 `json:"values"`
}

// ----------------------------------------------------------------- spans

// A span is one unit of work inside a turn: a model request or a tool call.
// A request runs from being sent to the end of its response; a tool call from
// being issued to its result, which includes waiting for the user's approval.

// Span types.
const (
	SpanLLM  = "llm"  // one model request
	SpanTool = "tool" // one tool call
	SpanTurn = "turn" // one turn, the parent of the spans inside it
)

// Levels for SpanQuery.By.
const (
	SpanByType = "type" // model requests as one group, tool calls by kind
	SpanByName = "name" // model requests by model, tool calls by tool name
)

// Statistics for SpanSeriesQuery.Stat.
const (
	StatP50 = "p50"
	StatP90 = "p90"
	StatP99 = "p99"
)

// SpanQuery asks for the latency of the spans that started in a period.
type SpanQuery struct {
	Filter
	By string `json:"by"`
}

// SpanRow is the latency of one group of spans.
type SpanRow struct {
	// Key is "llm" or "tool:<kind>" by type, "llm:<model>" or "tool:<name>"
	// by name, and "turn" for the turn row.
	Key  string `json:"key"`
	Type string `json:"type"` // llm | tool | turn
	Kind string `json:"kind"` // the tool kind; "" for requests and turns
	Name string `json:"name"` // the model or tool name when grouped by name
	// Count is every span of the group; Timed is how many have a known
	// duration, which the percentiles, the maximum and the total cover.
	Count int64 `json:"count"`
	Timed int64 `json:"timed"`
	// Failures counts API errors for requests and failed calls for tools.
	Failures int64 `json:"failures"`
	// The percentiles and the maximum are nil when Timed is 0. P50 is the
	// median as in Totals; P90 and P99 are nearest-rank.
	P50MS   *int64 `json:"p50_ms"`
	P90MS   *int64 `json:"p90_ms"`
	P99MS   *int64 `json:"p99_ms"`
	MaxMS   *int64 `json:"max_ms"`
	TotalMS int64  `json:"total_ms"`
}

// SpanStats is the latency of a period by span group.
type SpanStats struct {
	// Turn covers the finished turns in scope, for comparison: a turn is the
	// whole round trip that the spans are parts of.
	Turn SpanRow `json:"turn"`
	// Spans is ordered by total time, largest first.
	Spans []SpanRow `json:"spans"`
}

// SpanSeriesQuery asks for one latency statistic over time, one line per
// span group. Unlike SeriesQuery it does not fold the smaller groups into
// "other": a percentile over unrelated spans says nothing. It keeps the
// MaxSeries groups with the most total time and names the rest in Other.
type SpanSeriesQuery struct {
	Filter
	By     string `json:"by"`
	Stat   string `json:"stat"`
	Bucket string `json:"bucket"`
	TZ     string `json:"tz,omitempty"`
}

// Span is one model request or tool call of a turn.
type Span struct {
	ID   string `json:"id"`
	Type string `json:"type"` // llm | tool
	Kind string `json:"kind"` // the tool kind; "" for requests
	Name string `json:"name"` // the model, or the tool name
	// StartedAt is when the request was sent or the tool call was issued. A
	// request whose start is unknown gets the time of its first record.
	StartedAt  int64  `json:"started_at"`
	DurationMS *int64 `json:"duration_ms"`
	// OK is false for an API error or a failed tool call, and nil when a tool
	// call's outcome is unknown.
	OK *bool `json:"ok"`
	// ErrorType is set for an API error.
	ErrorType string `json:"error_type,omitempty"`
	// Tokens and CostUSD are set for requests.
	Tokens  *Tokens  `json:"tokens,omitempty"`
	CostUSD *float64 `json:"cost_usd,omitempty"`
	// ResultChars is the length of a tool call's result.
	ResultChars int64 `json:"result_chars,omitempty"`
}

// ErrorGroup is one kind of failed span: API errors by error type, failed
// tool calls by tool name.
type ErrorGroup struct {
	// Key is "llm:<error type>" or "tool:<tool name>".
	Key   string `json:"key"`
	Type  string `json:"type"` // llm | tool
	Kind  string `json:"kind"` // the tool kind; "" for requests
	Name  string `json:"name"` // the error type, or the tool name
	Count int64  `json:"count"`
}

// ErrorQuery asks for the failed spans of a period.
type ErrorQuery struct {
	Filter
	// Key limits the list to one ErrorGroup; "" lists every failed span.
	Key string `json:"key"`
	// Limit caps the number of spans returned; Total still counts them all.
	Limit int `json:"limit"`
}

// ErrorSpan is one API error or failed tool call.
type ErrorSpan struct {
	ID   string `json:"id"`
	Type string `json:"type"` // llm | tool
	Kind string `json:"kind"` // the tool kind; "" for requests
	Name string `json:"name"` // the model, or the tool name
	// ErrorType and ErrorStatus are set for API errors.
	ErrorType   string `json:"error_type,omitempty"`
	ErrorStatus int    `json:"error_status,omitempty"`
	TS          int64  `json:"ts"`
	Agent       string `json:"agent"`
	SessionID   string `json:"session_id"`
	TurnID      string `json:"turn_id"`
	// SessionTitle is the title of the top-level session: a subagent's
	// failure is shown under the session that started it.
	SessionTitle string `json:"session_title"`
	ProjectName  string `json:"project_name"`

	// Where the span's record is, for reading its text.
	Path    string `json:"-"`
	SrcOff  int64  `json:"-"`
	Missing bool   `json:"-"`
}

// ErrorList is a page of failed spans.
type ErrorList struct {
	// Total counts every failed span the query matches, beyond Limit.
	Total int64       `json:"total"`
	Spans []ErrorSpan `json:"spans"`
}

// SessionFile is one session file and the turns it holds.
type SessionFile struct {
	SessionID string
	Agent     string
	Path      string
	// Missing is true once the agent has deleted the file.
	Missing bool
	TurnIDs []string
}

// SpanSource is where the raw record of a span is.
type SpanSource struct {
	Type    string // SpanLLM or SpanTool
	Agent   string
	Path    string
	Missing bool
}

// TableQuery asks for per-group totals over a period.
type TableQuery struct {
	Filter
	Group string `json:"group"`
}

// TableRow is one group and its totals.
type TableRow struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Totals
}

// SessionQuery lists sessions that started within the filter range, newest
// first. Subagent sessions are folded into their parents.
type SessionQuery struct {
	Filter
	Limit  int    `json:"limit"`  // default 50, max 200
	Cursor string `json:"cursor"` // opaque; empty for the first page
}

// SessionRow is one top-level session with its subagents included in the numbers.
type SessionRow struct {
	ID        string `json:"id"`
	Agent     string `json:"agent"`
	Title     string `json:"title"`
	ProjectID int64  `json:"project_id"`
	Project   string `json:"project"`
	Model     string `json:"model"` // the model with the highest cost in the session
	Origin    string `json:"origin"`
	StartedAt int64  `json:"started_at"`
	LastAt    int64  `json:"last_at"`
	// Turns counts the session's own turns; a subagent's turns are under
	// Subagents. ErrorTurns is how many of them had an API error.
	Turns      int64   `json:"turn_count"`
	ErrorTurns int64   `json:"error_turns"`
	Tokens     int64   `json:"tokens"` // all four classes
	CostUSD    float64 `json:"cost_usd"`
	ActiveMS   int64   `json:"active_ms"` // sum of turn durations
	Subagents  int64   `json:"subagents"`
	Errors     int64   `json:"errors"`      // API errors plus tool failures
	Interrupts int64   `json:"interrupts"`  // interrupt events
	Compacts   int64   `json:"compactions"` // compaction events
}

// SessionPage is one page of sessions.
type SessionPage struct {
	Items      []SessionRow `json:"items"`
	NextCursor string       `json:"next_cursor,omitempty"`
}

// SessionDetail is everything shown when one session is opened.
type SessionDetail struct {
	SessionRow
	Cwd        string `json:"cwd"`
	Client     string `json:"client"`
	CLIVersion string `json:"cli_version"`
	FilePath   string `json:"file_path"`
	// RawAvailable is false once the agent has deleted the source file.
	RawAvailable bool          `json:"raw_available"`
	Models       []TableRow    `json:"models"`
	Turns        []TurnRow     `json:"turns"`
	Tools        []ToolSummary `json:"tools"`
	Events       []EventRow    `json:"events"`
	// Reported is the agent's own latest totals for this session, if it wrote any.
	Reported []ReportedRow `json:"reported"`
}

// TurnRow is one turn with the requests that ran inside it.
type TurnRow struct {
	ID string `json:"id"`
	// SessionID is the session or subagent run the turn belongs to.
	SessionID  string  `json:"session_id"`
	StartedAt  int64   `json:"started_at"`
	DurationMS *int64  `json:"duration_ms"`
	TTFTMS     *int64  `json:"ttft_ms"`
	Model      string  `json:"model"`
	Origin     string  `json:"origin"`
	Ended      string  `json:"ended"`
	Requests   int64   `json:"requests"`
	Tokens     Tokens  `json:"tokens"`
	CostUSD    float64 `json:"cost_usd"`
	// ContextTokens is the largest prompt of the turn: input + cache read +
	// cache write of a single request. It shows how the context grows.
	ContextTokens int64 `json:"context_tokens"`
	ToolCalls     int64 `json:"tool_calls"`
	ToolFailures  int64 `json:"tool_failures"`
	// APIErrors counts the error responses in the turn. A turn with one is
	// shown as failed; a failed tool call alone is routine and does not.
	APIErrors int64 `json:"api_errors"`
}

// ToolSummary is one tool's use within a session.
type ToolSummary struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Calls    int64  `json:"calls"`
	Failures int64  `json:"failures"`
	Unknown  int64  `json:"unknown"` // calls whose outcome could not be determined
}

// EventRow is one session event.
type EventRow struct {
	TS   int64  `json:"ts"`
	Kind string `json:"kind"`
	Data string `json:"data"`
}

// ReportedRow is one model's usage as the agent itself reported it.
type ReportedRow struct {
	Model   string  `json:"model"`
	Tokens  Tokens  `json:"tokens"`
	CostUSD float64 `json:"cost_usd"`
}

// TodayQuery asks for the tray panel data.
type TodayQuery struct {
	Now int64  `json:"now"` // unix ms
	TZ  string `json:"tz"`  // IANA zone for the day boundary; empty means UTC
}

// Today is the tray panel.
type Today struct {
	DayStart int64  `json:"day_start"`
	Now      int64  `json:"now"`
	Totals   Totals `json:"totals"`
	// BaselineCostUSD is the mean cost of the previous 7 days measured up to
	// the same time of day. Nil when none of those days has data.
	BaselineCostUSD *float64       `json:"baseline_cost_usd"`
	ByModel         []TableRow     `json:"by_model"`
	RateLimits      []RateLimitRow `json:"rate_limits"`
}

// RateLimitRow is one plan-limit window.
type RateLimitRow struct {
	Agent         string  `json:"agent"`
	Name          string  `json:"name"`
	TS            int64   `json:"ts"`
	UsedPercent   float64 `json:"used_percent"`
	WindowMinutes int64   `json:"window_minutes"`
	ResetsAt      int64   `json:"resets_at"`
	PlanType      string  `json:"plan_type"`
}

// Project is one project.
type Project struct {
	ID   int64  `json:"id"`
	Root string `json:"root"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// Overview describes what the database holds, for the status page.
type Overview struct {
	Agents          []AgentOverview `json:"agents"`
	RetentionCutoff int64           `json:"retention_cutoff"` // 0 when nothing was pruned yet
}

// AgentOverview is one agent's share of the database.
type AgentOverview struct {
	Agent        string         `json:"agent"`
	Files        int64          `json:"files"`
	MissingFiles int64          `json:"missing_files"`
	FileErrors   int64          `json:"file_errors"`
	Sessions     int64          `json:"sessions"`
	Requests     int64          `json:"requests"`
	FirstTS      int64          `json:"first_ts"`
	LastTS       int64          `json:"last_ts"`
	UnknownTypes map[string]int `json:"unknown_types,omitempty"`
}

// ReconcileRow compares, for one model, what TokenDot parsed with what the
// agent reported. It covers only sessions that have a reported total and only
// requests up to that report.
type ReconcileRow struct {
	Model      string `json:"model"`
	Sessions   int64  `json:"sessions"`
	Parsed     Tokens `json:"parsed"`     // message and advisor rows
	Unrecorded Tokens `json:"unrecorded"` // derived rows
	Reported   Tokens `json:"reported"`
}

// PriceOverride is a user-set price, in US dollars per million tokens.
type PriceOverride struct {
	Model        string  `json:"model"`
	Input        float64 `json:"input"`
	Output       float64 `json:"output"`
	CacheRead    float64 `json:"cache_read"`
	CacheWrite5m float64 `json:"cache_write_5m"`
	CacheWrite1h float64 `json:"cache_write_1h"`
	UpdatedAt    int64   `json:"updated_at"`
}

// FindingState is the user's decision about one detector's finding.
type FindingState struct {
	Detector  string   `json:"detector"`
	State     string   `json:"state"` // "adopted" or "ignored"; empty deletes the row
	AdoptedAt int64    `json:"adopted_at"`
	Baseline  *float64 `json:"baseline"`
	Reason    string   `json:"reason"`
	UpdatedAt int64    `json:"updated_at"`
}

// ReviewRow is one stored model reading of a session. Body is opaque JSON.
type ReviewRow struct {
	SessionID    string  `json:"session_id"`
	Fingerprint  string  `json:"fingerprint"`
	Reviewer     string  `json:"reviewer"`
	Body         string  `json:"body"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
	CreatedAt    int64   `json:"created_at"`
}

// ReportMeta identifies a stored report.
type ReportMeta struct {
	ID        string `json:"id"`
	From      int64  `json:"from"`
	To        int64  `json:"to"`
	CreatedAt int64  `json:"created_at"`
}

// ReportRow is a stored report. Body is opaque JSON.
type ReportRow struct {
	ReportMeta
	Body string `json:"body"`
}
