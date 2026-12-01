package transcript

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

// offsets returns where each line of the file at path starts.
func offsets(t *testing.T, path string) []int64 {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := []int64{0}
	for i, c := range b {
		if c == '\n' && i+1 < len(b) {
			out = append(out, int64(i+1))
		}
	}
	return out
}

func TestClaudeErrorText(t *testing.T) {
	path := writeLines(t,
		`{"type":"assistant","uuid":"a1","message":{"id":"msg_1","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"go test"}}]}}`,
		`{"type":"user","uuid":"u1","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_0","content":"ok"},{"type":"tool_result","tool_use_id":"toolu_1","is_error":true,"content":"Exit code 1\nFAIL"}]}}`,
		`{"type":"assistant","uuid":"e1","isApiErrorMessage":true,"error":"rate_limit","message":{"model":"<synthetic>","content":[{"type":"text","text":"You've hit your limit"}]}}`,
		`{"type":"assistant","isApiErrorMessage":true,"error":"server_error","message":{"content":[{"type":"text","text":"Overloaded"}]}}`,
		`{"type":"user","uuid":"u2","message":{"content":"next"}}`,
	)
	off := offsets(t, path)

	for _, c := range []struct {
		name, id string
		off      int64
		want     string
		found    bool
	}{
		{"tool at its offset", "cc:tool:toolu_1", off[1], "Exit code 1\nFAIL", true},
		{"tool, offset of another line", "cc:tool:toolu_1", off[4], "Exit code 1\nFAIL", true},
		{"tool, offset past the end", "cc:tool:toolu_1", 1 << 20, "Exit code 1\nFAIL", true},
		{"api error at its offset", "cc:err:e1", off[2], "You've hit your limit", true},
		{"api error, offset of another line", "cc:err:e1", off[0], "You've hit your limit", true},
		{"api error without uuid", "cc:err:@" + strconv.FormatInt(off[3], 10), off[3], "Overloaded", true},
		{"offset id pointing elsewhere", "cc:err:@" + strconv.FormatInt(off[4], 10), off[4], "", false},
		{"unknown tool", "cc:tool:toolu_9", off[1], "", false},
		{"unknown error", "cc:err:nope", off[2], "", false},
	} {
		text, found, err := ErrorText(model.AgentClaudeCode, path, c.id, c.off)
		if err != nil || found != c.found || text != c.want {
			t.Errorf("%s: %q %v %v, want %q %v", c.name, text, found, err, c.want, c.found)
		}
	}

	if c, ok, err := RequestContent(model.AgentClaudeCode, path, "cc:err:e1"); err != nil || !ok || c.Output != "You've hit your limit" {
		t.Errorf("RequestContent of an API error: %+v %v %v", c, ok, err)
	}
	if _, _, err := ErrorText(model.AgentClaudeCode, filepath.Join(t.TempDir(), "gone.jsonl"), "cc:err:e1", 0); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: err = %v", err)
	}
}

func TestClaudeErrorTextLongLine(t *testing.T) {
	long := strings.Repeat("x", 3<<20)
	path := writeLines(t,
		`{"type":"user","message":{"content":"go"}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","is_error":true,"content":"`+long+`"}]}}`,
	)
	text, found, err := ErrorText(model.AgentClaudeCode, path, "cc:tool:toolu_1", offsets(t, path)[1])
	if err != nil || !found || text != long {
		t.Errorf("long line: %d chars, %v %v", len(text), found, err)
	}
}

func TestCodexErrorText(t *testing.T) {
	path := writeLines(t,
		`{"timestamp":"2026-11-01T10:00:00.000Z","type":"response_item","payload":{"type":"function_call","call_id":"call_1","name":"shell","arguments":"{\"cmd\":\"make\"}"}}`,
		`{"timestamp":"2026-11-01T10:00:01.000Z","type":"response_item","payload":{"type":"function_call_output","call_id":"call_1","output":"Process exited with code 2"}}`,
		`{"timestamp":"2026-11-01T10:00:02.000Z","type":"turn_context","payload":{"turn_id":"t2"}}`,
	)
	off := offsets(t, path)
	for _, o := range []int64{off[1], off[2]} { // the output line, and a later line as a stored offset can be
		text, found, err := ErrorText(model.AgentCodex, path, "cx:tool:call_1", o)
		if err != nil || !found || text != "Process exited with code 2" {
			t.Errorf("offset %d: %q %v %v", o, text, found, err)
		}
	}
}

func TestKimiErrorText(t *testing.T) {
	path := writeLines(t,
		`{"type":"context.append_loop_event","event":{"type":"step.begin","uuid":"s1","turnId":"0","step":1},"time":1000}`,
		`{"type":"context.append_loop_event","event":{"type":"tool.call","stepUuid":"s1","toolCallId":"tool_1","name":"Bash","args":{"command":"false"}},"time":1010}`,
		`{"type":"context.append_loop_event","event":{"type":"tool.result","toolCallId":"tool_1","result":{"output":"exit status 1","isError":true}},"time":1020}`,
		`{"type":"turn.step.retrying","stepId":"s2","failedAttempt":1,"errorMessage":"429 overloaded","statusCode":429,"time":1030}`,
		`{"type":"context.append_loop_event","event":{"type":"step.begin","uuid":"s3","turnId":"1","step":1},"time":1040}`,
		`{"type":"turn.ended","turnId":1,"reason":"failed","error":{"message":"403 quota reached"},"time":1050}`,
	)
	off := offsets(t, path)

	for _, c := range []struct {
		name, id string
		off      int64
		want     string
	}{
		{"tool at offset", "km:tool:tool_1", off[2], "exit status 1"},
		{"tool fallback scan", "km:tool:tool_1", off[0], "exit status 1"},
		{"retry at offset", "km:err:s2", off[3], "429 overloaded"},
		{"retry fallback scan", "km:err:s2", off[0], "429 overloaded"},
		{"turn failed at offset", "km:err:s3", off[5], "403 quota reached"},
		{"turn failed fallback scan", "km:err:s3", off[0], "403 quota reached"},
	} {
		text, found, err := ErrorText(model.AgentKimiCode, path, c.id, c.off)
		if err != nil || !found || text != c.want {
			t.Errorf("%s: got %q %v %v, want %q true", c.name, text, found, err, c.want)
		}
	}
}
