package codex

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"unicode/utf8"

	"github.com/710leo/tokendot/internal/model"
)

func msgLine(ord int, role, content string) string {
	return `{"timestamp":"2026-11-01T10:00:00.000Z","ordinal":` + itoa(int64(ord)) + `,"type":"response_item","payload":{"type":"message","role":"` + role + `","content":` + content + `}}`
}

func turnLine(ord int, typ, turn string) string {
	return `{"timestamp":"2026-11-01T10:00:00.000Z","ordinal":` + itoa(int64(ord)) + `,"type":"event_msg","payload":{"type":"` + typ + `","turn_id":"` + turn + `"}}`
}

func ctxLine(ord int, turn string) string {
	return `{"timestamp":"2026-11-01T10:00:00.000Z","ordinal":` + itoa(int64(ord)) + `,"type":"turn_context","payload":{"turn_id":"` + turn + `","model":"m-1"}}`
}

func TestPromptAttribution(t *testing.T) {
	const prompt = "看下src/main.go文件为什么 failed"
	data := joinLines(
		lMeta,
		msgLine(1, "user", `[{"type":"input_text","text":"before any turn https://x.example/a"}]`),
		turnLine(2, "task_started", "t1"),
		msgLine(3, "user", `[{"type":"input_text","text":"# AGENTS.md injected context /a/b"}]`),
		ctxLine(4, "t1"),
		msgLine(5, "developer", `[{"type":"input_text","text":"developer text"}]`),
		// Injected context after turn_context is skipped too.
		msgLine(50, "user", `[{"type":"input_text","text":"<heartbeat>wake up /a/b</heartbeat>"}]`),
		msgLine(51, "user", `[{"type":"input_text","text":"  <external_codex_apps_open_page>"},{"type":"input_image","image_url":"data:"}]`),
		msgLine(6, "user", `[{"type":"input_text","text":"看下src/main.go"},{"type":"input_image","image_url":"data:"},{"type":"input_text","text":"文件为什么 failed"}]`),
		msgLine(7, "user", `[{"type":"input_text","text":"/second message with https://x.example"}]`),
		turnLine(8, "task_complete", "t1"),
		msgLine(9, "user", `[{"type":"input_text","text":"after the end"}]`),
		turnLine(10, "task_started", "t2"),
		ctxLine(11, "t2"),
		turnLine(12, "task_complete", "t2"),
		// A forked thread replays the parent's turn, then restarts it for its
		// own work, which has no user message.
		turnLine(13, "task_started", "t3"),
		ctxLine(14, "t3"),
		msgLine(15, "user", `[{"type":"input_text","text":"copied parent prompt"}]`),
		turnLine(16, "turn_aborted", "t3"),
		turnLine(17, "task_started", "t3"),
		ctxLine(18, "t3"),
		turnLine(19, "task_complete", "t3"),
		// A command tag is a real prompt, not injected context.
		turnLine(20, "task_started", "t4"),
		ctxLine(21, "t4"),
		msgLine(22, "user", `[{"type":"input_text","text":"<command-name>/review</command-name>"}]`),
		turnLine(23, "task_complete", "t4"),
	)
	path := filepath.Join(t.TempDir(), syntheticFn)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var recs []model.Record
	if _, err := New().Parse(context.Background(), model.SourceFile{Path: path, Agent: model.AgentCodex}, f, 0,
		func(r model.Record) { recs = append(recs, r) }); err != nil {
		t.Fatal(err)
	}
	got := map[string][2]int{}
	for _, tr := range byType[model.Turn](recs) {
		got[tr.ID] = [2]int{tr.PromptChars, tr.PromptFlags}
	}
	want := map[string][2]int{
		"cx:t1": {utf8.RuneCountInString(prompt), model.PromptHasPath | model.PromptHasImage | model.PromptHasErrorText},
		"cx:t2": {0, 0},
		"cx:t3": {0, 0},
		"cx:t4": {len("<command-name>/review</command-name>"), model.PromptIsCommand},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("prompts = %v, want %v", got, want)
	}

	// The prompt is part of the turn's content for incremental parsing.
	full := map[string]model.Record{}
	upsert(full, recs)
	for i := 0; i <= len(data); i++ {
		if i != 0 && data[i-1] != '\n' {
			continue
		}
		inc := map[string]model.Record{}
		upsert(inc, parseBytes(t, path, data[:i], 0).records)
		upsert(inc, parseBytes(t, path, data, int64(i)).records)
		if !reflect.DeepEqual(inc, full) {
			t.Fatalf("split at %d differs from a full parse", i)
		}
	}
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
		text  string
		image bool
		want  int
	}{
		{"fix it", false, 0},
		{"", true, image},
		{"look at internal/model", false, path},
		{"look at ./a/b", false, path},
		{"open ~/a/b please", false, path},
		{"see /a/b", false, path},
		{"看下src/main.go文件", false, path},
		{"改一下internal/adapter里的逻辑", false, path},
		{"read README.md", false, path},
		{"修改config.yaml吧", false, path},
		{"check @docs/plan first", false, path},
		{"see @notes.local", false, path},
		{"2026/11/19 的数据", false, 0},
		{"mail me at dev@example.org", false, 0},
		{"ping @claude", false, 0},
		{"open https://example.com/a/b", false, url},
		{"看看http://example.com/x/y这个页面", false, url},
		{"见https://example.com/a然后改src/b", false, path | url},
		{"one segment ~/a or /tmp", false, 0},
		{`look in C:\repo\web`, false, path},
		{`cd D:\work`, false, path},
		{`打开C:\Users\me看看`, false, path},
		{"look in C:/repo/web", false, path},
		{`C:\PROGRA~1\Git`, false, path},
		{`copy it to \\server\share`, false, path},
		{`看下\\fs01\team\docs里的东西`, false, path},
		{`C:\repo\web 报错`, false, path | errT},
		{`\\server\share 打不开`, false, path},
		{`print "Error:\n" and "key:\t"`, false, errT},
		{`simplify \frac{a}{b} + \sqrt{x}`, false, 0},
		{`match \d+\.\d+ or \w+\s*`, false, 0},
		{`use \ to escape`, false, 0},
		{"go build \\\n  ./cmd", false, 0},
		{`a \\\alpha\beta`, false, 0},
		{`format D:\ please`, false, 0},
		{`C:\2026\11`, false, 0},
		{"got an Error: boom", false, errT},
		{"运行报错panic: nil map", false, errT},
		{"Traceback (most recent call last)", false, errT},
		{"tests FAILED", false, errT},
		{"```\nstack\n```", false, errT},
		{"no terror here", false, 0},
		{"/review the diff", false, cmd},
		{"<command-name>/model</command-name>", false, cmd},
		{"<command-message>init</command-message>", false, cmd},
		{"/a/b is broken", false, path},
		{"/a/b", false, path},
		{"/review", false, cmd},
		{"  /review please", false, cmd},
		{"\n/plugin:run-it now", false, cmd},
		{"/Review", false, cmd},
		{"/1abc", false, 0},
		{"/ space", false, 0},
		{"  <command-message>init</command-message>", false, cmd},
		{"运行报错了", false, errT},
		{"有个错误", false, errT},
		{"出现异常", false, errT},
		{"测试失败", false, errT},
		{"程序崩溃", false, errT},
		{"看下堆栈", false, errT},
		{"一切正常", false, 0},
	}
	for _, c := range cases {
		if got := promptFlags(c.text, c.image); got != c.want {
			t.Errorf("promptFlags(%q) = %05b, want %05b", c.text, got, c.want)
		}
	}
}

