package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/store"
)

func writeSession(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTurnTexts(t *testing.T) {
	parent := writeSession(t,
		`{"type":"user","uuid":"u1","message":{"content":"deploy with password=hunter2"}}`,
		`{"type":"assistant","uuid":"a1","message":{"content":[{"type":"text","text":"Deployed."}]}}`,
		`{"type":"user","uuid":"u2","message":{"content":"`+strings.Repeat("长", maxTurnText+50)+`"}}`,
	)
	child := writeSession(t,
		`{"type":"user","uuid":"u3","message":{"content":"look up the docs"}}`,
		`{"type":"assistant","uuid":"a3","message":{"content":[{"type":"text","text":"Found them."}]}}`,
	)
	st := newFakeStore()
	st.files = []store.SessionFile{
		{SessionID: "claude-code:p", Agent: model.AgentClaudeCode, Path: parent, TurnIDs: []string{"cc:t:u1", "cc:t:u2"}},
		{SessionID: "claude-code:p/agent-1", Agent: model.AgentClaudeCode, Path: child, TurnIDs: []string{"cc:t:u3"}},
		{SessionID: "claude-code:p/agent-2", Agent: model.AgentClaudeCode, Path: filepath.Join(t.TempDir(), "deleted.jsonl"), TurnIDs: []string{"cc:t:u4"}},
		{SessionID: "claude-code:p/agent-3", Agent: model.AgentClaudeCode, Path: child, Missing: true, TurnIDs: []string{"cc:t:u3"}},
	}
	h := New(testDeps(st))
	w := get(h, "/api/v1/content/turns?session=claude-code%3Ap")
	if w.Code != http.StatusOK || st.gotSessionID != "claude-code:p" {
		t.Fatalf("got %d %s for %q", w.Code, w.Body, st.gotSessionID)
	}
	got := decode[turnTexts](t, w)
	if !got.Available || got.Redacted != 1 || len(got.Turns) != 3 {
		t.Fatalf("body = %+v", got)
	}
	if u1 := got.Turns["cc:t:u1"]; u1.Prompt != "deploy with password=[redacted]" || u1.Reply != "Deployed." || u1.PromptTruncated {
		t.Errorf("u1 = %+v", u1)
	}
	if u2 := got.Turns["cc:t:u2"]; !u2.PromptTruncated || len([]rune(u2.Prompt)) != maxTurnText || u2.Reply != "" {
		t.Errorf("u2: truncated %v, %d characters, reply %q", u2.PromptTruncated, len([]rune(u2.Prompt)), u2.Reply)
	}
	if u3 := got.Turns["cc:t:u3"]; u3.Prompt != "look up the docs" || u3.Reply != "Found them." {
		t.Errorf("u3 = %+v", u3)
	}

	// Every file gone: the shape stays, with nothing in it.
	st.files = st.files[2:]
	w = get(h, "/api/v1/content/turns?session=x")
	if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, `"available":false`) || !strings.Contains(body, `"turns":{}`) {
		t.Fatalf("got %d %s", w.Code, body)
	}
	wantError(t, get(h, "/api/v1/content/turns"), http.StatusBadRequest, codeBadRequest, "session")
}

func TestSpanText(t *testing.T) {
	path := writeSession(t,
		`{"type":"assistant","requestId":"req_1","message":{"id":"msg_1","content":[{"type":"text","text":"Running it."}]}}`,
		`{"type":"assistant","requestId":"req_1","message":{"id":"msg_1","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"curl -H 'Authorization: Bearer abc.def'"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"`+strings.Repeat("x", maxSpanText+10)+`"}]}}`,
	)
	st := newFakeStore()
	st.sources = map[string]store.SpanSource{
		"cc:tool:toolu_1": {Type: store.SpanTool, Agent: model.AgentClaudeCode, Path: path},
		"cc:msg_1:req_1":  {Type: store.SpanLLM, Agent: model.AgentClaudeCode, Path: path},
		"cc:tool:toolu_2": {Type: store.SpanTool, Agent: model.AgentClaudeCode, Path: path},
		"cc:tool:gone":    {Type: store.SpanTool, Agent: model.AgentClaudeCode, Path: path, Missing: true},
		"cc:tool:deleted": {Type: store.SpanTool, Agent: model.AgentClaudeCode, Path: filepath.Join(t.TempDir(), "nope.jsonl")},
	}
	h := New(testDeps(st))

	tool := decode[spanText](t, get(h, "/api/v1/content/span?id=cc%3Atool%3Atoolu_1"))
	if !tool.Available || tool.Redacted != 1 || strings.Contains(tool.Input, "abc.def") || !strings.Contains(tool.Input, `"command"`) ||
		!tool.OutputTruncated || len(tool.Output) != maxSpanText || tool.InputTruncated {
		t.Errorf("tool = %+v", spanText{Available: tool.Available, Input: tool.Input, Redacted: tool.Redacted, OutputTruncated: tool.OutputTruncated})
	}
	req := decode[spanText](t, get(h, "/api/v1/content/span?id=cc%3Amsg_1%3Areq_1"))
	if !req.Available || req.Output != "Running it." || len(req.Calls) != 1 || req.Calls[0] != "Bash" || req.Input != "" {
		t.Errorf("request = %+v", req)
	}
	// Not in the file, flagged missing, deleted before ingest noticed, and unknown to the store.
	for _, id := range []string{"cc:tool:toolu_2", "cc:tool:gone", "cc:tool:deleted", "cc:tool:unknown"} {
		w := get(h, "/api/v1/content/span?id="+id)
		if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, `"available":false`) || !strings.Contains(body, `"calls":[]`) {
			t.Errorf("%s: got %d %s", id, w.Code, body)
		}
	}
	wantError(t, get(h, "/api/v1/content/span"), http.StatusBadRequest, codeBadRequest, "id")
}

func TestShownMasksASecretAcrossTheCut(t *testing.T) {
	n := 0
	// The key starts four characters before the limit.
	got, cut := shown(strings.Repeat("a", 96)+" sk-abcdefghijklmnopqrstuvwxyz tail", 100, &n)
	if !cut || n != 1 || strings.Contains(got, "sk-") || len([]rune(got)) > 100 {
		t.Fatalf("got %q cut=%v n=%d", got, cut, n)
	}
	if got, cut := shown("短文本", 100, &n); got != "短文本" || cut {
		t.Fatalf("short text: %q %v", got, cut)
	}
	if got, cut := cutRunes("日本語のテキスト", 3); got != "日本語" || !cut {
		t.Fatalf("cutRunes: %q %v", got, cut)
	}
}
