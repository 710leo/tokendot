package claudecode

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

// Blocks of an assistant line, one per line as Claude Code writes them.
const (
	blkThinking = `{"type":"thinking","thinking":"hm","signature":"s"}`
	blkText     = `{"type":"text","text":"hi"}`
	blkToolUse  = `{"type":"tool_use","id":"toolu_r","name":"Read","input":{"file_path":"a.go"}}`
)

func apiReqLine(id, ts string) string {
	return `{"type":"api-request","id":"` + id + `","querySource":"repl_main_thread","timestamp":"` + ts + `"}`
}

// responseLine is one line of the response req_t, which the api-request ar1
// started. ts "" leaves the timestamp out; thinkingMS "" leaves out
// thinkingDurationMs.
func responseLine(uuid, ts, block, thinkingMS string) string {
	l := `{"message":{"id":"msg_t","model":"claude-opus-5-5","stop_reason":null,"content":[` + block + `],"usage":{"input_tokens":1,"output_tokens":1}},"requestId":"req_t","requestRef":"ar1","type":"assistant","uuid":"` + uuid + `"`
	if ts != "" {
		l += `,"timestamp":"` + ts + `"`
	}
	if thinkingMS != "" {
		l += `,"thinkingDurationMs":` + thinkingMS
	}
	return l + `}`
}

func at(sec string) string { return "2026-11-01T10:00:" + sec + "Z" }

func TestRequestTiming(t *testing.T) {
	start := apiReqLine("ar1", at("01.000"))
	cases := []struct {
		name           string
		lines          []string
		ttft, thinking *int64
	}{
		{
			name: "thinking first",
			// Written 4s after the start, 1.5s of which went to thinking.
			lines:    []string{start, responseLine("a1", at("05.000"), blkThinking, "1500"), responseLine("a2", at("05.400"), blkText, "")},
			ttft:     ptr(int64(2500)),
			thinking: ptr(int64(1500)),
		},
		{
			name:  "tool_use first",
			lines: []string{start, responseLine("a1", at("05.000"), blkToolUse, "")},
		},
		{
			name:     "text first, thinking later",
			lines:    []string{start, responseLine("a1", at("03.000"), blkText, ""), responseLine("a2", at("05.000"), blkThinking, "800")},
			thinking: ptr(int64(800)),
		},
		{
			name:     "thinking records summed, first one gives the ttft",
			lines:    []string{start, responseLine("a1", at("04.000"), blkThinking, "1000"), responseLine("a2", at("06.000"), blkThinking, "500.5"), responseLine("a3", at("06.100"), blkText, "")},
			ttft:     ptr(int64(2000)),
			thinking: ptr(int64(1501)),
		},
		{
			name:     "no api-request record",
			lines:    []string{responseLine("a1", at("05.000"), blkThinking, "1500")},
			thinking: ptr(int64(1500)),
		},
		{
			name:     "api-request later in the file",
			lines:    []string{responseLine("a1", at("05.000"), blkThinking, "1500"), start},
			ttft:     ptr(int64(2500)),
			thinking: ptr(int64(1500)),
		},
		{
			name:     "negative",
			lines:    []string{start, responseLine("a1", at("02.000"), blkThinking, "1500")},
			thinking: ptr(int64(1500)),
		},
		{
			name:     "zero",
			lines:    []string{start, responseLine("a1", at("02.500"), blkThinking, "1500")},
			ttft:     ptr(int64(0)),
			thinking: ptr(int64(1500)),
		},
		{
			name:  "thinking block without a duration",
			lines: []string{start, responseLine("a1", at("05.000"), blkThinking, "")},
		},
		{
			name:     "first line without a timestamp",
			lines:    []string{start, responseLine("a1", "", blkThinking, "1500"), responseLine("a2", at("05.400"), blkText, "")},
			thinking: ptr(int64(1500)),
		},
		{
			name:  "duration of the wrong type",
			lines: []string{start, responseLine("a1", at("05.000"), blkThinking, `"1500"`)},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recs, _ := parseBytes(t, "/x/projects/p/s1.jsonl", lines(append([]string{lnUser}, c.lines...)...), 0)
			r, ok := byKey(recs)["request/cc:msg_t:req_t"].(model.Request)
			if !ok {
				t.Fatalf("no request: %v", keys(byKey(recs)))
			}
			if !equalPtr(r.TTFTMS, c.ttft) || !equalPtr(r.ThinkingMS, c.thinking) {
				t.Errorf("ttft = %v, thinking = %v; want %v, %v", show(r.TTFTMS), show(r.ThinkingMS), show(c.ttft), show(c.thinking))
			}
		})
	}
}

