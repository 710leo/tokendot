package claudecode

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

// stringPrompt builds the content of a plain-string prompt.
func stringPrompt(s string) content {
	raw, _ := json.Marshal(s)
	return parseContent(raw)
}

func TestPromptFlags(t *testing.T) {
	const (
		path  = model.PromptHasPath
		url   = model.PromptHasURL
		image = model.PromptHasImage
		errT  = model.PromptHasErrorText
		cmd   = model.PromptIsCommand
	)
	cases := []struct {
		name   string
		prompt string
		bit    int
		want   bool
	}{
		// Paths.
		{"relative path", "look at internal/store please", path, true},
		{"dot path", "run ./scripts/build now", path, true},
		{"home path", "edit ~/notes/todo", path, true},
		{"absolute path", "check /etc/hosts", path, true},
		{"chinese around path", "帮我看看internal/model里的定义", path, true},
		{"chinese around file", "修改main.go里的函数", path, true},
		{"windows path by extension", `fix src\pkg\a.go`, path, true},
		{"uppercase extension", "update README.MD", path, true},
		{"at mention", "explain @parse", path, true},
		{"at mention chinese", "看一下@docs/plan的内容", path, true},
		{"url is not a path", "see https://example.com/docs/page", path, false},
		{"url then chinese is not a path", "参考https://example.com/a/b然后告诉我", path, false},
		{"url with html is not a path", "open https://example.com/index.html", path, false},
		{"lone slash", "use / as separator", path, false},
		{"date", "deadline 2026/11/19", path, false},
		{"single segment", "the src/ folder", path, false},
		{"email is not a mention", "mail dev@example", path, false},
		{"plain chinese", "这个函数为什么这么慢", path, false},
		{"no extension word", "go to the store", path, false},
		{"windows drive path", `look in C:\repo\web`, path, true},
		{"windows drive path, one folder", `cd D:\work`, path, true},
		{"windows drive path in chinese", `打开C:\Users\me看看`, path, true},
		{"windows drive path with forward slashes", "look in C:/repo/web", path, true},
		{"windows short name", `C:\PROGRA~1\Git`, path, true},
		{"unc path", `copy it to \\server\share`, path, true},
		{"unc path with folders", `看下\\fs01\team\docs里的东西`, path, true},
		{"prompt opening with a drive path", `C:\repo\web 报错`, path, true},
		{"escape after a word", `print "Error:\n" and "key:\t"`, path, false},
		{"latex", `simplify \frac{a}{b} + \sqrt{x}`, path, false},
		{"regular expression", `match \d+\.\d+ or \w+\s*`, path, false},
		{"lone backslash", `use \ to escape`, path, false},
		{"line continuation", "go build \\\n  ./cmd", path, false},
		{"latex line break before a command", `a \\\alpha\beta`, path, false},
		{"drive root", `format D:\ please`, path, false},
		{"drive path without letters", `C:\2026\11`, path, false},

		// URLs.
		{"https", "read https://example.com", url, true},
		{"http in chinese", "打开http://localhost:8080看看", url, true},
		{"no scheme", "example.com is down", url, false},
		{"ftp", "ftp://example.com/file", url, false},

		// Error text.
		{"fenced code", "here:\n```\nx := 1\n```", errT, true},
		{"error word", "got an Error when saving", errT, true},
		{"type error", "TypeError: x is undefined", errT, true},
		{"exception", "NullPointerException at line 3", errT, true},
		{"traceback", "Traceback (most recent call last):", errT, true},
		{"panic", "panic: runtime error", errT, true},
		{"fatal", "FATAL: database down", errT, true},
		{"failed chinese", "测试failed了，帮我看看", errT, true},
		{"panic without colon", "don't panic", errT, false},
		{"single backticks", "use `go vet`", errT, false},
		{"calm chinese", "请帮我重构这个模块", errT, false},
		{"chinese baocuo", "运行时报错了", errT, true},
		{"chinese cuowu", "这里有个错误", errT, true},
		{"chinese yichang", "抛出异常", errT, true},
		{"chinese shibai", "构建失败", errT, true},
		{"chinese bengkui", "应用崩溃了", errT, true},
		{"chinese duizhan", "看这个堆栈", errT, true},
		{"chinese no error word", "把这个按钮改成蓝色", errT, false},

		// Commands.
		{"slash command", "/review the diff", cmd, true},
		{"command tag", "<command-name>/clear</command-name>", cmd, true},
		{"command message", "<command-message>init is analyzing</command-message>", cmd, true},
		{"leading space", "  /help", cmd, true},
		{"not at start", "please run /review", cmd, false},
		{"chinese", "运行一下测试", cmd, false},
		{"bare command", "/model", cmd, true},
		{"command with arg", "/cpr 123", cmd, true},
		{"plugin command", "/plugin:skill arg", cmd, true},
		{"absolute path prompt", "/Users/x/a.go 报错", cmd, false},
		{"absolute path only", "/tmp/a", cmd, false},
		{"absolute path prompt keeps path", "/Users/x/a.go 报错", path, true},
		{"tmp path keeps path", "/tmp/a", path, true},
		{"drive path prompt", `C:\repo\web 报错`, cmd, false},
		{"unc path prompt", `\\server\share 打不开`, cmd, false},
	}
	for _, c := range cases {
		got := stringPrompt(c.prompt).promptFlags()&c.bit != 0
		if got != c.want {
			t.Errorf("%s: %q bit %d = %v, want %v", c.name, c.prompt, c.bit, got, c.want)
		}
	}
}

