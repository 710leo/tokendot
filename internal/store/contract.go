package store

import (
	"context"
	"database/sql"

	"github.com/710leo/tokendot/internal/model"
)

// This file is a contract. The query result types below are also the JSON
// bodies of the HTTP API, so their json tags are part of the contract.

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
	// RenameFile moves what is stored of a source file to the name the agent
	// has given it since, for example when it compressed the file.
	RenameFile(ctx context.Context, from, to string) error
	// SetPricer installs the function used to price derived (unrecorded) rows
	// and to reprice. It must be set before Apply is called.
	SetPricer(p Pricer)
	// Reprice recomputes cost_usd for every request and rebuilds the rollups.
	Reprice(ctx context.Context) error
	// RebuildRollups recomputes rollup_hourly for every hour at or after the
	// retention cutoff.
	RebuildRollups(ctx context.Context) error
	// Prune deletes requests, turns, tool calls, events and limit readings
	// older than before. Rollups are kept. It records before as the
	// retention cutoff.
	Prune(ctx context.Context, before int64) error

	// ---- query side ----

	Summary(ctx context.Context, f Filter) (Summary, error)
	Series(ctx context.Context, q SeriesQuery) (Series, error)
	Table(ctx context.Context, q TableQuery) ([]TableRow, error)
	// Usage adds up requests, tokens and cost by several dimensions at once.
	Usage(ctx context.Context, q UsageQuery) (Usage, error)
	Spans(ctx context.Context, q SpanQuery) (SpanStats, error)
	SpanSeries(ctx context.Context, q SpanSeriesQuery) (Series, error)
	// Heads returns the numbers of the statistics page's three section heads.
	Heads(ctx context.Context, f Filter) (HeadSummary, error)
	// CacheStats returns the prompt-cache block: the hit rate, what the input
	// that missed the cache cost by cause, and the sessions that rebuilt most.
	CacheStats(ctx context.Context, q StatsQuery) (CacheStats, error)
	// ContextStats returns the input-size block.
	ContextStats(ctx context.Context, q StatsQuery) (ContextStats, error)
	// UploadStats returns the upload-time block: how much of the wait for
	// the first token of Claude Code's large requests went into the upload.
	UploadStats(ctx context.Context, q StatsQuery) (UploadStats, error)
	// ModelStats returns the successful model requests by model and effort.
	ModelStats(ctx context.Context, f Filter) ([]ModelEffortRow, error)
	// ToolStats returns the tool calls by agent and tool name.
	ToolStats(ctx context.Context, f Filter) ([]ToolRow, error)
	// TurnStats returns the turns somebody waited for: their time, how often
	// they were interrupted, and what their time was spent on.
	TurnStats(ctx context.Context, q StatsQuery) (TurnStats, error)
	// ErrorStats returns the failures by ErrorGroup key over time, with the
	// API error rate and the tool failure rate.
	ErrorStats(ctx context.Context, q StatsQuery) (ErrorStats, error)
	// LimitStats returns how much of each plan-limit window was in use over
	// time. Limits belong to the account, so only the agent filter applies.
	LimitStats(ctx context.Context, q StatsQuery) (LimitStats, error)
	// LimitYield returns how much local usage 1% of each plan-limit window
	// bought, per model. Only the period and the agent filter apply.
	LimitYield(ctx context.Context, f Filter) (LimitYield, error)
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
	// InsightCounts returns how many session reviews and reports are stored.
	InsightCounts(ctx context.Context) (reviews, reports int, err error)
	// DeleteInsightData deletes every session review and report.
	DeleteInsightData(ctx context.Context) error
	// PruneInsight deletes the reviews of sessions that no longer exist or
	// that were made before reviewsBefore, and the reports whose period ended
	// before reportsBefore.
	PruneInsight(ctx context.Context, reviewsBefore, reportsBefore int64) error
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
	Stamp         string         `json:"-"` // snapshot source's file and companion changes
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
	Projects  map[string]ProjectInfo
	Sessions  []model.Session
	Requests  []model.Request
	Turns     []model.Turn
	ToolCalls []model.ToolCall
	Events    []model.SessionEvent
	Reported  []model.ReportedCost
	// RateLimits update the newest snapshot of each window and add to the
	// limit history.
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
	// GroupTokenType splits cost or tokens by the four token classes; its
	// keys are the Token* constants. GroupEffort splits cost, tokens or
	// requests by reasoning effort; requests without one have the key "".
	// Both read the detail tables.
	GroupTokenType = "token_type"
	GroupEffort    = "effort"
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

