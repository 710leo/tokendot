package update

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
)

// version is a release number as semantic versioning orders it. Build
// metadata ("+…") is dropped: it does not take part in the order.
type version struct {
	major, minor, patch uint64
	pre                 []string
}

// describeSuffix is what `git describe` appends to the tag a build was made
// after: the number of commits since the tag and the commit's abbreviated hash.
var describeSuffix = regexp.MustCompile(`-[0-9]+-g[0-9a-f]{4,40}$`)

// parseVersion reads an optional "v", then MAJOR.MINOR.PATCH with an optional
// pre-release part ("-beta", "-beta.2", "-rc.1"). A `git describe` suffix
// ("-3-gabc1234", optionally followed by "-dirty") marks a build made after
// that tag, so it is read as the tag: "v0.1.0-beta-3-gabc1234" is 0.1.0-beta.
// "dev" and bare commit hashes do not parse.
func parseVersion(s string) (version, bool) {
	s = strings.TrimPrefix(s, "v")
	s, _, _ = strings.Cut(s, "+")
	s = strings.TrimSuffix(s, "-dirty")
	if loc := describeSuffix.FindStringIndex(s); loc != nil {
		s = s[:loc[0]]
	}
	core, pre, hasPre := strings.Cut(s, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return version{}, false
	}
	var nums [3]uint64
	for i, p := range parts {
		if !digits(p) {
			return version{}, false
		}
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return version{}, false
		}
		nums[i] = n
	}
	v := version{major: nums[0], minor: nums[1], patch: nums[2]}
	if hasPre {
		v.pre = strings.Split(pre, ".")
		for _, id := range v.pre {
			if !identifier(id) {
				return version{}, false
			}
		}
	}
	return v, true
}

// compare returns -1, 0 or +1 as a sorts before, with or after b. A
// pre-release sorts before its release.
func (a version) compare(b version) int {
	if c := cmp.Compare(a.major, b.major); c != 0 {
		return c
	}
	if c := cmp.Compare(a.minor, b.minor); c != 0 {
		return c
	}
	if c := cmp.Compare(a.patch, b.patch); c != 0 {
		return c
	}
	switch {
	case len(a.pre) == 0 && len(b.pre) == 0:
		return 0
	case len(a.pre) == 0:
		return 1
	case len(b.pre) == 0:
		return -1
	}
	for i := range min(len(a.pre), len(b.pre)) {
		if c := compareIdentifier(a.pre[i], b.pre[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a.pre), len(b.pre))
}

// compareIdentifier orders two pre-release identifiers: numbers by value,
// before words, and words in ASCII order.
func compareIdentifier(a, b string) int {
	an, bn := digits(a), digits(b)
	switch {
	case an && bn:
		// By length first, so that numbers of any size compare without overflow.
		a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
		if c := cmp.Compare(len(a), len(b)); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	case an:
		return -1
	case bn:
		return 1
	}
	return strings.Compare(a, b)
}

func digits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func identifier(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-') {
			return false
		}
	}
	return true
}
