package dsh

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/710leo/tokendot/internal/model"
)

// Prompt, verify and output rules.
var (
	urlRE  = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.\-]*://[!-~]*`)
	pathRE = regexp.MustCompile(`[\w.~\-]*(?:/[\w.\-]*)+`)
	// Windows drive (C:\repo) and UNC (\\server\share) paths, read as in
	// the Claude Code adapter: the drive letter starts a word, so "Error:\n"
	// is not one, and a UNC path's two backslashes do not follow a third.
	drivePathRE = regexp.MustCompile(`\b[A-Za-z]:(?:\\[\w.~\-]+)+`)
	uncPathRE   = regexp.MustCompile(`(?:^|[^\\])(\\\\[\w.~\-]+(?:\\[\w.~\-]+)+)`)
	extRE       = regexp.MustCompile(`(?i)[\w\-][\w.\-]*\.(?:go|ts|tsx|js|jsx|py|rs|java|kt|swift|c|h|cpp|md|json|yaml|yml|toml|sql|sh|html|css|vue)\b`)
	atFileRE    = regexp.MustCompile(`(?:^|[^\w@])@[\w.~/\-]+`)
	errorRE     = regexp.MustCompile("(?i)```|error|exception|traceback|panic:|fatal|failed|报错|错误|异常|失败|崩溃|堆栈")
	slashCmdRE  = regexp.MustCompile(`^/[A-Za-z][\w:-]*(\s|$)`)
	letterRE    = regexp.MustCompile(`[A-Za-z]`)

	verifyREs = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(go|cargo|npm|pnpm|yarn|bun|deno|dotnet|mvn|gradle|gradlew)\s+(run\s+)?(test|build|check|vet|lint|typecheck|tsc)\b`),
		regexp.MustCompile(`(?i)\b(pytest|jest|vitest|mocha|rspec|phpunit|tox|nox|ctest|golangci-lint|eslint|tsc|mypy|ruff|flake8|shellcheck|clippy)\b`),
		regexp.MustCompile(`(?i)\bmake\s+(test|check|build|lint|verify)\b`),
		regexp.MustCompile(`(?i)\b(xcodebuild|swift)\s+(test|build)\b`),
	}

	gitCommitRE = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])git\s+(?:-[cC]\s+\S+\s+)*commit(?:$|[^\p{L}\p{N}_])`)
	prCreateRE  = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])gh\s+pr\s+create(?:$|[^\p{L}\p{N}_])`)
)

func promptFlags(text string, hasImage bool) int {
	flags := 0
	if hasPath(text) {
		flags |= model.PromptHasPath
	}
	if strings.Contains(text, "http://") || strings.Contains(text, "https://") {
		flags |= model.PromptHasURL
	}
	if hasImage {
		flags |= model.PromptHasImage
	}
	if errorRE.MatchString(text) {
		flags |= model.PromptHasErrorText
	}
	if t := strings.TrimLeft(text, " \t\r\n"); slashCmdRE.MatchString(t) ||
		strings.HasPrefix(t, "<command-name>") || strings.HasPrefix(t, "<command-message>") {
		flags |= model.PromptIsCommand
	}
	return flags
}

func hasPath(text string) bool {
	text = urlRE.ReplaceAllString(text, " ")
	if extRE.MatchString(text) || atFileRE.MatchString(text) {
		return true
	}
	for _, m := range pathRE.FindAllString(text, -1) {
		if letterSegments(m, "/") >= 2 {
			return true
		}
	}
	if !strings.Contains(text, `\`) {
		return false
	}
	for _, m := range drivePathRE.FindAllString(text, -1) {
		if letterSegments(m, `\`) >= 2 {
			return true
		}
	}
	for _, m := range uncPathRE.FindAllStringSubmatch(text, -1) {
		if letterSegments(m[1], `\`) >= 2 {
			return true
		}
	}
	return false
}

// letterSegments counts the parts of a path between separators that contain
// a letter.
func letterSegments(path, sep string) int {
	n := 0
	for _, seg := range strings.Split(path, sep) {
		if letterRE.MatchString(seg) {
			n++
		}
	}
	return n
}

// execCommand returns the shell command of an exec tool call.
func execCommand(kind string, args json.RawMessage) string {
	if kind != model.ToolExec || len(args) == 0 {
		return ""
	}
	var in struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(args, &in) != nil {
		return ""
	}
	return in.Command
}

func verify(cmd string) bool {
	if cmd == "" {
		return false
	}
	for _, re := range verifyREs {
		if re.MatchString(cmd) {
			return true
		}
	}
	return false
}

func gitCommit(cmd string) bool {
	return containsFoldASCII(cmd, "commit") && gitCommitRE.MatchString(cmd)
}

func prCreate(cmd string) bool {
	return containsFoldASCII(cmd, "create") && prCreateRE.MatchString(cmd)
}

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

// editLines estimates the lines added and removed by dsh's file tools from
// their arguments: edit (old_string, new_string), write (content, counted
// as all added), str_replace_editor (create, str_replace and insert) and
// apply_patch (input). The counts are attached to the call only once its
// result succeeds.
func editLines(name string, args json.RawMessage) (added, removed int, ok bool) {
	if len(args) == 0 {
		return 0, 0, false
	}
	var in struct {
		Content   *string `json:"content"`
		OldString *string `json:"old_string"`
		NewString *string `json:"new_string"`
		Command   string  `json:"command"`
		FileText  *string `json:"file_text"`
		OldStr    *string `json:"old_str"`
		NewStr    *string `json:"new_str"`
		Input     *string `json:"input"`
	}
	if json.Unmarshal(args, &in) != nil {
		return 0, 0, false
	}
	switch name {
	case "write":
		if in.Content == nil {
			return 0, 0, false
		}
		return lineCount(*in.Content), 0, true
	case "edit":
		if in.OldString == nil || in.NewString == nil {
			return 0, 0, false
		}
		a, r := diffLines(*in.OldString, *in.NewString)
		return a, r, true
	case "str_replace_editor":
		switch in.Command {
		case "create":
			if in.FileText != nil {
				return lineCount(*in.FileText), 0, true
			}
		case "str_replace":
			if in.OldStr != nil {
				newStr := ""
				if in.NewStr != nil {
					newStr = *in.NewStr
				}
				a, r := diffLines(*in.OldStr, newStr)
				return a, r, true
			}
		case "insert":
			if in.NewStr != nil {
				return lineCount(*in.NewStr), 0, true
			}
		}
	case "apply_patch":
		if in.Input != nil && strings.Contains(*in.Input, "*** Begin Patch") {
			a, r := patchLines(*in.Input)
			return a, r, true
		}
	}
	return 0, 0, false
}

// patchLines counts the lines an apply_patch patch adds and removes. Lines
// of an added file and changed lines of an updated one start with "+" or
// "-"; the "***" headers and "@@" lines do not. A deleted file lists none
// of its lines, so it adds nothing.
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
			if strings.HasPrefix(line, "*** End Patch") {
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

func lineCount(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// diffLines counts lines added and removed between oldText and newText using
// common prefix/suffix trimming plus an LCS pass for typical edit sizes.
func diffLines(oldText, newText string) (added, removed int) {
	a := splitLines(oldText)
	b := splitLines(newText)
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	if len(a) == 0 || len(b) == 0 {
		return len(b), len(a)
	}
	if len(a)*len(b) > 100_000 {
		return len(b), len(a)
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				cur[j] = prev[j-1] + 1
			} else if prev[j] >= cur[j-1] {
				cur[j] = prev[j]
			} else {
				cur[j] = cur[j-1]
			}
		}
		prev, cur = cur, prev
	}
	lcs := prev[len(b)]
	return len(b) - lcs, len(a) - lcs
}
