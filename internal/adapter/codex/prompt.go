package codex

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/710leo/tokendot/internal/model"
)

// Prompt flags. Go's \w and \b are ASCII
// only, so a CJK character next to a path or keyword acts as a boundary and
// paths embedded in Chinese text without spaces still match.
var (
	// URLs are removed before looking for paths so their path part is not
	// counted. A URL ends at whitespace or the first non-ASCII character.
	urlRe = regexp.MustCompile(`https?://[!-~]+`)
	// Two or more segments, optionally after ~/, ./, ../ or /. Each segment
	// needs a letter, so dates like 2026/11/19 are not paths. The leading
	// class keeps a match from starting in the middle of a longer token.
	pathRe = regexp.MustCompile(`(?:^|[^\w/.~-])(?:~/|\.\.?/|/)?[\w.-]*[A-Za-z][\w.-]*/[\w.-]*[A-Za-z]`)
	// Windows paths, which have no slash: a drive path (C:\repo) or a UNC
	// path (\\server\share). As with pathRe, a match does not start inside a
	// longer token and its first two segments need a letter, the drive ("C:")
	// being one. So the drive letter starts a word and the escapes in
	// "Error:\n" or "key:\t" are not taken for one; the two backslashes of a
	// UNC path do not follow a third. LaTeX (\frac) and regular expressions
	// (\d+\.\d+) have neither form.
	winPathRe = regexp.MustCompile(`(?:^|[^\w/.~\\-])(?:[A-Za-z]:|\\\\[\w.~-]*[A-Za-z][\w.~-]*)\\[\w.~-]*[A-Za-z]`)
	// A file name with a common code extension.
	extRe = regexp.MustCompile(`(?i)(?:^|[^\w.-])[\w.-]*\w\.(?:go|ts|tsx|js|jsx|py|rs|java|kt|swift|c|h|cpp|md|json|yaml|yml|toml|sql|sh|html|css|vue)(?:$|[^\w])`)
	// An @ file reference such as @docs/plan or @config.local. The @ must not
	// follow a word character, which leaves e-mail addresses out.
	atRe = regexp.MustCompile(`(?:^|[^\w@])@[\w~-]*[./][\w./-]*\w`)
	// Only a left boundary: "errors" and "Exception:" count, "terror" does not.
	errRe = regexp.MustCompile("(?i)```|\\b(?:error|exception|traceback|panic:|fatal|failed)")
	// A slash command such as /review or /plugin:cmd. A path like /a/b is not
	// one: the name must be followed by whitespace or the end of the text.
	commandRe = regexp.MustCompile(`^/[A-Za-z][\w:-]*(\s|$)`)
	// Context Codex injects as a user message, such as <heartbeat> or
	// <environment_context>. <command-name> has a hyphen and never matches.
	injectedRe = regexp.MustCompile(`^<[a-z_]+>`)
)

// errWordsZH are the Chinese error words, matched as plain substrings.
var errWordsZH = []string{"报错", "错误", "异常", "失败", "崩溃", "堆栈"}

func hasErrorText(text string) bool {
	if errRe.MatchString(text) {
		return true
	}
	for _, w := range errWordsZH {
		if strings.Contains(text, w) {
			return true
		}
	}
	return false
}

func isCommand(trimmed string) bool {
	return strings.HasPrefix(trimmed, "<command-name>") || strings.HasPrefix(trimmed, "<command-message>") ||
		commandRe.MatchString(trimmed)
}

// isInjected reports whether a user message is context Codex added rather
// than something the user typed. trimmed has no leading whitespace.
func isInjected(trimmed string) bool {
	return injectedRe.MatchString(trimmed) && !isCommand(trimmed)
}