// ----------------------------------------------------------------- stats

// The statistics page's blocks. In all of them a "request" is a successful
// model request (kind message, no error); its "input side" is input + cache
// read + cache write tokens, and the input that "missed" the cache is input +
// cache write tokens. Ratios are percentages from 0 to 100.

// MinRateSamples is the smallest denominator a ratio is reported for, and the
// fewest samples a P90 is reported for. Below it the value is nil.
const MinRateSamples = 20

// StatsQuery scopes a statistics block: a period, the page's filters and the
// buckets of its chart.
type StatsQuery struct {
	Filter
	Bucket string `json:"bucket"`
	// TZ is an IANA zone name used for day and week boundaries. Empty means UTC.
	TZ string `json:"tz,omitempty"`
}

// HeadSummary is the section heads for a period and for the period of equal
// length right before it.
type HeadSummary struct {
	From     int64 `json:"from"`
	To       int64 `json:"to"`
	Current  Heads `json:"current"`
	Previous Heads `json:"previous"`
}

// Heads are the numbers of the three section heads for one period.
type Heads struct {
	// CostUSD equals Totals.CostUSD for the same filter.
	CostUSD float64 `json:"cost_usd"`
	// Tokens is the sum of the four token classes, as the tokens measure
	// counts them, for the same filter.
	Tokens int64 `json:"tokens"`
	// Turns counts the finished turns that started in the period, leaving out
	// subagent turns; with an origin filter it counts that origin's turns.
	Turns int64 `json:"turns"`
	// CostPerTurnUSD is CostUSD / Turns. Nil when Turns is 0.
	CostPerTurnUSD *float64 `json:"cost_per_turn_usd"`

	// WaitedTurns counts the finished turns somebody waited for: those of
	// origin human, or of the filtered origin when the filter names one.
	// TurnTimed is how many of them have a known duration.
	WaitedTurns int64 `json:"waited_turns"`
	TurnTimed   int64 `json:"turn_timed"`
	// TurnP50MS is nil when TurnTimed is 0, TurnP90MS when it is below
	// MinRateSamples.
	TurnP50MS *int64 `json:"turn_p50_ms"`
	TurnP90MS *int64 `json:"turn_p90_ms"`

	// InterruptedTurns is the part of WaitedTurns that was interrupted.
	// InterruptRate is nil when WaitedTurns is below MinRateSamples.
	InterruptedTurns int64    `json:"interrupted_turns"`
	InterruptRate    *float64 `json:"interrupt_rate"`
	// ToolCalls counts the tool calls with a known outcome, ToolFailures the
	// failed ones. ToolFailureRate is nil when ToolCalls is below MinRateSamples.
	ToolCalls       int64    `json:"tool_calls"`
	ToolFailures    int64    `json:"tool_failures"`
	ToolFailureRate *float64 `json:"tool_failure_rate"`
}

// Causes of input that missed the prompt cache; see MissCause.
const (
	MissAppend    = "append"             // a session growing as usual
	MissStart     = "start"              // the first request of a session
	MissIdleLong  = "rebuild_idle_long"  // a rebuild 60 minutes or more after the previous request
	MissIdleShort = "rebuild_idle_short" // a rebuild 5 to 60 minutes after it
	MissOther     = "rebuild_other"      // a rebuild less than 5 minutes after it
)

// MissCauses lists the causes in the order CacheStats.Miss uses.
var MissCauses = []string{MissAppend, MissStart, MissIdleLong, MissIdleShort, MissOther}