func TestIsInjected(t *testing.T) {
	cases := map[string]bool{
		"<heartbeat>":                      true,
		"<external_codex_apps_open_page>x": true,
		"<environment_context>\n<cwd>":     true,
		"<skill>":                          true,
		"<command-name>/model":             false,
		"<command-message>init":            false,
		"<Heartbeat>":                      false,
		"plain text <heartbeat>":           false,
		"/review":                          false,
	}
	for in, want := range cases {
		if got := isInjected(in); got != want {
			t.Errorf("isInjected(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestVerify(t *testing.T) {
	cases := map[string]bool{
		`tools.exec_command({cmd:"go test ./..."})`: true,
		`go vet ./internal/...`:                     true,
		`pnpm build`:                                true,
		`npm run test -- --watch=false`:             true,
		`yarn run typecheck`:                        true,
		`cargo clippy --all-targets`:                true,
		`cargo test`:                                true,
		`python -m pytest -q`:                       true,
		`npx tsc --noEmit`:                          true,
		`make test`:                                 true,
		`MAKE CHECK`:                                true,
		`xcodebuild test -scheme App`:               true,
		`swift build`:                               true,
		`golangci-lint run`:                         true,
		"cd web &&\nnpm\ttest":                      true,
		`git status`:                                false,
		`rg foo`:                                    false,
		`go run ./cmd/tokendot`:                     false,
		`npm install`:                               false,
		`make`:                                      false,
		`cat testing.md`:                            false,
		`gotest`:                                    false,
	}
	cases["TE"+string(rune(0x17f))+"T.sh && go te"+string(rune(0x17f))+"t ./..."] = true
	for in, want := range cases {
		if got := isVerify(in); got != want {
			t.Errorf("isVerify(%q) = %v, want %v", in, got, want)
		}
		// The keyword prefilter must never reject what the regex accepts.
		if verifyRe.MatchString(escapedSpace.Replace(in)) && !mayVerify(in) {
			t.Errorf("mayVerify(%q) rejects a match", in)
		}
	}
}

func TestVerifyOnlyForExec(t *testing.T) {
	exec := `{"timestamp":"2026-11-01T10:00:07.000Z","ordinal":20,"type":"response_item","payload":{"type":"custom_tool_call","call_id":"c-exec","name":"exec","input":"tools.exec_command({cmd:\"go test ./...\"})"}}`
	fn := `{"timestamp":"2026-11-01T10:00:07.000Z","ordinal":21,"type":"response_item","payload":{"type":"function_call","call_id":"c-shell","name":"shell","arguments":"{\"command\":[\"bash\",\"-lc\",\"cargo\\nclippy\"]}"}}`
	other := `{"timestamp":"2026-11-01T10:00:07.000Z","ordinal":22,"type":"response_item","payload":{"type":"function_call","call_id":"c-other","name":"custom_tool","namespace":"functions","arguments":"{\"q\":\"go test\"}"}}`
	plain := `{"timestamp":"2026-11-01T10:00:07.000Z","ordinal":23,"type":"response_item","payload":{"type":"custom_tool_call","call_id":"c-plain","name":"exec","input":"git status"}}`
	recs := parseBytes(t, syntheticFn, joinLines(lMeta, lStart, lCtx, exec, fn, other, plain), 0).records
	got := map[string]bool{}
	for _, tc := range byType[model.ToolCall](recs) {
		got[tc.ID] = tc.Verify
	}
	want := map[string]bool{"cx:tool:c-exec": true, "cx:tool:c-shell": true, "cx:tool:c-other": false, "cx:tool:c-plain": false}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("verify = %v, want %v", got, want)
	}
}