// withOutput sets the output tokens of a responseLine; the request's first
// line gives its usage.
func withOutput(line string, n int) string {
	return strings.Replace(line, `"output_tokens":1}`, `"output_tokens":`+strconv.Itoa(n)+`}`, 1)
}

func TestGenStretch(t *testing.T) {
	start := apiReqLine("ar1", at("01.000"))
	// Thinking from 01.000 to 05.000 less 1.5 s: the first token comes at
	// 03.500, and the response ends at 07.000.
	thinking := func(out int) []string {
		return []string{start, withOutput(responseLine("a1", at("05.000"), blkThinking, "1500"), out), responseLine("a2", at("07.000"), blkText, "")}
	}
	cases := []struct {
		name       string
		lines      []string
		tokens, ms *int64
	}{
		{name: "after the first token", lines: thinking(200), tokens: ptr(int64(199)), ms: ptr(int64(3500))},
		{name: "too little output", lines: thinking(199)},
		{
			name:  "no first token time",
			lines: []string{start, withOutput(responseLine("a1", at("05.000"), blkText, ""), 1000), responseLine("a2", at("07.000"), blkText, "")},
		},
		{
			// The whole response is the wait for the first token.
			name:  "no time after the first token",
			lines: []string{start, withOutput(responseLine("a1", at("05.000"), blkThinking, "0"), 1000)},
		},
		{
			name:  "no api-request record",
			lines: []string{withOutput(responseLine("a1", at("05.000"), blkThinking, "1500"), 1000), responseLine("a2", at("07.000"), blkText, "")},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recs, _ := parseBytes(t, "/x/projects/p/s1.jsonl", lines(append([]string{lnUser}, c.lines...)...), 0)
			r, ok := byKey(recs)["request/cc:msg_t:req_t"].(model.Request)
			if !ok {
				t.Fatalf("no request: %v", keys(byKey(recs)))
			}
			if !equalPtr(r.GenTokens, c.tokens) || !equalPtr(r.GenMS, c.ms) {
				t.Errorf("gen = %v tokens in %v ms; want %v in %v", show(r.GenTokens), show(r.GenMS), show(c.tokens), show(c.ms))
			}
		})
	}
}

