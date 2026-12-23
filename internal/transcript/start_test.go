package transcript

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

func TestReadStart(t *testing.T) {
	for _, c := range []struct {
		agent, text string
		want        Start
	}{
		{model.AgentClaudeCode, `{"type":"user","gitBranch":"HEAD","message":{"content":"x"}}
{"type":"user","gitBranch":"topic","message":{"content":"please run tool_use"}}
{"type":"assistant","gitBranch":"main","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"go test ./..."}},{"type":"tool_use","name":"Read","input":{"file_path":"/x"}}]}}
not json
`, Start{Branch: "topic", Commands: []string{"go test ./..."}}},
		{model.AgentCodex, `{"type":"session_meta","payload":{"id":"a","git":{"commit_hash":"abc1234","branch":"main"}}}
{"type":"session_meta","payload":{"id":"parent","git":{"commit_hash":"fff","branch":"old"}}}
{"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"ls\"}","call_id":"1"}}
{"type":"response_item","payload":{"type":"custom_tool_call","name":"apply_patch","input":"ssh host ls","call_id":"2"}}
`, Start{Commit: "abc1234", Branch: "main", Commands: []string{`{"cmd":"ls"}`}}},
		{model.AgentKimiCode, "{}\n", Start{}},
	} {
		path := filepath.Join(t.TempDir(), "s.jsonl")
		if err := os.WriteFile(path, []byte(c.text), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := ReadStart(c.agent, path)
		if err != nil || got.Commit != c.want.Commit || got.Branch != c.want.Branch || !slices.Equal(got.Commands, c.want.Commands) {
			t.Errorf("%s: %+v, %v", c.agent, got, err)
		}
	}
}
