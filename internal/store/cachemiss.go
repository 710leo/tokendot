package store

// This file is part of the contract: the statistics queries and the
// cache_rebuild detector both classify with MissCause, so the cache block and
// the findings page agree. The rule is in docs/implementation-plan.md §16.3.

// What makes a request a cache rebuild, and how long it sat idle before.
const (
	// RebuildMinShare is the least part of a request's input side that must
	// have missed the cache, and RebuildMinTokens the least amount.
	RebuildMinShare  = 0.5
	RebuildMinTokens = 20_000
	// A rebuild this long after the previous request followed an idle gap:
	// the short one outlasts the 5-minute cache, the long one the 1-hour cache.
	RebuildShortGapMS = 5 * 60 * 1000
	RebuildLongGapMS  = 60 * 60 * 1000
)

// MissCause says why the input of one successful model request missed the
// prompt cache. first reports that its session has no earlier request; gapMS
// is the time since the previous one and is ignored when first is set. miss
// is the request's input + cache write tokens and inputSide is miss plus its
// cache read tokens. The previous request is the one before it in the same
// physical session (a subagent has its own cache), whatever its model, origin
// or place relative to the queried period.
func MissCause(first bool, gapMS, miss, inputSide int64) string {
	if first {
		return MissStart
	}
	if miss < RebuildMinTokens || float64(miss) < RebuildMinShare*float64(inputSide) {
		return MissAppend
	}
	switch {
	case gapMS >= RebuildLongGapMS:
		return MissIdleLong
	case gapMS >= RebuildShortGapMS:
		return MissIdleShort
	}
	return MissOther
}

// IsRebuild reports whether a cause is one of the three rebuild causes.
func IsRebuild(cause string) bool {
	return cause == MissIdleLong || cause == MissIdleShort || cause == MissOther
}