func equalPtr[T comparable](a, b *T) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func show[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

// toolLines is a tool call and the user line with its result.
func toolLines(name, input, result string) []string {
	use := `{"message":{"id":"msg_u","model":"claude-opus-5-5","stop_reason":"tool_use","content":[{"type":"tool_use","id":"toolu_1","name":"` + name + `","input":` + input + `}],"usage":{"input_tokens":1,"output_tokens":1}},"requestId":"req_u","type":"assistant","uuid":"a1","timestamp":"2026-11-01T10:00:01.000Z"}`
	res := `{"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"done"}]},"type":"user","uuid":"u2","timestamp":"2026-11-01T10:00:02.000Z"`
	if result != "" {
		res += `,"toolUseResult":` + result
	}
	return []string{use, res + `}`}
}

func TestToolOutput(t *testing.T) {
	const (
		edit     = `{"file_path":"a.go","old_string":"x","new_string":"y"}`
		write    = `{"file_path":"a.go","content":"x"}`
		bashSed  = `{"command":"sed -i s/a/b/ a.go b.go c.go"}`
		bashShip = `{"command":"./scripts/ship.sh"}`
	)
	type want struct {
		added, removed *int
		commit, pr     bool
	}
	diff := func(a, r int) want { return want{added: &a, removed: &r} }
	cases := []struct {
		name, tool, input, result string
		want                      want
	}{
		{"edit with two hunks", "Edit", edit,
			`{"filePath":"a.go","oldString":"x","newString":"y","originalFile":"+not\n-counted\n","structuredPatch":[{"oldStart":1,"oldLines":3,"newStart":1,"newLines":4,"lines":[" ctx","-old","+new","+new2"]},{"oldStart":9,"oldLines":1,"newStart":10,"newLines":0,"lines":["-gone"," --not a removal"]}],"userModified":false,"replaceAll":false}`,
			diff(2, 2)},
		{"edit with an empty patch", "Edit", edit, `{"filePath":"a.go","structuredPatch":[]}`, diff(0, 0)},
		{"write creating a file", "Write", write, `{"type":"create","filePath":"a.go","content":"one\ntwo\nthree\n","structuredPatch":[],"originalFile":null}`, diff(3, 0)},
		{"create without a final newline", "Write", write, `{"type":"create","filePath":"a.go","content":"one\ntwo","structuredPatch":[]}`, diff(2, 0)},
		{"create of an empty file", "Write", write, `{"type":"create","filePath":"a.go","content":"","structuredPatch":[]}`, diff(0, 0)},
		{"create without a patch key", "Write", write, `{"type":"create","filePath":"a.go","content":"one\n"}`, diff(1, 0)},
		{"write replacing a file", "Write", write, `{"type":"update","filePath":"a.go","content":"a\nb\n","structuredPatch":[{"lines":["-x","+a","+b"]}]}`, diff(2, 1)},
		{"command editing several files", "Bash", bashSed,
			`{"stdout":"","stderr":"","interrupted":false,"bashEditDiff":{"files":[{"filePath":"a.go","hunks":[{"oldStart":1,"oldLines":1,"newStart":1,"newLines":1,"lines":["-a","+b"]}],"deleted":false},{"filePath":"b.go","hunks":[{"lines":["-a","+b"," c"]},{"lines":["+d"]}],"deleted":false},{"filePath":"c.go","hunks":[{"lines":["-1","-2"]}],"deleted":true}],"moreFiles":0,"changedFiles":3}}`,
			diff(3, 4)},
		{"rejected edit", "Edit", edit, `"Error: String to replace not found in file."`, want{}},
		{"no result", "Edit", edit, "", want{}},
		{"read result", "Read", `{"file_path":"a.go"}`, `{"type":"text","file":{"filePath":"a.go","content":"+a\n-b\n","numLines":2}}`, want{}},
		{"patch of the wrong type", "Edit", edit, `{"structuredPatch":{"lines":["+a"]}}`, want{}},
		{"plain command", "Bash", `{"command":"ls"}`, `{"stdout":"a.go","stderr":"","interrupted":false}`, want{}},
		{"commit told by git", "Bash", bashShip, `{"stdout":"","gitOperation":{"commit":{"branch":"main","kind":"commit","sha":"abc1234"}}}`, want{commit: true}},
		{"pr created", "Bash", bashShip, `{"stdout":"","gitOperation":{"pr":{"action":"created","number":12,"url":"u"}}}`, want{pr: true}},
		{"pr edited", "Bash", bashShip, `{"stdout":"","gitOperation":{"pr":{"action":"edited","number":12,"url":"u"}}}`, want{}},
		{"push", "Bash", bashShip, `{"stdout":"","gitOperation":{"push":{"branch":"main"}}}`, want{}},
		{"branch", "Bash", bashShip, `{"stdout":"","gitOperation":{"branch":{"action":"created","ref":"x"}}}`, want{}},
		{"commit and edit", "Bash", bashShip, `{"gitOperation":{"commit":{"sha":"a"}},"bashEditDiff":{"files":[{"hunks":[{"lines":["+a"]}]}]}}`, want{added: ptr(1), removed: ptr(0), commit: true}},
		{"git operation on a non-command", "Edit", edit, `{"structuredPatch":[{"lines":["+a"]}],"gitOperation":{"commit":{"sha":"a"},"pr":{"action":"created"}}}`, diff(1, 0)},
		{"commit command", "Bash", `{"command":"git commit -m wip"}`, `{"stdout":"[main abc] wip"}`, want{commit: true}},
		{"commit command that failed", "Bash", `{"command":"git commit -m wip"}`, `"Error: nothing to commit"`, want{commit: true}},
		{"pr command", "Bash", `{"command":"gh pr create --fill"}`, `{"stdout":"u"}`, want{pr: true}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recs, _ := parseBytes(t, "/x/projects/p/s1.jsonl", lines(append([]string{lnUser}, toolLines(c.tool, c.input, c.result)...)...), 0)
			tc, ok := byKey(recs)["tool/cc:tool:toolu_1"].(model.ToolCall)
			if !ok {
				t.Fatalf("no tool call: %v", keys(byKey(recs)))
			}
			if !equalPtr(tc.LinesAdded, c.want.added) || !equalPtr(tc.LinesRemoved, c.want.removed) || tc.GitCommit != c.want.commit || tc.PRCreate != c.want.pr {
				t.Errorf("got +%v -%v commit=%v pr=%v, want +%v -%v commit=%v pr=%v",
					show(tc.LinesAdded), show(tc.LinesRemoved), tc.GitCommit, tc.PRCreate,
					show(c.want.added), show(c.want.removed), c.want.commit, c.want.pr)
			}
		})
	}
}