func TestPromptFlagsBlocks(t *testing.T) {
	withImage := parseContent(json.RawMessage(`[{"type":"text","text":"这张图里的报错"},{"type":"image","source":{"type":"base64","data":"AAAA"}}]`))
	if f := withImage.promptFlags(); f&model.PromptHasImage == 0 || f&model.PromptHasPath != 0 {
		t.Errorf("image prompt flags = %b", f)
	}
	textOnly := parseContent(json.RawMessage(`[{"type":"text","text":"see docs/plan"},{"type":"text","text":"https://example.com"}]`))
	if f := textOnly.promptFlags(); f != model.PromptHasPath|model.PromptHasURL {
		t.Errorf("text blocks flags = %b", f)
	}
	if f := stringPrompt("hello").promptFlags(); f != 0 {
		t.Errorf("plain prompt flags = %b", f)
	}
}

// TestPromptFlagsFollowStart checks that when a later prompt replaces a turn's
// start, the flags come from the new start.
func TestPromptFlagsFollowStart(t *testing.T) {
	notice := `{"message":{"role":"user","content":"<command-name>/clear</command-name>"},"type":"user","uuid":"u0","timestamp":"2026-11-01T09:59:59.000Z","entrypoint":"cli"}`
	recs, _ := parseBytes(t, "/x/projects/p/s1.jsonl", lines(notice, lnUser, lnAssistant), 0)
	m := byKey(recs)
	if _, ok := m["turn/cc:t:u0"]; ok {
		t.Fatal("the replaced start was emitted")
	}
	turn := m["turn/cc:t:u1"].(model.Turn)
	if turn.PromptFlags != 0 {
		t.Errorf("flags = %b, want those of the human prompt (0)", turn.PromptFlags)
	}
}

func TestVerify(t *testing.T) {
	cases := []struct {
		cmd  string
		want bool
	}{
		{"go test ./...", true},
		{"pnpm run test", true},
		{"make build", true},
		{"npx tsc --noEmit", true},
		{"cargo clippy", true},
		{"cd web && npm run build", true},
		{"GO TEST ./internal/...", true},
		{"go vet ./...", true},
		{"pytest -q tests/", true},
		{"swift build", true},
		{"git status", false},
		{"ls", false},
		{"go run main.go", false},
		{"echo test", false},
		{"make", false},
		{"cat testdata/expected.json", false},
	}
	for _, c := range cases {
		input, _ := json.Marshal(map[string]string{"command": c.cmd, "description": "x"})
		if got := verify(execCommand(model.ToolExec, input)); got != c.want {
			t.Errorf("verify(%q) = %v, want %v", c.cmd, got, c.want)
		}
	}
	// Only shell commands count, whatever the input says.
	if verify(execCommand(model.ToolRead, json.RawMessage(`{"command":"go test ./..."}`))) {
		t.Error("a non-exec tool was judged a verification")
	}
	if verify(execCommand(model.ToolExec, json.RawMessage(`{"command":42}`))) || verify(execCommand(model.ToolExec, nil)) {
		t.Error("a malformed input was judged a verification")
	}
}

func TestVerifyEmitted(t *testing.T) {
	bash := `{"message":{"id":"msg_9","model":"claude-opus-5-5","stop_reason":"tool_use","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"go test ./..."}},{"type":"tool_use","id":"toolu_2","name":"Read","input":{"file_path":"go test"}}],"usage":{"input_tokens":1,"output_tokens":1}},"requestId":"req_9","type":"assistant","uuid":"a9","timestamp":"2026-11-01T10:00:05.000Z"}`
	recs, _ := parseBytes(t, "/x/projects/p/s1.jsonl", lines(lnUser, bash), 0)
	m := byKey(recs)
	if tc := m["tool/cc:tool:toolu_1"].(model.ToolCall); !tc.Verify || tc.Kind != model.ToolExec {
		t.Errorf("Bash call = %+v", tc)
	}
	if tc := m["tool/cc:tool:toolu_2"].(model.ToolCall); tc.Verify {
		t.Errorf("Read call = %+v", tc)
	}
	for _, r := range recs {
		if strings.Contains(strings.ToLower(jsonOf(r)), "go test") {
			t.Errorf("command text leaked into %s", key(r))
		}
	}
}

func jsonOf(r model.Record) string {
	b, _ := json.Marshal(r)
	return string(b)
}
