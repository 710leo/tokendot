package transcript

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

func writeLines(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestClaudeSpanContent(t *testing.T) {
	path := writeLines(t,
		`{"type":"user","uuid":"u1","message":{"content":"fix it"}}`,
		`{"type":"assistant","requestId":"req_1","message":{"id":"msg_1","content":[{"type":"thinking","thinking":"hidden"}]}}`,
		`{"type":"assistant","requestId":"req_1","message":{"id":"msg_1","content":[{"type":"text","text":"Looking."}]}}`,
		`{"type":"assistant","requestId":"req_1","message":{"id":"msg_1","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls -la","timeout":5}}]}}`,
		`{"type":"assistant","requestId":"req_1","message":{"id":"msg_1","content":[{"type":"tool_use","id":"toolu_2","name":"Read","input":{"file_path":"/a.go"}}]}}`,
		`{not json mentioning "toolu_1"`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"a.go\nb.go"}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_2","is_error":true,"content":[{"type":"text","text":"no such"},{"type":"image"},{"type":"text","text":"file"}]}]}}`,
		// The same message ID under another request is a different request.
		`{"type":"assistant","requestId":"req_2","message":{"id":"msg_1","content":[{"type":"text","text":"Other."}]}}`,
		`{"type":"assistant","requestId":"req_3","message":{"id":"msg_2","content":[{"type":"text","text":"Done."},{"type":"text","text":"Bye."}]}}`,
	)
	c, ok, err := ToolContent(model.AgentClaudeCode, path, "cc:tool:toolu_1")
	if err != nil || !ok || c.Input != "{\n  \"command\": \"ls -la\",\n  \"timeout\": 5\n}" || c.Output != "a.go\nb.go" {
		t.Fatalf("tool 1: %+v %v %v", c, ok, err)
	}
	if c, ok, _ := ToolContent(model.AgentClaudeCode, path, "cc:tool:toolu_2"); !ok || c.Output != "no such\nfile" {
		t.Fatalf("tool 2: %+v %v", c, ok)
	}
	if _, ok, err := ToolContent(model.AgentClaudeCode, path, "cc:tool:toolu_9"); ok || err != nil {
		t.Fatalf("unknown tool: %v %v", ok, err)
	}
	if _, ok, _ := ToolContent(model.AgentClaudeCode, path, "cx:tool:toolu_1"); ok {
		t.Fatal("an ID of the other agent matched")
	}

	c, ok, err = RequestContent(model.AgentClaudeCode, path, "cc:msg_1:req_1")
	if err != nil || !ok || c.Output != "Looking." || !reflect.DeepEqual(c.Calls, []string{"Bash", "Read"}) {
		t.Fatalf("request 1: %+v %v %v", c, ok, err)
	}
	if c, ok, _ := RequestContent(model.AgentClaudeCode, path, "cc:msg_1:req_2"); !ok || c.Output != "Other." || c.Calls != nil {
		t.Fatalf("request 2: %+v %v", c, ok)
	}
	// Without a request ID the message ID alone identifies the request.
	if c, ok, _ := RequestContent(model.AgentClaudeCode, path, "cc:msg_2"); !ok || c.Output != "Done.\n\nBye." {
		t.Fatalf("request 3: %+v %v", c, ok)
	}
	if _, ok, _ := RequestContent(model.AgentClaudeCode, path, "cc:msg_9:req_1"); ok {
		t.Fatal("unknown request found")
	}
	if _, _, err := ToolContent(model.AgentClaudeCode, filepath.Join(t.TempDir(), "gone.jsonl"), "cc:tool:toolu_1"); !os.IsNotExist(err) {
		t.Fatalf("missing file: %v", err)
	}
}

func TestCodexSpanContent(t *testing.T) {
	item := func(payload string) string { return `{"type":"response_item","payload":` + payload + `}` }
	path := writeLines(t,
		`{"type":"event_msg","payload":{"type":"task_started","turn_id":"t1"}}`,
		`{"type":"turn_context","payload":{"turn_id":"t1","model":"m"}}`,
		item(`{"type":"message","role":"user","content":[{"type":"input_text","text":"do it"}]}`),
		item(`{"type":"reasoning","summary":[]}`),
		item(`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"I will run it."}]}`),
		item(`{"type":"function_call","call_id":"c1","name":"exec_command","arguments":"{\"cmd\":\"go test\"}"}`),
		item(`{"type":"custom_tool_call","call_id":"c2","name":"apply_patch","input":"*** Begin Patch"}`),
		`{"type":"token_usage_record","payload":{"response_id":"r1","usage":{}}}`,
		item(`{"type":"function_call_output","call_id":"c1","output":"Exit code: 0\nok"}`),
		item(`{"type":"custom_tool_call_output","call_id":"c2","output":[{"type":"input_text","text":"{\"ok\":true}"}]}`),
		item(`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"All "},{"type":"output_text","text":"done."}]}`),
		`{"type":"token_usage_record","payload":{"response_id":"r2","usage":{}}}`,
		item(`{"type":"function_call","call_id":"c3","namespace":"mcp__fs","name":"read","arguments":"not json"}`),
	)
	c, ok, err := ToolContent(model.AgentCodex, path, "cx:tool:c1")
	if err != nil || !ok || c.Input != "{\n  \"cmd\": \"go test\"\n}" || c.Output != "Exit code: 0\nok" {
		t.Fatalf("tool 1: %+v %v %v", c, ok, err)
	}
	if c, ok, _ := ToolContent(model.AgentCodex, path, "cx:tool:c2"); !ok || c.Input != "*** Begin Patch" || c.Output != "{\n  \"ok\": true\n}" {
		t.Fatalf("tool 2: %+v %v", c, ok)
	}
	// A call whose result has not been written yet.
	if c, ok, _ := ToolContent(model.AgentCodex, path, "cx:tool:c3"); !ok || c.Input != "not json" || c.Output != "" {
		t.Fatalf("tool 3: %+v %v", c, ok)
	}
	if _, ok, _ := ToolContent(model.AgentCodex, path, "cx:tool:c9"); ok {
		t.Fatal("unknown call found")
	}

	c, ok, err = RequestContent(model.AgentCodex, path, "cx:r1")
	if err != nil || !ok || c.Output != "I will run it." || !reflect.DeepEqual(c.Calls, []string{"exec_command", "apply_patch"}) {
		t.Fatalf("request 1: %+v %v %v", c, ok, err)
	}
	// The second response starts after the tools returned.
	if c, ok, _ := RequestContent(model.AgentCodex, path, "cx:r2"); !ok || c.Output != "All done." || c.Calls != nil {
		t.Fatalf("request 2: %+v %v", c, ok)
	}
	if _, ok, _ := RequestContent(model.AgentCodex, path, "cx:r9"); ok {
		t.Fatal("unknown response found")
	}
	if _, ok, _ := RequestContent("other", path, "cx:r1"); ok {
		t.Fatal("unknown agent found something")
	}
}