// CacheStats is the prompt-cache block.
type CacheStats struct {
	Buckets []int64 `json:"buckets"` // start of each bucket, unix ms
	// HitRate is each bucket's cache read tokens over its input side. Nil for
	// a bucket with fewer than MinRateSamples requests.
	HitRate []*float64 `json:"hit_rate"`
	// Miss is what the input that missed the cache cost, one item per cause
	// in the order of MissCauses. Every cause is present.
	Miss     []MissSeries `json:"miss"`
	Current  CacheTotals  `json:"current"`
	Previous CacheTotals  `json:"previous"`
	// Sessions are the top-level sessions with the largest rebuild surcharge
	// in the period, largest first, at most 3. A subagent's rebuilds count
	// for the session that started it.
	Sessions []RebuildSession `json:"sessions"`
}

// MissSeries is one cause's cost over time.
type MissSeries struct {
	Cause    string    `json:"cause"`
	Values   []float64 `json:"values"`   // US dollars per bucket
	CostUSD  float64   `json:"cost_usd"` // the sum of Values
	Tokens   int64     `json:"tokens"`   // input that missed the cache
	Requests int64     `json:"requests"`
}

// CacheTotals are the cache numbers of one period.
type CacheTotals struct {
	Requests        int64 `json:"requests"`
	InputSideTokens int64 `json:"input_side_tokens"`
	CacheReadTokens int64 `json:"cache_read_tokens"`
	// HitRate is nil when InputSideTokens is 0.
	HitRate *float64 `json:"hit_rate"`
	// MissCostUSD is the cost of all input that missed the cache.
	MissCostUSD float64 `json:"miss_cost_usd"`
	// Rebuilds counts the requests with one of the three rebuild causes and
	// RebuildTokens their missed input. RebuildCostUSD is what that input
	// cost; RebuildExtraUSD is that minus the same tokens at the cache-read
	// price: the money a rebuild costs over a cache hit.
	Rebuilds        int64   `json:"rebuilds"`
	RebuildTokens   int64   `json:"rebuild_tokens"`
	RebuildCostUSD  float64 `json:"rebuild_cost_usd"`
	RebuildExtraUSD float64 `json:"rebuild_extra_usd"`
}

// RebuildSession is one session's cache rebuilds in a period.
type RebuildSession struct {
	SessionID string  `json:"session_id"` // a top-level session, openable in the interface
	Title     string  `json:"title"`
	Project   string  `json:"project"`
	Rebuilds  int64   `json:"rebuilds"`
	Tokens    int64   `json:"tokens"`
	ExtraUSD  float64 `json:"extra_usd"`
	LastTS    int64   `json:"last_ts"` // the latest rebuild
}

// ContextBands are the inclusive lower bounds, in tokens, of the bands that
// ContextStats.Bands splits requests into by input side.
var ContextBands = []int64{0, 50_000, 100_000, 200_000, 400_000}

// ContextStats is the input-size block.
type ContextStats struct {
	Buckets []int64 `json:"buckets"` // start of each bucket, unix ms
	// P50 and P90 of the input side of each bucket's requests. P50 is nil for
	// an empty bucket, P90 for one with fewer than MinRateSamples requests.
	P50      []*int64      `json:"p50"`
	P90      []*int64      `json:"p90"`
	Current  ContextTotals `json:"current"`
	Previous ContextTotals `json:"previous"`
	// Bands has one item per ContextBands entry, smallest first.
	Bands []ContextBand `json:"bands"`
	// Start is the input side of the first request of the top-level sessions
	// that started in the period, by agent: what a session carries before the
	// first word is said. Agents without such a session are left out.
	Start []StartContext `json:"start"`
}

// ContextTotals are the input sizes of one period.
type ContextTotals struct {
	Requests int64 `json:"requests"`
	// P50 is nil when Requests is 0, P90 when it is below MinRateSamples.
	P50 *int64 `json:"p50"`
	P90 *int64 `json:"p90"`
}

