package update

import "testing"

func TestParseVersionRejectsWhatCannotBeCompared(t *testing.T) {
	for _, s := range []string{
		"", "dev", "e88f67b", "e88f67b-dirty", "1234567", "v", "1.2", "1.2.3.4", "v1.2.x", "1..3",
		"1.2.3-", "1.2.3-beta..1", "1.2.3-be_ta", "1.2.3-beta.", "-1.2.3", "1.2.3 ", "99999999999999999999.0.0",
	} {
		if v, ok := parseVersion(s); ok {
			t.Errorf("parseVersion(%q) = %+v, want no version", s, v)
		}
	}
}

func TestVersionOrder(t *testing.T) {
	// Each entry sorts strictly before the next.
	ordered := []string{
		"0.0.9",
		"0.1.0-alpha",
		"0.1.0-alpha.1",
		"0.1.0-alpha.beta",
		"0.1.0-beta",
		"0.1.0-beta.2",
		"0.1.0-beta.10",
		"0.1.0-rc.1",
		"0.1.0",
		"v0.1.1",
		"0.9.9",
		"0.10.0",
		"1.0.0-0",
		"1.0.0-1",
		"1.0.0-a",
		"1.0.0",
		"1.0.1-alpha",
	}
	for i := 0; i+1 < len(ordered); i++ {
		a, okA := parseVersion(ordered[i])
		b, okB := parseVersion(ordered[i+1])
		if !okA || !okB {
			t.Fatalf("parse %q: %v, %q: %v", ordered[i], okA, ordered[i+1], okB)
		}
		if a.compare(b) != -1 || b.compare(a) != 1 {
			t.Errorf("%s should sort before %s", ordered[i], ordered[i+1])
		}
	}
}

func TestBuildsAfterATagCompareAsTheTag(t *testing.T) {
	for _, c := range []struct{ build, tag string }{
		{"v0.1.0-beta-3-gabc1234", "0.1.0-beta"},
		{"v0.1.0-3-gabc1234", "0.1.0"},
		{"v0.1.0-3-gabc1234-dirty", "0.1.0"},
		{"v0.1.0-rc.1-12-g0123456789ab-dirty", "0.1.0-rc.1"},
		{"v0.1.0-dirty", "0.1.0"},
		{"0.1.0+build.5", "0.1.0"},
		{"V0.1.0", ""}, // only a lowercase "v" is a prefix
	} {
		b, okB := parseVersion(c.build)
		if c.tag == "" {
			if okB {
				t.Errorf("parseVersion(%q) = %+v, want no version", c.build, b)
			}
			continue
		}
		tag, okT := parseVersion(c.tag)
		if !okB || !okT || b.compare(tag) != 0 {
			t.Errorf("%s = %+v (%v), want it equal to %s = %+v", c.build, b, okB, c.tag, tag)
		}
	}
}
