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

func TestErrorGroups(t *testing.T) {
	st := newFakeStore()
	st.errGroups = []store.ErrorGroup{
		{Key: "llm:rate_limit", Type: "llm", Name: "rate_limit", Count: 3},
		{Key: "tool:Bash", Type: "tool", Kind: "exec", Name: "Bash", Count: 5},
	}
	h := New(testDeps(st))
	w := get(h, "/api/v1/errors?from=10&to=20&agent=claude-code")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	got := decode[errorGroups](t, w)
	if got.Total != 8 || len(got.Groups) != 2 || st.gotFilter != (store.Filter{From: 10, To: 20, Agent: "claude-code"}) {
		t.Errorf("body %+v, filter %+v", got, st.gotFilter)
	}
	st.errGroups = nil
	if body := get(h, "/api/v1/errors?from=10&to=20").Body.String(); !strings.Contains(body, `"groups":[]`) {
		t.Errorf("no groups not encoded as []: %s", body)
	}
	wantError(t, get(h, "/api/v1/errors?from=10"), http.StatusBadRequest, codeBadRequest, "to")
}

func TestErrorSpans(t *testing.T) {
	path := writeSession(t,
		`{"type":"assistant","uuid":"a1","message":{"content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"deploy"}}]}}`,
		`{"type":"user","uuid":"u1","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","is_error":true,"content":"denied: token=sk-ant-api03-`+strings.Repeat("a", 40)+`"}]}}`,
		`{"type":"assistant","uuid":"e1","isApiErrorMessage":true,"message":{"content":[{"type":"text","text":"`+strings.Repeat("长", maxErrorText+10)+`"}]}}`,
	)
	resultOff := int64(strings.Index(readFile(t, path), `{"type":"user"`))
	errOff := int64(strings.Index(readFile(t, path), `{"type":"assistant","uuid":"e1"`))
	st := newFakeStore()
	st.errList = store.ErrorList{Total: 9, Spans: []store.ErrorSpan{
		{ID: "cc:tool:toolu_1", Type: "tool", Kind: "exec", Name: "Bash", Agent: model.AgentClaudeCode, SessionID: "claude-code:s", Path: path, SrcOff: resultOff},
		{ID: "cc:err:e1", Type: "llm", Name: "m", ErrorType: "rate_limit", ErrorStatus: 429, Agent: model.AgentClaudeCode, Path: path, SrcOff: errOff},
		{ID: "cc:tool:toolu_2", Type: "tool", Agent: model.AgentClaudeCode, Path: filepath.Join(t.TempDir(), "gone.jsonl")},
		{ID: "cc:tool:toolu_1", Type: "tool", Agent: model.AgentClaudeCode, Path: path, SrcOff: resultOff, Missing: true},
	}}
	h := New(testDeps(st))
	w := get(h, "/api/v1/errors/spans?from=10&to=20&key=tool%3ABash")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if st.gotErrors != (store.ErrorQuery{Filter: store.Filter{From: 10, To: 20}, Key: "tool:Bash", Limit: defaultErrorLimit}) {
		t.Errorf("query = %+v", st.gotErrors)
	}
	if body := w.Body.String(); strings.Contains(body, path) || strings.Contains(body, "src_off") {
		t.Errorf("file location leaked: %s", body)
	}
	got := decode[errorSpans](t, w)
	if got.Total != 9 || len(got.Spans) != 4 || got.Redacted != 1 {
		t.Fatalf("body = %+v", got)
	}
	if s := got.Spans[0]; !s.Available || s.Text != "denied: token=[redacted]" || s.Name != "Bash" || s.SessionID != "claude-code:s" {
		t.Errorf("tool span = %+v", s)
	}
	if s := got.Spans[1]; !s.Available || !s.Truncated || len([]rune(s.Text)) != maxErrorText || s.ErrorStatus != 429 {
		t.Errorf("api error span: available %v truncated %v, %d characters", s.Available, s.Truncated, len([]rune(s.Text)))
	}
	for _, s := range got.Spans[2:] {
		if s.Available || s.Text != "" {
			t.Errorf("unreadable span = %+v", s)
		}
	}

	get(h, "/api/v1/errors/spans?from=10&to=20&limit=7")
	if st.gotErrors.Limit != 7 || st.gotErrors.Key != "" {
		t.Errorf("query = %+v", st.gotErrors)
	}
	for _, q := range []string{"limit=0", "limit=201", "limit=x"} {
		wantError(t, get(h, "/api/v1/errors/spans?from=10&to=20&"+q), http.StatusBadRequest, codeBadRequest, "limit")
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
