package transcript

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/710leo/tokendot/internal/model"
)

// dshSample is the synthetic main session of the dsh adapter's tests.
var dshSample = filepath.Join("..", "adapter", "dsh", "testdata", "sessions", "--work-demo--",
	"session-0b7e6c1e-5f0a-4c55-9d1e-2a4f3c9d8e01", "session.v4.jsonl")

const dshSession = "session-0b7e6c1e-5f0a-4c55-9d1e-2a4f3c9d8e01"

func TestDshTranscriptAndSpans(t *testing.T) {
	plain, err := os.ReadFile(dshSample)
	if err != nil {
		t.Fatal(err)
	}
	// The same log compressed as dsh writes it by default: one zstd frame
	// per append.
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderCRC(true))
	if err != nil {
		t.Fatal(err)
	}
	var packed []byte
	for _, row := range bytes.SplitAfter(plain, []byte("\n")) {
		if len(row) > 0 {
			packed = enc.EncodeAll(row, packed)
		}
	}
	enc.Close()
	zpath := filepath.Join(t.TempDir(), "session.v4.jsonl.zstd")
	if err := os.WriteFile(zpath, packed, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{dshSample, zpath} {
		turns, err := TurnTexts(model.AgentDsh, path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tt := turns["ds:t:"+dshSession+":1"]; tt.Prompt != "Fix the failing test in internal/app/main.go" || tt.Last != "Done." {
			t.Errorf("%s: turn 1 = %+v", path, tt)
		}
		if tt := turns["ds:t:"+dshSession+":3"]; tt.Prompt != "Nightly review" || tt.Last != "" {
			t.Errorf("%s: turn 3 = %+v", path, tt)
		}

		tc, ok, err := ToolContent(model.AgentDsh, path, "ds:tool:"+dshSession+":call_01_b2")
		if err != nil || !ok || tc.Input != "{\n  \"command\": \"go test ./... && git commit -m fix\",\n  \"description\": \"Run tests\"\n}" || tc.Output != "FAIL" {
			t.Errorf("%s: ToolContent = %+v %v %v", path, tc, ok, err)
		}
		if _, ok, _ := ToolContent(model.AgentDsh, path, "ds:tool:"+dshSession+":call_99"); ok {
			t.Errorf("%s: an unknown call was found", path)
		}

		rc, ok, err := RequestContent(model.AgentDsh, path, "ds:r:a-1")
		if err != nil || !ok || rc.Output != "Fixing it." || !reflect.DeepEqual(rc.Calls, []string{"edit", "bash"}) {
			t.Errorf("%s: RequestContent = %+v %v %v", path, rc, ok, err)
		}
		if rc, ok, _ := RequestContent(model.AgentDsh, path, "ds:err:"+dshSession+":2.1.0"); !ok || rc.Output != "Service unavailable" {
			t.Errorf("%s: error request = %+v %v", path, rc, ok)
		}
		if rc, ok, _ := RequestContent(model.AgentDsh, path, "ds:cmp:"+dshSession+":cmp-1"); !ok || rc.Output != "xx" {
			t.Errorf("%s: compaction request = %+v %v", path, rc, ok)
		}

		text, ok, err := ErrorText(model.AgentDsh, path, "ds:err:"+dshSession+":1.1.0", 12345)
		if err != nil || !ok || text != "Rate limit reached" {
			t.Errorf("%s: ErrorText(api) = %q %v %v", path, text, ok, err)
		}
		if _, ok, _ := ErrorText(model.AgentDsh, path, "ds:err:"+dshSession+":1.1.1", 0); ok {
			t.Errorf("%s: a second failure of a step that failed once was found", path)
		}
		text, ok, err = ErrorText(model.AgentDsh, path, "ds:tool:"+dshSession+":call_01_b2", 0)
		if err != nil || !ok || text != "FAIL" {
			t.Errorf("%s: ErrorText(tool) = %q %v %v", path, text, ok, err)
		}
	}
}

// The resumed sample lays its turns out as live dsh logs do: each resumed
// turn follows an end-seed that copies nothing, and compaction checkpoints
// arrive as user messages that are not prompts.
func TestDshTranscriptResumed(t *testing.T) {
	const id = "session-3c4d5e6f-7a8b-4c9d-8e0f-1a2b3c4d5e6f"
	path := filepath.Join("..", "adapter", "dsh", "testdata", "sessions", "--work-demo--", id, "session.v4.jsonl")
	turns, err := TurnTexts(model.AgentDsh, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]TurnText{
		"1": {Prompt: "Count the lines in notes.txt", Last: "OK"},
		"2": {Prompt: "Run it again", Last: "OK"},
		"4": {Prompt: "Reply with OK"},
	}
	for n, w := range want {
		if got := turns["ds:t:"+id+":"+n]; got.Prompt != w.Prompt || got.Last != w.Last {
			t.Errorf("turn %s = %+v, want %+v", n, got, w)
		}
	}
	if rc, ok, _ := RequestContent(model.AgentDsh, path, "ds:cmp:"+id+":cmp-c"); !ok || rc.Output != "xx" {
		t.Errorf("compaction request = %+v %v", rc, ok)
	}
	text, ok, err := ErrorText(model.AgentDsh, path, "ds:err:"+id+":4.1.0", 0)
	if err != nil || !ok || text != "The supported API model names are deepseek-flash, deepseek-v4-pro." {
		t.Errorf("ErrorText = %q %v %v", text, ok, err)
	}
	if tc, ok, _ := ToolContent(model.AgentDsh, path, "ds:tool:"+id+":call_00_r2"); !ok || tc.Output != "3 notes.txt" {
		t.Errorf("ToolContent = %+v %v", tc, ok)
	}
}
