// Package detect computes the rule-based findings: habits in the usage data
// that cost tokens or cause rework, each with the sessions it is based on and
// a metric that is rechecked every week.
//
// The types in this file are also the JSON bodies of GET /findings, so their
// json tags are a contract. The rules are in docs/implementation-plan.md §13.
package detect

// Detector IDs.
const (
	CacheRebuild        = "cache_rebuild"         // a large prompt cache rebuilt after an idle gap
	PremiumReadonly     = "premium_readonly"      // the most expensive model used for read-only turns
	ContextPressure     = "context_pressure"      // sessions compacted more than once
	LargeCommandOutput  = "large_command_output"  // commands returning very large output
	ToolFailureLoop     = "tool_failure_loop"     // the same tool call failing again and again
	RateLimited         = "rate_limited"          // requests rejected by the rate limit
	LongSessions        = "long_sessions"         // unusually long sessions
	AdvisorCost         = "advisor_cost"          // share of cost spent on advisor calls
	UnverifiedEdits     = "unverified_edits"      // code changed without running a check
	OpenerWithoutAnchor = "opener_without_anchor" // opening prompts with no file, URL, image or error text
)

// Good-pattern IDs.
const (
	GoodVerifiedEdits = "verified_edits"
	GoodAnchoredOpens = "anchored_openers"
	GoodNoFailureLoop = "no_failure_loops"
	GoodNoRebuilds    = "no_cache_rebuilds"
)

// Categories for Finding.Category.
const (
	CategoryCost          = "cost"
	CategoryReliability   = "reliability"
	CategoryCollaboration = "collaboration"
	CategoryQuality       = "quality"
)

// States for Finding.State.
const (
	StateNew         = "new"          // over its threshold now, no decision yet
	StateAdopted     = "adopted"      // adopted less than 7 days ago, waiting for the recheck
	StateImproved    = "improved"     // adopted, and the metric dropped enough
	StateNotImproved = "not_improved" // adopted, and it did not
	StateIgnored     = "ignored"
)

// Impact kinds.
const (
	ImpactConfirmed = "confirmed" // money already spent that the data shows directly
	ImpactEstimated = "estimated" // a range that a change could save
	ImpactNone      = "none"
)

// Query asks for the findings as of a moment.
type Query struct {
	Now int64  `json:"now"` // unix ms
	TZ  string `json:"tz"`  // IANA zone for day boundaries; empty means UTC
}

// Result is the findings page.
type Result struct {
	// From and To bound the current window: the 7 local days ending with today.
	From     int64     `json:"from"`
	To       int64     `json:"to"`
	Findings []Finding `json:"findings"`
	Good     []Good    `json:"good"`
}

// Finding is one detector's result. The interface builds its sentences from
// ID, Params and Labels; no display text comes from the server.
type Finding struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	State    string `json:"state"`
	// Hit says whether the detector is over its threshold in the current window.
	Hit    bool   `json:"hit"`
	Metric Metric `json:"metric"`
	Impact Impact `json:"impact"`
	// Params are the numbers the text needs, keyed as documented per detector.
	Params map[string]float64 `json:"params"`
	// Labels are the names the text needs, for example a model name.
	Labels   map[string]string `json:"labels"`
	Evidence []Evidence        `json:"evidence"` // at most 5, strongest first
	// AdoptedAt and Baseline are set once the finding was adopted.
	AdoptedAt int64    `json:"adopted_at"`
	Baseline  *float64 `json:"baseline"`
	Reason    string   `json:"reason"` // why it was ignored, if the user said
}

// Metric is the number that is rechecked, over the last four 7-day windows.
type Metric struct {
	Unit string `json:"unit"` // count | percent | usd
	// Values are oldest first; the last one is the current window. Nil means
	// the window had nothing to measure.
	Values []*float64 `json:"values"`
}

// Impact is what the finding costs or could save, in US dollars.
type Impact struct {
	Kind string  `json:"kind"`
	USD  float64 `json:"usd"`  // for confirmed
	Low  float64 `json:"low"`  // for estimated
	High float64 `json:"high"` // for estimated
}

// Evidence points at one place in the data that the finding is based on.
type Evidence struct {
	SessionID string  `json:"session_id"` // a top-level session, openable in the interface
	Title     string  `json:"title"`
	Project   string  `json:"project"`
	TS        int64   `json:"ts"`    // the moment it happened: the trigger point
	Turn      int     `json:"turn"`  // 1-based index of the turn within its session; 0 when unknown
	Value     float64 `json:"value"` // the detector's own measure for this item
	Label     string  `json:"label"` // for example a tool name
}

// Good is a positive pattern that holds in the current window.
type Good struct {
	ID     string             `json:"id"`
	Params map[string]float64 `json:"params"`
}

// HabitQuery asks for the metrics of four detectors in a period, window by
// window, for the statistics page. See docs/implementation-plan.md §16.12.
type HabitQuery struct {
	From int64  `json:"from"` // inclusive, unix ms
	To   int64  `json:"to"`   // exclusive
	TZ   string `json:"tz"`   // IANA zone for day boundaries; empty means UTC
	// Agent and ProjectID limit the top-level sessions counted; a subagent
	// follows its top-level session. Empty and 0 mean all. Model and origin
	// filters do not apply to these metrics.
	Agent     string `json:"agent,omitempty"`
	ProjectID int64  `json:"project_id,omitempty"`
}

// Habits are the windows of a HabitQuery, oldest first. A period of at least
// 14 days is cut into 7-day windows stepped back from its end, as many whole
// ones as fit; a shorter period is one window.
type Habits struct {
	Windows []HabitWindow `json:"windows"`
}

// HabitWindow holds the detectors' own numbers for one window, computed as
// the findings page computes them. Shares are nil when their denominator is 0.
type HabitWindow struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
	// unverified_edits: params total, count and share.
	EditSessions    int64    `json:"edit_sessions"`
	UnverifiedEdits int64    `json:"unverified_edits"`
	UnverifiedShare *float64 `json:"unverified_share"`
	// opener_without_anchor: params total, count and share.
	Openers         int64    `json:"openers"`
	Unanchored      int64    `json:"unanchored"`
	UnanchoredShare *float64 `json:"unanchored_share"`
	// Sessions counts the top-level sessions that started in the window.
	Sessions int64 `json:"sessions"`
	// context_pressure: sessions compacted at least twice in the window.
	PressureSessions int64 `json:"pressure_sessions"`
	// long_sessions: params count and threshold.
	LongSessions  int64 `json:"long_sessions"`
	LongThreshold int64 `json:"long_threshold"`
}