// promptFlags returns the Prompt* bits for a prompt's text. hasImage says
// whether the prompt carried an image block.
func promptFlags(text string, hasImage bool) int {
	flags := 0
	stripped := urlRe.ReplaceAllString(text, " ")
	if pathRe.MatchString(stripped) || extRe.MatchString(stripped) || atRe.MatchString(stripped) ||
		strings.Contains(stripped, `\`) && winPathRe.MatchString(stripped) {
		flags |= model.PromptHasPath
	}
	if strings.Contains(text, "http://") || strings.Contains(text, "https://") {
		flags |= model.PromptHasURL
	}
	if hasImage {
		flags |= model.PromptHasImage
	}
	if hasErrorText(text) {
		flags |= model.PromptHasErrorText
	}
	if isCommand(strings.TrimLeftFunc(text, unicode.IsSpace)) {
		flags |= model.PromptIsCommand
	}
	return flags
}

// verifyExprs are the four expressions that mark a command as verifying the
// work, as written. They are
// compiled into one case-insensitive alternation so a large tool input is
// scanned once rather than four times.
var verifyExprs = []string{
	`\b(go|cargo|npm|pnpm|yarn|bun|deno|dotnet|mvn|gradle|gradlew)\s+(run\s+)?(test|build|check|vet|lint|typecheck|tsc)\b`,
	`\b(pytest|jest|vitest|mocha|rspec|phpunit|tox|nox|ctest|golangci-lint|eslint|tsc|mypy|ruff|flake8|shellcheck|clippy)\b`,
	`\bmake\s+(test|check|build|lint|verify)\b`,
	`\b(xcodebuild|swift)\s+(test|build)\b`,
}

var verifyRe = regexp.MustCompile(`(?i)(?:` + strings.Join(verifyExprs, `)|(?:`) + `)`)

// escapedSpace turns the two-character escapes \n, \t and \r into spaces.
// Commands inside function_call arguments and inside the JavaScript of a
// custom tool call are string literals, so "cd web\nnpm test" would put a
// word character right before "npm" and defeat the \b in the expressions.
var escapedSpace = strings.NewReplacer(`\n`, " ", `\t`, " ", `\r`, " ")

// isVerify reports whether an exec call's input runs tests, a build or a
// linter.
func isVerify(input string) bool {
	if !mayVerify(input) {
		return false
	}
	return verifyRe.MatchString(escapedSpace.Replace(input))
}

// verifyWords holds a substring that every match of verifyRe contains: each
// expression ends in, or consists of, one of these words. Checking them with
// fast substring search first skips the regex, which is slow on the large
// inputs of file-writing calls, for most inputs.
var verifyWords = []string{
	"test", "build", "check", "vet", "lint", "tsc", "verify", "mocha", "rspec",
	"phpunit", "tox", "nox", "mypy", "ruff", "flake8", "clippy",
}

func mayVerify(input string) bool {
	// (?i) also folds the long s (U+017F) to s, which ToLower does not.
	if strings.ContainsRune(input, '\u017f') {
		return true
	}
	lower := strings.ToLower(input)
	for _, w := range verifyWords {
		if strings.Contains(lower, w) {
			return true
		}
	}
	return false
}

// userPrompt reads a user message's content blocks: the character count of
// its input_text blocks joined, its flags, and whether it is injected
// context rather than a prompt. The text is dropped here so it never reaches
// a record.
func userPrompt(content []byte) (chars, flags int, injected bool) {
	var b strings.Builder
	hasImage := false
	elements(content, func(item []byte) {
		if len(item) == 0 || item[0] != '{' {
			return
		}
		var typ string
		var text []byte
		members(item, func(key, val []byte) {
			switch string(key) {
			case "type":
				typ = stringValue(val)
			case "text":
				text = val
			}
		})
		switch typ {
		case "input_text":
			b.WriteString(stringValue(text))
		case "input_image":
			hasImage = true
		}
	})
	text := b.String()
	if isInjected(strings.TrimSpace(text)) {
		return 0, 0, true
	}
	return utf8.RuneCountInString(text), promptFlags(text, hasImage), false
}
