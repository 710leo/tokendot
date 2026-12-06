package claudecode

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/710leo/tokendot/internal/model"
)

// Prompt rules. RE2's \w and \b are
// ASCII-only, which is what lets a path or file name embedded in Chinese text
// without spaces still stand out from its neighbours.
var (
	// URLs are removed before looking for paths so that their slashes and
	// .html endings do not count. Only printable ASCII is taken as part of a
	// URL, so Chinese text right after it survives.
	urlRE = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.\-]*://[!-~]*`)
	// A run of path characters with at least one slash; hasPath then checks
	// that two of its segments contain a letter, which rules out a lone "/"
	// and dates like 2026/11/19.
	pathRE = regexp.MustCompile(`[\w.~\-]*(?:/[\w.\-]*)+`)
	// Windows paths, which have no slash: a drive path (C:\repo\main.go) and
	// a UNC path (\\server\share). The drive letter must start a word, so the
	// escapes in "Error:\n" or "key:\t" are not taken for one, and the two
	// backslashes of a UNC path must not follow a third. LaTeX (\frac) and
	// regular expressions (\d+\.\d+) have neither form. hasPath then asks
	// the same two segments with a letter as of a slash path, the drive
	// ("C:") being one of them.
	drivePathRE = regexp.MustCompile(`\b[A-Za-z]:(?:\\[\w.~\-]+)+`)
	uncPathRE   = regexp.MustCompile(`(?:^|[^\\])(\\\\[\w.~\-]+(?:\\[\w.~\-]+)+)`)
	extRE       = regexp.MustCompile(`(?i)[\w\-][\w.\-]*\.(?:go|ts|tsx|js|jsx|py|rs|java|kt|swift|c|h|cpp|md|json|yaml|yml|toml|sql|sh|html|css|vue)\b`)
	// An @ mention, but not the middle of an e-mail address.
	atFileRE = regexp.MustCompile(`(?:^|[^\w@])@[\w.~/\-]+`)
	errorRE  = regexp.MustCompile("(?i)```|error|exception|traceback|panic:|fatal|failed|报错|错误|异常|失败|崩溃|堆栈")
	// A slash command is a slash and a name, then whitespace or the end, so a
	// prompt that opens with an absolute path is not one.
	slashCmdRE = regexp.MustCompile(`^/[A-Za-z][\w:-]*(\s|$)`)
	letterRE   = regexp.MustCompile(`[A-Za-z]`)

	// verifyREs are the four expressions that mark a command as verifying the
	// work, used as written.
	verifyREs = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(go|cargo|npm|pnpm|yarn|bun|deno|dotnet|mvn|gradle|gradlew)\s+(run\s+)?(test|build|check|vet|lint|typecheck|tsc)\b`),
		regexp.MustCompile(`(?i)\b(pytest|jest|vitest|mocha|rspec|phpunit|tox|nox|ctest|golangci-lint|eslint|tsc|mypy|ruff|flake8|shellcheck|clippy)\b`),
		regexp.MustCompile(`(?i)\bmake\s+(test|check|build|lint|verify)\b`),
		regexp.MustCompile(`(?i)\b(xcodebuild|swift)\s+(test|build)\b`),
	}
)

// promptFlags classifies the text of a prompt record. Only the bits leave this
// function; the text is not kept.
func (c content) promptFlags() int {
	var text string
	hasImage := false
	if c.isString {
		text = c.str
	} else {
		var parts []string
		for _, b := range c.blocks {
			switch b.Type {
			case "text":
				parts = append(parts, blockText(b))
			case "image":
				hasImage = true
			}
		}
		// Joined with newlines, not as PromptChars does, so that two blocks
		// cannot fuse into one path.
		text = strings.Join(parts, "\n")
	}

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

// execCommand returns the command a shell tool call runs, the text the verify
// and output rules judge; "" for any other tool.
func execCommand(kind string, input json.RawMessage) string {
	if kind != model.ToolExec {
		return ""
	}
	var in struct {
		Command string `json:"command"`
	}
	if !decode(input, &in) {
		return ""
	}
	return in.Command
}

// verify reports whether a command runs tests, a build, a linter or a type
// check.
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