// TestToolOutputSeveralResults checks that a toolUseResult is left unread
// when its record holds more than one tool result.
func TestToolOutputSeveralResults(t *testing.T) {
	use := `{"message":{"id":"msg_u","model":"claude-opus-5-5","stop_reason":"tool_use","content":[{"type":"tool_use","id":"toolu_1","name":"Edit","input":{}},{"type":"tool_use","id":"toolu_2","name":"Edit","input":{}}],"usage":{"input_tokens":1,"output_tokens":1}},"requestId":"req_u","type":"assistant","uuid":"a1","timestamp":"2026-11-01T10:00:01.000Z"}`
	res := `{"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"},{"type":"tool_result","tool_use_id":"toolu_2","content":"ok"}]},"type":"user","uuid":"u2","timestamp":"2026-11-01T10:00:02.000Z","toolUseResult":{"structuredPatch":[{"lines":["+a"]}]}}`
	recs, _ := parseBytes(t, "/x/projects/p/s1.jsonl", lines(lnUser, use, res), 0)
	m := byKey(recs)
	for _, id := range []string{"toolu_1", "toolu_2"} {
		tc := m["tool/cc:tool:"+id].(model.ToolCall)
		if tc.OK == nil || tc.LinesAdded != nil || tc.LinesRemoved != nil {
			t.Errorf("%s = %+v", id, tc)
		}
	}
}

func TestCommandFlags(t *testing.T) {
	cases := []struct {
		cmd        string
		commit, pr bool
	}{
		{"git commit -m wip", true, false},
		{"git -C web commit -am wip", true, false},
		{"git -c user.name=x -C /repo commit", true, false},
		{"cd web && git add -A && git commit -m 'fix: x'", true, false},
		{"GIT COMMIT --amend", true, false},
		{"git\tcommit", true, false},
		{"git status", false, false},
		{"git log --grep commit", false, false},
		{"legit commit", false, false},
		{"整理Git commit/push", false, false},
		{"运行 git commit -m x", true, false},
		{"提交gh pr create", false, false},
		{"git commits", false, false},
		{"git -C commit", false, false},
		{"gh pr create --fill", false, true},
		{"gh  pr   create", false, true},
		{"gh pr list && gh pr create -t x", false, true},
		{"GH PR CREATE", false, true},
		{"gh pr view 12", false, false},
		{"gh issue create", false, false},
		{"git commit -m x && gh pr create", true, true},
		{"", false, false},
	}
	for _, c := range cases {
		if got := gitCommit(c.cmd); got != c.commit {
			t.Errorf("gitCommit(%q) = %v, want %v", c.cmd, got, c.commit)
		}
		if got := prCreate(c.cmd); got != c.pr {
			t.Errorf("prCreate(%q) = %v, want %v", c.cmd, got, c.pr)
		}
		// The substring checks must never reject what the regex accepts.
		if gitCommitRE.MatchString(c.cmd) && !containsFoldASCII(c.cmd, "commit") {
			t.Errorf("the commit check rejects %q", c.cmd)
		}
		if prCreateRE.MatchString(c.cmd) && !containsFoldASCII(c.cmd, "create") {
			t.Errorf("the PR check rejects %q", c.cmd)
		}
	}
}

func TestCommandFlagsOnlyForExec(t *testing.T) {
	use := `{"message":{"id":"msg_9","model":"claude-opus-5-5","stop_reason":"tool_use","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"git commit -m x && gh pr create"}},{"type":"tool_use","id":"toolu_2","name":"Grep","input":{"command":"git commit","pattern":"gh pr create"}}],"usage":{"input_tokens":1,"output_tokens":1}},"requestId":"req_9","type":"assistant","uuid":"a9","timestamp":"2026-11-01T10:00:05.000Z"}`
	recs, _ := parseBytes(t, "/x/projects/p/s1.jsonl", lines(lnUser, use), 0)
	m := byKey(recs)
	if tc := m["tool/cc:tool:toolu_1"].(model.ToolCall); !tc.GitCommit || !tc.PRCreate {
		t.Errorf("Bash call = %+v", tc)
	}
	if tc := m["tool/cc:tool:toolu_2"].(model.ToolCall); tc.GitCommit || tc.PRCreate {
		t.Errorf("Grep call = %+v", tc)
	}
	for _, r := range recs {
		if strings.Contains(jsonOf(r), "commit -m") {
			t.Errorf("command text leaked into %s", key(r))
		}
	}
}

func TestLineCount(t *testing.T) {
	cases := map[string]int{"": 0, "a": 1, "a\n": 1, "a\nb": 2, "a\nb\n": 2, "\n": 1, "\n\n": 2, "a\r\nb\r\n": 2}
	for s, want := range cases {
		if got := lineCount(s); got != want {
			raw, _ := json.Marshal(s)
			t.Errorf("lineCount(%s) = %d, want %d", raw, got, want)
		}
	}
}
