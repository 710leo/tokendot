package claudecode

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/710leo/tokendot/internal/model"
)

// Output rules: the lines a tool
// call changed, and whether a command committed or opened a pull request.
//
// The boundaries are written out instead of \b, which in Go only knows ASCII:
// with \b, "Git commit" right after a Chinese word in a script's prose counts
// as a command.
var (
	gitCommitRE = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])git\s+(?:-[cC]\s+\S+\s+)*commit(?:$|[^\p{L}\p{N}_])`)
	prCreateRE  = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])gh\s+pr\s+create(?:$|[^\p{L}\p{N}_])`)
)

// gitCommit and prCreate judge a shell command. Every match contains "commit"
// or "create", whose letters have no case variants outside ASCII, so a
// substring check skips the regex for most commands, long heredocs included.
func gitCommit(cmd string) bool {
	return containsFoldASCII(cmd, "commit") && gitCommitRE.MatchString(cmd)
}

func prCreate(cmd string) bool {
	return containsFoldASCII(cmd, "create") && prCreateRE.MatchString(cmd)
}

// containsFoldASCII reports whether s contains lower, a lowercase ASCII
// word, in any letter case.
func containsFoldASCII(s, lower string) bool {
	n := len(lower)
	for i := 0; i+n <= len(s); i++ {
		if s[i]|0x20 != lower[0] {
			continue
		}
		j := 1
		for j < n && s[i+j]|0x20 == lower[j] {
			j++
		}
		if j == n {
			return true
		}
	}
	return false
}

// hunk is one block of a patch as Claude Code writes it in structuredPatch
// and bashEditDiff: changed lines start with "+" or "-", context with a space.
type hunk struct {
	Lines []string `json:"lines"`
}

// toolResult is the part of a toolUseResult the rules read. The patches stay
// raw until their shape is checked, so a value of an unexpected type is
// ignored rather than taken for an empty patch.
type toolResult struct {
	Type            string          `json:"type"`
	StructuredPatch json.RawMessage `json:"structuredPatch"`
	BashEditDiff    json.RawMessage `json:"bashEditDiff"`
	GitOperation    struct {
		Commit json.RawMessage `json:"commit"`
		PR     struct {
			Action string `json:"action"`
		} `json:"pr"`
	} `json:"gitOperation"`
}

// resultMarkers holds a substring that every toolUseResult the rules read
// contains. Checking for them first skips decoding the large results of Read
// and Grep calls.
var resultMarkers = [][]byte{[]byte("structuredPatch"), []byte("bashEditDiff"), []byte("gitOperation"), []byte(`"create"`)}

// readToolResult reads the raw toolUseResult of a tool call: the lines it
// added and removed, nil when it changed nothing that can be counted, the
// extensions of the files a command changed, and whether git reported a commit or a new pull request. Failed and rejected
// calls write a string instead of an object and get nothing.
func readToolResult(raw []byte) (added, removed *int, exts string, commit, pr bool) {
	if len(raw) == 0 || raw[0] != '{' {
		return nil, nil, "", false, false
	}
	marked := false
	for _, m := range resultMarkers {
		if bytes.Contains(raw, m) {
			marked = true
			break
		}
	}
	var r toolResult
	if !marked || !decode(raw, &r) {
		return nil, nil, "", false, false
	}
	commit = r.GitOperation.Commit != nil
	pr = r.GitOperation.PR.Action == "created"

	var patch []hunk
	counted := false
	if isArray(r.StructuredPatch) {
		decode(r.StructuredPatch, &patch)
		counted = true
	}
	hunks := patch
	// A command that changed files (sed -i, a script) carries the diff of each
	// file; all of it counts towards that command.
	if isObject(r.BashEditDiff) {
		var d struct {
			Files []struct {
				FilePath string `json:"filePath"`
				Hunks    []hunk `json:"hunks"`
			} `json:"files"`
		}
		decode(r.BashEditDiff, &d)
		var files []string
		for _, f := range d.Files {
			hunks = append(hunks, f.Hunks...)
			files = append(files, f.FilePath)
		}
		exts = model.FileExts(files...)
		counted = true
	}
	var a, del int
	for _, h := range hunks {
		for _, l := range h.Lines {
			switch {
			case strings.HasPrefix(l, "+"):
				a++
			case strings.HasPrefix(l, "-"):
				del++
			}
		}
	}
	// Write leaves the patch of a new file empty; the file's lines are the
	// lines added. The content is decoded only here, as it is the whole file.
	if r.Type == "create" && len(patch) == 0 {
		var c struct {
			Content string `json:"content"`
		}
		decode(raw, &c)
		a += lineCount(c.Content)
		counted = true
	}
	if !counted {
		return nil, nil, exts, commit, pr
	}
	return &a, &del, exts, commit, pr
}

// lineCount counts the lines of a file body: a final newline ends the last
// line rather than starting another, and an empty body has none.
func lineCount(s string) int {
	n := strings.Count(s, "\n")
	if s != "" && !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

func isArray(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && raw[0] == '['
}

func isObject(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && raw[0] == '{'
}