// ContextBand is the requests whose input side falls in one size band.
type ContextBand struct {
	Min int64 `json:"min"` // inclusive, tokens
	Max int64 `json:"max"` // exclusive; 0 for the last band, which has no upper bound
	// Requests and CostUSD cover the band; unpriced requests add no cost.
	Requests int64   `json:"requests"`
	CostUSD  float64 `json:"cost_usd"`
	// TTFTTimed counts the band's requests with a time to first token and
	// TTFTP50MS is their median, nil when TTFTTimed is 0.
	TTFTTimed int64  `json:"ttft_timed"`
	TTFTP50MS *int64 `json:"ttft_p50_ms"`
}

// Upload states, the values of UploadStats.State.
const (
	// UploadNA: another agent is filtered, or no request in the period has a
	// known body size. NAReason says which.
	UploadNA = "na"
	// UploadFew: too few large requests, or all from one short stretch.
	UploadFew = "few"
	// UploadOverallSlow: small requests waited much longer than usual too, so
	// the wait is not the upload's.
	UploadOverallSlow = "overall_slow"
	// UploadSlow: large requests waited per megabyte as on a slow uplink,
	// took at least twice as long to the first token as small ones and
	// generated as fast.
	UploadSlow   = "slow"
	UploadNormal = "normal"
)

// Reasons for UploadNA.
const (
	UploadNAAgent  = "agent"   // the agent filter names an agent other than Claude Code
	UploadNANoBody = "no_body" // no request of the period has a body size
)

// UploadBins are the inclusive lower bounds, in bytes, of the request body
// bins of UploadStats.Bins.
var UploadBins = []int64{0, 500_000, 1_000_000, 2_000_000, 4_000_000, 7_000_000}

// UploadStats is the upload-time block: how much of the wait for the first
// token of Claude Code's large requests went into sending the request body.
// Only requests the cache answered count toward the estimate, each against
// the small requests of its model and effort. A megabyte is 10^6 bytes.
type UploadStats struct {
	State    string `json:"state"`
	NAReason string `json:"na_reason,omitempty"`
	// Wide is set when the seconds per megabyte spread widely, as when the
	// network changed within the period.
	Wide bool `json:"wide"`
	// LongContext is set when most large requests carry over 1.5 times the
	// context of the longest small request they are compared with, so the
	// estimate may include the server reading a long cache.
	LongContext bool           `json:"long_context"`
	Coverage    UploadCoverage `json:"coverage"`
	// Big counts the large requests (at least 2 MB, answered from the cache,
	// with a baseline) the estimate is made of.
	Big int64 `json:"big"`
	// SecPerMB is the extra wait for the first token per megabyte of body
	// over the large requests, floored at 0. Nil when Big is 0.
	SecPerMB *UploadQuantiles `json:"sec_per_mb"`
	// SecPerMBConservative is the median after also taking off what a longer
	// context could cost; the slow state needs it. Nil when Big is 0.
	SecPerMBConservative *float64 `json:"sec_per_mb_conservative"`
	// Mbps is 8 / SecPerMB.P50; nil when that is below the measurable range.
	Mbps *float64 `json:"mbps"`
	// ExtraWaitMS sums the waits beyond the baseline of the requests of at
	// least 1 MB answered from the cache: a floor, as other requests wait
	// too.
	ExtraWaitMS int64 `json:"extra_wait_ms"`
	// SmallTTFTMS and ReferenceTTFTMS are the median time to first token of
	// the small cached requests of the most used model and effort, in the
	// period and in the 14 days before it, which the overall_slow state
	// compares. ReferenceTTFTMS is nil without enough requests then.
	SmallTTFTMS     *int64 `json:"small_ttft_ms"`
	ReferenceTTFTMS *int64 `json:"reference_ttft_ms"`
	// TTFTRatio is the median of the large requests' time to first token
	// over their baseline; GenRatio the median of their generation speed
	// over that of the small requests they are compared with.
	TTFTRatio *float64 `json:"ttft_ratio"`
	GenRatio  *float64 `json:"gen_ratio"`
	// Previous is the estimate of the period of equal length before.
	Previous UploadPrevious  `json:"previous"`
	Series   UploadSeries    `json:"series"`
	Bins     []UploadBin     `json:"bins"`
	Sessions []UploadSession `json:"sessions"`
}