// Codex writes a tool result with a fixed prefix; recognising it skips
// decoding the output, and must end the step just as decoding it would.
func TestCodexOutputPrefix(t *testing.T) {
	ts := `{"timestamp":"2026-11-15T09:07:17.046Z","ordinal":%d,`
	line := func(ord int, rest string) string { return fmt.Sprintf(ts, ord) + rest }
	path := writeLines(t,
		line(1, `"type":"event_msg","payload":{"type":"task_started","turn_id":"t1"}}`),
		line(2, `"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"before"}]}}`),
		line(3, `"type":"response_item","payload":{"type":"function_call","call_id":"c1","name":"exec_command","arguments":"{}"}}`),
		line(4, `"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"big"}}`),
		line(5, `"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"after"}]}}`),
		line(6, `"type":"token_usage_record","payload":{"response_id":"r1","usage":{}}}`),
	)
	if !cxOutputLine([]byte(line(4, `"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"c"}}`))) {
		t.Fatal("custom tool output not recognised")
	}
	if cxOutputLine([]byte(line(3, `"type":"response_item","payload":{"type":"function_call","call_id":"c1"}}`))) {
		t.Fatal("a call taken for an output")
	}
	c, ok, err := RequestContent(model.AgentCodex, path, "cx:r1")
	if err != nil || !ok || c.Output != "after" || c.Calls != nil {
		t.Fatalf("got %+v %v %v", c, ok, err)
	}
	if c, ok, _ := ToolContent(model.AgentCodex, path, "cx:tool:c1"); !ok || c.Output != "big" {
		t.Fatalf("tool: %+v %v", c, ok)
	}
}

func TestKimiTranscriptAndSpans(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions", "wd_x", "session_k1", "agents", "main")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "wire.jsonl")
	lines := strings.Join([]string{
		`{"type":"turn.prompt","input":[{"type":"text","text":"Check tests"}],"origin":{"kind":"user"},"time":1000}`,
		`{"type":"context.append_loop_event","event":{"type":"step.begin","uuid":"step-1","turnId":"0","step":1},"time":1010}`,
		`{"type":"context.append_loop_event","event":{"type":"content.part","stepUuid":"step-1","part":{"type":"think","think":"hidden"}},"time":1020}`,
		`{"type":"context.append_loop_event","event":{"type":"content.part","stepUuid":"step-1","part":{"type":"text","text":"Running tests."}},"time":1021}`,
		`{"type":"context.append_loop_event","event":{"type":"tool.call","stepUuid":"step-1","toolCallId":"tool_1","name":"Bash","args":{"command":"go test ./..."}},"time":1022}`,
		`{"type":"context.append_loop_event","event":{"type":"tool.result","toolCallId":"tool_1","result":{"output":"PASS\nok","durationMs":50}},"time":1072}`,
		`{"type":"context.append_loop_event","event":{"type":"step.end","uuid":"step-1","turnId":"0","step":1,"finishReason":"end_turn"},"time":1075}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}

	turns, err := TurnTexts(model.AgentKimiCode, path, []string{"km:t:session_k1:0"})
	if err != nil {
		t.Fatal(err)
	}
	tt := turns["km:t:session_k1:0"]
	if tt.Prompt != "Check tests" || tt.Last != "Running tests." {
		t.Fatalf("TurnTexts = %+v", tt)
	}

	tc, ok, err := ToolContent(model.AgentKimiCode, path, "km:tool:tool_1")
	if err != nil || !ok || tc.Input != "{\n  \"command\": \"go test ./...\"\n}" || tc.Output != "PASS\nok" {
		t.Fatalf("ToolContent = %+v %v %v", tc, ok, err)
	}

	rc, ok, err := RequestContent(model.AgentKimiCode, path, "km:r:step-1")
	if err != nil || !ok || rc.Output != "Running tests." || !reflect.DeepEqual(rc.Calls, []string{"Bash"}) {
		t.Fatalf("RequestContent = %+v %v %v", rc, ok, err)
	}
}
