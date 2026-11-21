package store

import "testing"

func TestMissCause(t *testing.T) {
	const (
		hour = 60 * minute
		big  = 100_000
	)
	for _, c := range []struct {
		name            string
		first           bool
		gap, miss, side int64
		want            string
	}{
		{"first request", true, 0, big, big, MissStart},
		{"first request, small", true, 0, 0, 0, MissStart},
		{"first ignores the gap", true, 2 * hour, big, big, MissStart},
		{"too few tokens", false, 2 * hour, RebuildMinTokens - 1, RebuildMinTokens - 1, MissAppend},
		{"just enough tokens", false, 2 * hour, RebuildMinTokens, RebuildMinTokens, MissIdleLong},
		{"exactly half missed", false, 2 * hour, 40_000, 80_000, MissIdleLong},
		{"just under half missed", false, 2 * hour, 40_000, 80_001, MissAppend},
		{"nothing missed", false, 2 * hour, 0, big, MissAppend},
		{"60 minutes", false, hour, big, big, MissIdleLong},
		{"just under 60 minutes", false, hour - 1, big, big, MissIdleShort},
		{"5 minutes", false, 5 * minute, big, big, MissIdleShort},
		{"just under 5 minutes", false, 5*minute - 1, big, big, MissOther},
		{"same moment", false, 0, big, big, MissOther},
	} {
		if got := MissCause(c.first, c.gap, c.miss, c.side); got != c.want {
			t.Errorf("%s: MissCause(%v, %d, %d, %d) = %s, want %s", c.name, c.first, c.gap, c.miss, c.side, got, c.want)
		}
	}
	for cause, want := range map[string]bool{MissAppend: false, MissStart: false, MissIdleLong: true, MissIdleShort: true, MissOther: true} {
		if IsRebuild(cause) != want {
			t.Errorf("IsRebuild(%s) = %v", cause, !want)
		}
	}
}