// UploadCoverage counts Claude Code's successful requests of the period:
// all of them, those with a time to first token, and those that also have a
// body size.
type UploadCoverage struct {
	Requests int64 `json:"requests"`
	WithTTFT int64 `json:"with_ttft"`
	WithBody int64 `json:"with_body"`
}

// UploadQuantiles are seconds per megabyte.
type UploadQuantiles struct {
	P25 float64 `json:"p25"`
	P50 float64 `json:"p50"`
	P75 float64 `json:"p75"`
}

// UploadPrevious is the estimate of the previous period. SecPerMB is nil
// with fewer than five large requests, or when the previous period's small
// requests were slow overall against the same reference.
type UploadPrevious struct {
	SecPerMB *float64 `json:"sec_per_mb"`
	Big      int64    `json:"big"`
}

// UploadSeries is the median seconds per megabyte of each bucket, nil with
// fewer than five large requests or when Slow marks the bucket's small
// requests as slow overall. Big counts each bucket's large requests.
type UploadSeries struct {
	Buckets  []int64    `json:"buckets"`
	SecPerMB []*float64 `json:"sec_per_mb"`
	Big      []int64    `json:"big"`
	Slow     []bool     `json:"slow"`
}

// UploadBin is the requests of the period whose body falls in one bin.
type UploadBin struct {
	Min      int64 `json:"min"` // inclusive, bytes
	Max      int64 `json:"max"` // exclusive; 0 for the last bin
	Requests int64 `json:"requests"`
	// The median time to first token of the bin's requests answered from
	// the cache and of the others, and the median generation speed.
	HitN       int64    `json:"hit_n"`
	HitTTFTMS  *int64   `json:"hit_ttft_ms"`
	MissN      int64    `json:"miss_n"`
	MissTTFTMS *int64   `json:"miss_ttft_ms"`
	GenN       int64    `json:"gen_n"`
	GenTPS     *float64 `json:"gen_tps"`
}

// UploadSession is a top-level session whose large requests waited longest.
type UploadSession struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
	Project   string `json:"project"`
	// MaxBody is its largest request body, ImageShare the share of images in
	// that body (0 to 1), Big its requests of at least 2 MB.
	MaxBody     int64   `json:"max_body"`
	ImageShare  float64 `json:"image_share"`
	Big         int64   `json:"big"`
	ExtraWaitMS int64   `json:"extra_wait_ms"`
	// TurnID is the turn of its longest wait; empty when that request is in
	// a subagent session.
	TurnID string `json:"turn_id"`
}

// StartContext is the starting input size of one agent's sessions.
type StartContext struct {
	Agent    string `json:"agent"`
	Sessions int64  `json:"sessions"`
	P50      int64  `json:"p50"` // median input side of their first requests
}

// ModelEffortRow is the successful model requests of one model at one
// reasoning effort.
type ModelEffortRow struct {
	Agent  string `json:"agent"`
	Model  string `json:"model"`
	Effort string `json:"effort"` // "" when the requests record none
	// Requests counts the successful model requests. CostUSD leaves out the
	// Unpriced ones, whose model has no price.
	Requests        int64   `json:"requests"`
	CostUSD         float64 `json:"cost_usd"`
	Unpriced        int64   `json:"unpriced"`
	InputSideTokens int64   `json:"input_side_tokens"`
	OutputTokens    int64   `json:"output_tokens"`
}

