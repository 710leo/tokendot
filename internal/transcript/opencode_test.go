package transcript

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"

	"github.com/710leo/tokendot/internal/model"
	_ "modernc.org/sqlite"
)

func TestOpenCodeContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		"CREATE TABLE session_v2 (id text PRIMARY KEY, parent_id text, directory text, title text, version text, time_created integer, time_updated integer)",
		"CREATE TABLE session_message (id text PRIMARY KEY, session_id text, type text, seq integer, time_created integer, time_updated integer, data text)",
		"INSERT INTO session_v2 VALUES ('ses_1', NULL, '/work', NULL, '2.5.1', 1, 1)",
		`INSERT INTO session_message VALUES ('msg_1', 'ses_1', 'user', 1, 1, 1, '{"type":"user","text":"Check the build","time":{"created":1}}')`,
		`INSERT INTO session_message VALUES ('msg_2', 'ses_1', 'assistant', 2, 2, 5, '{"type":"assistant","model":{"id":"gpt-5","providerID":"openai"},
			"content":[{"type":"text","text":"Running it."},{"type":"tool","id":"call_1","name":"shell","state":{"status":"error","input":{"command":"make"},
			"error":{"type":"tool.execution","message":"exit status 2"}},"time":{"created":3,"completed":4}}],
			"finish":"tool-calls","tokens":{"input":1,"output":2,"reasoning":0,"cache":{"read":0,"write":0}},"time":{"created":2,"completed":5}}')`,
		`INSERT INTO session_message VALUES ('msg_3', 'ses_1', 'assistant', 3, 6, 7, '{"type":"assistant","model":{"id":"gpt-5","providerID":"openai"},
			"content":[],"finish":"error","error":{"type":"provider.auth","message":"invalid api key","status":401},"time":{"created":6,"completed":7}}')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	c, ok, err := ToolContent(model.AgentOpenCode, path, "oc:tool:msg_2/call_1")
	if err != nil || !ok || c.Input != "{\n  \"command\": \"make\"\n}" || c.Output != "exit status 2" {
		t.Errorf("tool = %+v, %t, %v", c, ok, err)
	}
	c, ok, err = RequestContent(model.AgentOpenCode, path, "oc:r:msg_2")
	if err != nil || !ok || c.Output != "Running it." || !slices.Equal(c.Calls, []string{"shell"}) {
		t.Errorf("request = %+v, %t, %v", c, ok, err)
	}
	for id, want := range map[string]string{"oc:tool:msg_2/call_1": "exit status 2", "oc:r:msg_3": "invalid api key"} {
		if text, ok, err := ErrorText(model.AgentOpenCode, path, id, 999); err != nil || !ok || text != want {
			t.Errorf("error text of %s = %q, %t, %v", id, text, ok, err)
		}
	}
	if _, ok, _ := ErrorText(model.AgentOpenCode, path, "oc:r:msg_2", 2); ok {
		t.Errorf("a request without an error has error text")
	}
	texts, err := TurnTexts(model.AgentOpenCode, path, []string{"oc:t:msg_1"})
	if err != nil || texts["oc:t:msg_1"] != (TurnText{Prompt: "Check the build", Last: "Running it."}) {
		t.Errorf("turn texts = %+v, %v", texts, err)
	}
}
