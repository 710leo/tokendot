package codex

import (
	"reflect"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

func TestPatchLines(t *testing.T) {
	type counts struct{ added, removed int }
	cases := []struct {
		name  string
		input string
		want  *counts // nil: no patch
	}{
		{"add file", "*** Begin Patch\n*** Add File: a.txt\n+one\n+two\n+\n*** End Patch\n", &counts{3, 0}},
		{"update file", "*** Begin Patch\n*** Update File: b.go\n@@ func x() {\n ctx\n-old\n+new\n+new2\n ctx\n@@\n-gone\n*** End of File\n*** End Patch", &counts{2, 2}},
		{"delete file", "*** Begin Patch\n*** Delete File: c.txt\n*** End Patch\n", &counts{0, 0}},
		{"update and move", "*** Begin Patch\n*** Update File: a.go\n*** Move to: b.go\n@@\n-x\n+y\n*** End Patch", &counts{1, 1}},
		{"add, update and delete", "*** Begin Patch\n*** Add File: n.go\n+package n\n*** Delete File: old.go\n*** Update File: m.go\n@@\n-a\n-b\n+c\n*** End Patch", &counts{2, 2}},
		{"lines under a delete are not counted", "*** Begin Patch\n*** Delete File: c.txt\n-x\n+y\n*** Add File: d.txt\n+z\n*** End Patch", &counts{1, 0}},
		{"changed lines that look like headers", "*** Begin Patch\n*** Update File: a.md\n@@\n--- rule\n+++ rule\n*** End Patch", &counts{1, 1}},
		{"after the end", "*** Begin Patch\n*** Add File: a\n+x\n*** End Patch\n+not counted", &counts{1, 0}},
		{"crlf", "*** Begin Patch\r\n*** Add File: a\r\n+x\r\n*** Delete File: b\r\n-y\r\n*** End Patch\r\n", &counts{1, 0}},
		{"no patch", "echo hi", nil},
		{"empty", "", nil},
		// Function call arguments: JSON whose member holds the patch, here
		// with newlines escaped and a literal \n inside an added line.
		{"json arguments", `{"input":"*** Begin Patch\n*** Add File: a.c\n+printf(\"\\n-x\");\n+}\n*** End Patch\n"}`, &counts{2, 0}},
		{"json arguments, other key", ` {"workdir":"/w","patch":"*** Begin Patch\n*** Update File: a\n@@\n-a\n+b\n*** End Patch"}`, &counts{1, 1}},
		{"json without a patch", `{"input":"ls"}`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			patch, ok := patchText(c.input)
			var got *counts
			if ok {
				a, r := patchLines(patch)
				got = &counts{a, r}
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestCommandFlags(t *testing.T) {
	cases := []struct {
		input      string
		commit, pr bool
	}{
		{`tools.exec_command({cmd:"git commit -m wip"})`, true, false},
		{`{"cmd":"git -C /repo commit -am wip"}`, true, false},
		{`{"command":["bash","-lc","git -c core.editor=true commit"]}`, true, false},
		// An escaped newline must not glue "n" to "git".
		{`{"cmd":"cd repo\ngit commit -m x"}`, true, false},
		{`{"cmd":"cd repo\tgh pr create --fill"}`, false, true},
		{`git add -A && GIT COMMIT -m x`, true, false},
		{`gh pr create --title "x" --body "y"`, false, true},
		{`git commit -m x && gh pr create`, true, true},
		{`gh pr view 3`, false, false},
		{`gh pr list`, false, false},
		{`git status`, false, false},
		{`git log --grep commit`, false, false},
		{`legit commit`, false, false},
		{`整理Git commit/push`, false, false},
		{`运行 git commit -m x`, true, false},
		// The rules read text, so an argv array split at "git" does not
		// match; the same holds for the verify rules.
		{`{"command":["git","commit","-m","x"]}`, false, false},
	}
	for _, c := range cases {
		commit, pr := commandFlags(c.input)
		if commit != c.commit || pr != c.pr {
			t.Errorf("commandFlags(%q) = %v, %v; want %v, %v", c.input, commit, pr, c.commit, c.pr)
		}
		// The substring checks must never reject what the regex accepts.
		text := escapedSpace.Replace(c.input)
		if gitCommitRe.MatchString(text) && !containsFoldASCII(c.input, "commit") {
			t.Errorf("the commit check rejects %q", c.input)
		}
		if prCreateRe.MatchString(text) && !containsFoldASCII(c.input, "create") {
			t.Errorf("the PR check rejects %q", c.input)
		}
	}
}

func TestToolOutputEmitted(t *testing.T) {
	call := func(ord, typ, id, name, key, input string) string {
		return `{"timestamp":"2026-11-01T10:00:07.000Z","ordinal":` + ord + `,"type":"response_item","payload":{"type":"` + typ + `","call_id":"` + id + `","name":"` + name + `","` + key + `":` + input + `}}`
	}
	data := joinLines(lMeta, lStart, lCtx,
		// A custom tool call carries the patch as its input string.
		call("20", "custom_tool_call", "c-add", "apply_patch", "input", `"*** Begin Patch\n*** Add File: a.txt\n+one\n+two\n*** End Patch\n"`),
		// A function call wraps it in JSON arguments, so it is escaped twice.
		call("21", "function_call", "c-upd", "apply_patch", "arguments", `"{\"input\":\"*** Begin Patch\\n*** Update File: b.go\\n@@\\n-old\\n+new\\n*** End Patch\\n\"}"`),
		call("22", "custom_tool_call", "c-del", "apply_patch", "input", `"*** Begin Patch\n*** Delete File: c.txt\n*** End Patch\n"`),
		call("23", "custom_tool_call", "c-bad", "apply_patch", "input", `"not a patch"`),
		call("24", "custom_tool_call", "c-exec", "exec", "input", `"tools.exec_command({cmd:\"git commit -m x && gh pr create --fill\"})"`),
		call("25", "function_call", "c-shell", "shell", "arguments", `"{\"command\":[\"bash\",\"-lc\",\"cd w\\ngit commit -m x\"]}"`),
		call("26", "custom_tool_call", "c-other", "custom_tool", "input", `"git commit && gh pr create"`),
		call("27", "custom_tool_call", "c-patch-git", "apply_patch", "input", `"*** Begin Patch\n*** Add File: notes.md\n+run git commit, then gh pr create\n*** End Patch"`),
	)
	type out struct {
		added, removed *int
		commit, pr     bool
	}
	n := func(v int) *int { return &v }
	want := map[string]out{
		"cx:tool:c-add":       {added: n(2), removed: n(0)},
		"cx:tool:c-upd":       {added: n(1), removed: n(1)},
		"cx:tool:c-del":       {added: n(0), removed: n(0)},
		"cx:tool:c-bad":       {},
		"cx:tool:c-exec":      {commit: true, pr: true},
		"cx:tool:c-shell":     {commit: true},
		"cx:tool:c-other":     {},
		"cx:tool:c-patch-git": {added: n(1), removed: n(0)},
	}
	got := map[string]out{}
	for _, tc := range byType[model.ToolCall](parseBytes(t, syntheticFn, data, 0).records) {
		got[tc.ID] = out{tc.LinesAdded, tc.LinesRemoved, tc.GitCommit, tc.PRCreate}
	}
	if !reflect.DeepEqual(got, want) {
		for id, w := range want {
			g := got[id]
			if !reflect.DeepEqual(g, w) {
				t.Errorf("%s: got +%v -%v commit=%v pr=%v, want +%v -%v commit=%v pr=%v", id,
					deref(g.added), deref(g.removed), g.commit, g.pr, deref(w.added), deref(w.removed), w.commit, w.pr)
			}
		}
		if len(got) != len(want) {
			t.Errorf("got %d tool calls, want %d", len(got), len(want))
		}
	}
}

func deref(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}