// ToolRow is the calls of one tool by one agent.
type ToolRow struct {
	Agent string `json:"agent"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Calls int64  `json:"calls"`
	// Outcomes counts the calls with a known outcome and Failures the failed
	// ones. FailureRate is nil when Outcomes is below MinRateSamples.
	Outcomes    int64    `json:"outcomes"`
	Failures    int64    `json:"failures"`
	FailureRate *float64 `json:"failure_rate"`
	// LoopFailures counts the failures that are part of a failure loop
	// (LoopMinFailures) within the period.
	LoopFailures int64 `json:"loop_failures"`
	// Timed counts the calls with a known duration; P50MS is their median,
	// nil when Timed is 0.
	Timed int64  `json:"timed"`
	P50MS *int64 `json:"p50_ms"`
	// ResultChars sums the length of the results; LargeResults counts the
	// results of at least LargeResultChars characters.
	ResultChars  int64 `json:"result_chars"`
	LargeResults int64 `json:"large_results"`
}

// Parts of a turn's time in TurnStats.
const (
	TimeWait  = "wait"  // a model request before its first token
	TimeModel = "model" // a model request generating, or one whose first token time is unknown
	TimeTool  = "tool"  // covered by a tool call that is not one of AskTools
	TimeAsk   = "ask"   // covered by one of AskTools: waiting for the user's answer
	TimeOther = "other" // covered by none of them
)

// TimeParts lists the parts in the order TurnStats.Time uses.
var TimeParts = []string{TimeWait, TimeModel, TimeTool, TimeAsk, TimeOther}

// TurnStats is the turns somebody waited for: finished turns of origin
// human, or of the filtered origin, by the bucket they started in.
type TurnStats struct {
	Buckets []int64 `json:"buckets"` // start of each bucket, unix ms
	Turns   []int64 `json:"turns"`
	// Timed counts the turns with a known duration. P50 is nil when Timed is
	// 0, P90 when it is below MinRateSamples.
	Timed []int64  `json:"timed"`
	P50   []*int64 `json:"p50"`
	P90   []*int64 `json:"p90"`
	// Interrupted is the part of Turns that was interrupted. InterruptRate is
	// nil when Turns is below MinRateSamples.
	Interrupted   []int64    `json:"interrupted"`
	InterruptRate []*float64 `json:"interrupt_rate"`
	// Time splits the duration of the timed turns, one item per TimeParts
	// entry in that order. The parts of a bucket add up to the sum of its
	// timed turns' durations.
	Time []TimeSeries `json:"time"`
	// ByModel splits waited-turn durations by turns.model ("" when unknown),
	// ordered by current timed turns descending, then current turns descending,
	// then model name. Only models with waited turns in the current period appear.
	ByModel []TurnModelSeries `json:"by_model"`
	// DayCompare names the two periods compared by each model's day_current_p50_ms
	// and day_previous_p50_ms: the last day of the range against the day before
	// it, or [from, to) against the same window 24 hours earlier when shorter than a day.
	DayCompare TurnDayCompare `json:"day_compare"`
	Current    TurnTotals     `json:"current"`
	Previous   TurnTotals     `json:"previous"`
}

// TurnDayCompare is the pair of windows used for per-model day-over-day P50 comparison.
type TurnDayCompare struct {
	CurrentFrom  int64 `json:"current_from"`
	CurrentTo    int64 `json:"current_to"`
	PreviousFrom int64 `json:"previous_from"`
	PreviousTo   int64 `json:"previous_to"`
}

// TurnModelSeries is one model's waited-turn durations per bucket and totals.
type TurnModelSeries struct {
	Model            string          `json:"model"` // turns.model, "" when unknown
	Timed            []int64         `json:"timed"`
	P50              []*int64        `json:"p50"`
	P90              []*int64        `json:"p90"`
	Current          TurnModelTotals `json:"current"`
	Previous         TurnModelTotals `json:"previous"`
	DayCurrentP50MS  *int64          `json:"day_current_p50_ms"`
	DayPreviousP50MS *int64          `json:"day_previous_p50_ms"`
}

// TurnModelTotals are one model's waited-turn duration summary for one period.
type TurnModelTotals struct {
	Turns int64  `json:"turns"`
	Timed int64  `json:"timed"`
	P50MS *int64 `json:"p50_ms"`
	P90MS *int64 `json:"p90_ms"`
}

// TimeSeries is one part of the turns' time per bucket.
type TimeSeries struct {
	Part    string  `json:"part"`
	Values  []int64 `json:"values"`   // milliseconds per bucket
	TotalMS int64   `json:"total_ms"` // the sum of Values
}

// TurnTotals are the waited turns of one period.
type TurnTotals struct {
	Turns         int64    `json:"turns"`
	Timed         int64    `json:"timed"`
	P50MS         *int64   `json:"p50_ms"`
	P90MS         *int64   `json:"p90_ms"`
	Interrupted   int64    `json:"interrupted"`
	InterruptRate *float64 `json:"interrupt_rate"`
	WaitMS        int64    `json:"wait_ms"`
	ModelMS       int64    `json:"model_ms"`
	ToolMS        int64    `json:"tool_ms"`
	AskMS         int64    `json:"ask_ms"`
	OtherMS       int64    `json:"other_ms"`
}

// ErrorStats is the failures of a period over time.
type ErrorStats struct {
	Buckets []int64 `json:"buckets"` // start of each bucket, unix ms
	// Series has one item per ErrorGroup key ("llm:<error type>" or
	// "tool:<tool name>", selected as ErrorGroups selects them): the
	// MaxSeries largest by total, then the rest summed into the key "other",
	// whose names are listed in Other.
	Series []ErrorSeries `json:"series"`
	Other  []string      `json:"other,omitempty"`
	// APIErrorRate is each bucket's failed model requests over all model
	// requests, counting only agents that record API errors (not Codex). Nil
	// when no agent in scope records them or the denominator is below
	// MinRateSamples. ToolFailureRate is failed calls over calls with a known
	// outcome, nil below MinRateSamples.
	APIErrorRate    []*float64  `json:"api_error_rate"`
	ToolFailureRate []*float64  `json:"tool_failure_rate"`
	Current         ErrorTotals `json:"current"`
	Previous        ErrorTotals `json:"previous"`
}

// ErrorSeries is one group's failures per bucket.
type ErrorSeries struct {
	Key    string  `json:"key"`  // as ErrorGroup.Key, or "other"
	Type   string  `json:"type"` // llm | tool; "" for "other"
	Kind   string  `json:"kind"` // the tool kind; "" for requests and "other"
	Name   string  `json:"name"` // the error type or the tool name; "other" for "other"
	Values []int64 `json:"values"`
	Total  int64   `json:"total"`
}

// ErrorTotals are the error rates of one period.
type ErrorTotals struct {
	// APIRequests counts the model requests, failed or not, of agents that
	// record API errors; APIErrors the failed ones. APIErrors is nil when no
	// agent in scope records API errors; APIErrorRate is also nil when
	// APIRequests is below MinRateSamples.
	APIRequests  int64    `json:"api_requests"`
	APIErrors    *int64   `json:"api_errors"`
	APIErrorRate *float64 `json:"api_error_rate"`
	// ToolCalls counts the calls with a known outcome.
	ToolCalls       int64    `json:"tool_calls"`
	ToolFailures    int64    `json:"tool_failures"`
	ToolFailureRate *float64 `json:"tool_failure_rate"`
}

// LimitStats is the plan-limit block.
type LimitStats struct {
	Buckets []int64 `json:"buckets"` // start of each bucket, unix ms
	// Series has one item per agent and window length with something known
	// in the period, by agent, then shortest window first.
	Series []LimitSeries `json:"series"`
}

// LimitSeries is one plan-limit window of one agent.
type LimitSeries struct {
	Agent         string `json:"agent"`
	WindowMinutes int64  `json:"window_minutes"`
	// Used is the share of the window consumed in each bucket, in percent:
	// positive advances of each quota cycle's high-water mark summed across
	// the bucket. A window that resets within a bucket can exceed 100%. Nil
	// where nothing is known: before the first reading, and from a reset to
	// the next reading.
	Used []*float64 `json:"used"`
	// Total is the sum of Used over the period, in percent.
	Total float64 `json:"total"`
	// Max is the highest single-bucket value in Used, in percent.
	Max float64 `json:"max"`
	// First is the time of the window's earliest stored reading, unix ms.
	First int64 `json:"first"`
}

// How LimitYield cuts a plan-limit window into segments.
const (
	// YieldSegmentPercent is how far a quota cycle's used share rises within
	// one segment: readings are whole percents, so a 5% segment carries at
	// most a 20% rounding error.
	YieldSegmentPercent = 5
	// YieldModelShare is the share of a segment's tokens one model needs for
	// the segment to count toward that model. The share of a window that one
	// model used cannot be told apart in segments where several ran.
	YieldModelShare = 0.9
)

// LimitYield is how much local usage 1% of each plan-limit window bought.
// Each quota cycle in the period is cut into segments, from one reading to
// the first later reading at least YieldSegmentPercent higher, and the
// requests recorded on this machine in between are summed. Limits belong to
// the account, so only the period and the agent filter apply, and usage on
// other machines or clients makes a window look smaller.
type LimitYield struct {
	// Windows has one item per agent and window length with a segment in
	// the period, by agent, then shortest window first.
	Windows []LimitYieldWindow `json:"windows"`
}

// LimitYieldWindow is one plan-limit window of one agent.
type LimitYieldWindow struct {
	Agent         string `json:"agent"`
	WindowMinutes int64  `json:"window_minutes"`
	// Segments counts every segment; NoLocal those with no request recorded
	// on this machine, Mixed those where no model had YieldModelShare of the
	// tokens. Neither counts toward a model.
	Segments int `json:"segments"`
	NoLocal  int `json:"no_local"`
	Mixed    int `json:"mixed"`
	// Models has one row per model that dominated a segment, most segments
	// first.
	Models []LimitYieldRow `json:"models"`
	// Cycles has one item per quota cycle with a segment a model dominated,
	// oldest first.
	Cycles []LimitYieldCycle `json:"cycles"`
}

// LimitYieldRow is what 1% of a window bought with one model: per measure,
// the quantiles over the segments the model dominated of the segment's
// usage divided by how far the used share rose in it.
type LimitYieldRow struct {
	Model    string `json:"model"`
	Segments int    `json:"segments"`
	// Tokens counts all four token classes; Uncached leaves out cache reads.
	Tokens    float64 `json:"tokens"` // median
	TokensP25 float64 `json:"tokens_p25"`
	TokensP75 float64 `json:"tokens_p75"`
	Uncached  float64 `json:"uncached"` // median
	Output    float64 `json:"output"`   // median
	// CostUSD is the median API-equivalent cost; nil when a segment had
	// requests without a price.
	CostUSD *float64 `json:"cost_usd"`
}

// LimitYieldCycle is one quota cycle of a window.
type LimitYieldCycle struct {
	ResetsAt int64 `json:"resets_at"` // unix ms
	// Start is when the cycle began: ResetsAt minus the window length.
	Start  int64           `json:"start"`
	Models []LimitYieldRow `json:"models"` // the cycle's own segments only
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
	// The rest is set on model request rows only, nil or 0 elsewhere.
	// TTFTTimed counts the group's successful requests
	// with a time to first token and TTFTP50MS is their median; only Claude
	// Code requests have one so far. GenTimed counts the successful requests
	// with a timed generation stretch (gen_tokens, gen_ms) and GenTPS is the
	// median of their gen_tokens * 1000 / gen_ms.
	TTFTTimed int64    `json:"ttft_timed"`
	TTFTP50MS *int64   `json:"ttft_p50_ms"`
	GenTimed  int64    `json:"gen_timed"`
	GenTPS    *float64 `json:"gen_tps"`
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
	// TTFTMS is a request's time to first token, when known.
	TTFTMS *int64 `json:"ttft_ms,omitempty"`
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
	// Active lists the sessions with a request within the range, their
	// subagents' included, instead of those that started within it.
	Active bool   `json:"active"`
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
	BaselineCostUSD *float64 `json:"baseline_cost_usd"`
	// BaselineTokens is the same mean for the sum of the four token classes.
	// Nil exactly when BaselineCostUSD is.
	BaselineTokens *float64       `json:"baseline_tokens"`
	ByModel        []TableRow     `json:"by_model"`
	RateLimits     []RateLimitRow `json:"rate_limits"`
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
