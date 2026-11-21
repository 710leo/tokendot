package store

// This file is part of the contract: thresholds and lists that the statistics
// queries share with the detectors, so the two pages count the same things.
// See docs/implementation-plan.md §16.7.

const (
	// LoopMinFailures is how many times the same tool call (same top-level
	// session, tool name and input hash) must fail within a period to count
	// as a failure loop.
	LoopMinFailures = 3
	// LargeResultChars is the length from which a tool result counts as large.
	LargeResultChars = 20_000
)

// AskTools are the tools that wait for the user's answer. Their time is
// "waiting for the user" in TurnStats, not tool time.
var AskTools = []string{"AskUserQuestion", "ExitPlanMode", "request_user_input", "request_user_input_async"}
