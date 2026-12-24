package codex

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Output rules: the lines an
// apply_patch call changes, and whether a command commits or opens a pull
// request.
//
// The boundaries are written out instead of \b, which in Go only knows ASCII:
// with \b, "Git commit" right after a Chinese word in a script's prose counts
// as a command.
var (
	gitCommitRe = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])git\s+(?:-[cC]\s+\S+\s+)*commit(?:$|[^\p{L}\p{N}_])`)
	prCreateRe  = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])gh\s+pr\s+create(?:$|[^\p{L}\p{N}_])`)
)

// commandFlags reports whether an exec call's input commits or opens a pull
// request. It reads the same text as isVerify, for the same reason.
func commandFlags(input string) (commit, pr bool) {
	// Every match contains "commit" or "create", whose letters have no case
	// variants outside ASCII, so checking for them first skips the copy and
	// the regex for most inputs.
	mayCommit, mayPR := containsFoldASCII(input, "commit"), containsFoldASCII(input, "create")
	if !mayCommit && !mayPR {
		return false, false
	}
	text := escapedSpace.Replace(input)
	return mayCommit && gitCommitRe.MatchString(text), mayPR && prCreateRe.MatchString(text)
}

const beginPatch = "*** Begin Patch"

// patchText returns the patch an apply_patch call carries. A custom tool call
// gives it as is; a function call gives JSON arguments, whose string member
// holding the patch is taken without guessing its name. ok is false when the
// input holds no patch.
func patchText(input string) (string, bool) {
	if t := strings.TrimSpace(input); strings.HasPrefix(t, "{") {
		if b := []byte(t); json.Valid(b) {
			var patch string
			members(b, func(key, val []byte) {
				if patch == "" {
					if s := stringValue(val); strings.Contains(s, beginPatch) {
						patch = s
					}
				}
			})
			return patch, patch != ""
		}
	}
	return input, strings.Contains(input, beginPatch)
}

const endPatch = "*** End Patch"

// scriptPatches returns the patches inside the script of an exec call. Codex
// changes files from there, with tools.apply_patch or the apply_patch command,
// and records no call of its own for it. In a script the patch stands in a
// template literal as it is, or in a string literal with its newlines escaped,
// once for each level of quoting. A script that only mentions the format has
// no file header after the first line, or no end.
func scriptPatches(script string) []string {
	var out []string
	for {
		i := strings.Index(script, beginPatch)
		if i < 0 {
			return out
		}
		script = script[i:]
		n := strings.Index(script, endPatch)
		if n < 0 {
			return out
		}
		patch := script[:n+len(endPatch)]
		script = script[n:]
		rest := patch[len(beginPatch):]
		if quoted := strings.TrimLeft(rest, `\`); len(quoted) < len(rest) && strings.HasPrefix(quoted, "n") {
			patch = strings.ReplaceAll(patch, rest[:len(rest)-len(quoted)+1], "\n")
			rest = patch[len(beginPatch):]
		}
		if strings.HasPrefix(strings.TrimLeft(rest, " \r"), "\n*** ") {
			out = append(out, patch)
		}
	}
}

// patchLines counts the lines a patch adds and removes. Lines of an added
// file and changed lines of an updated one start with "+" or "-"; the
// "***" headers and "@@" lines do not. A deleted file lists none of its
// lines, so it adds nothing.
func patchLines(patch string) (added, removed int) {
	deleting := false
	for len(patch) > 0 {
		line := patch
		if i := strings.IndexByte(patch, '\n'); i >= 0 {
			line, patch = patch[:i], patch[i+1:]
		} else {
			patch = ""
		}
		switch {
		case strings.HasPrefix(line, "***"):
			if strings.HasPrefix(line, endPatch) {
				return added, removed
			}
			deleting = strings.HasPrefix(line, "*** Delete File:")
		case deleting:
		case strings.HasPrefix(line, "+"):
			added++
		case strings.HasPrefix(line, "-"):
			removed++
		}
	}
	return added, removed
}
