package kimicode

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

func TestMatchAndSkipDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KIMI_CODE_HOME", home)
	a := New()

	goodMain := filepath.Join(home, "sessions", "wd_proj_abc", "session_123", "agents", "main", "wire.jsonl")
	goodSub := filepath.Join(home, "sessions", "wd_proj_abc", "session_123", "agents", "agent-0", "wire.jsonl")
	badState := filepath.Join(home, "sessions", "wd_proj_abc", "session_123", "state.json")
	badTask := filepath.Join(home, "sessions", "wd_proj_abc", "session_123", "agents", "main", "tasks", "bash-1", "output.log")
	badDepth := filepath.Join(home, "sessions", "wd_proj_abc", "wire.jsonl")
	badOutside := filepath.Join(t.TempDir(), "wd_proj_abc", "session_123", "agents", "main", "wire.jsonl")

	for _, p := range []string{goodMain, goodSub} {
		if !a.Match(p) {
			t.Errorf("Match(%q) = false, want true", p)
		}
	}
	for _, p := range []string{badState, badTask, badDepth, badOutside} {
		if a.Match(p) {
			t.Errorf("Match(%q) = true, want false", p)
		}
	}
	for _, dir := range []string{"/x/tasks", "/x/logs", "/x/notify"} {
		if !a.SkipDir(dir) {
			t.Errorf("SkipDir(%q) = false, want true", dir)
		}
	}
	for _, dir := range []string{"/x/sessions", "/x/agents", "/x/main"} {
		if a.SkipDir(dir) {
			t.Errorf("SkipDir(%q) = true, want false", dir)
		}
	}
}

func TestParseFullSession(t *testing.T) {
	root := t.TempDir()
	sessDir := filepath.Join(root, "sessions", "wd_demo_123", "session_abc-1")
	wirePath := filepath.Join(sessDir, "agents", "main", "wire.jsonl")
	if err := os.MkdirAll(filepath.Dir(wirePath), 0o755); err != nil {
		t.Fatal(err)
	}
	stateJSON := `{"id":"session_abc-1","version":2,"cwd":"/work/demo","title":"Fix build","createdAt":1700000000000,"isCustomTitle":false}`
	if err := os.WriteFile(filepath.Join(sessDir, "state.json"), []byte(stateJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	lines := strings.Join([]string{
		`{"type":"metadata","protocol_version":"1.5","created_at":1700000000000}`,
		`{"type":"runtime.set_binding","runtimeId":"acp:session_abc-1","time":1700000000010}`,
		`{"type":"profile.bind","modelAlias":"kimi-code/k3.1-pro","profileName":"agent","thinkingEffort":"high","time":1700000000020}`,
		`{"type":"permission.set_mode","mode":"auto","time":1700000000030}`,
		`{"type":"turn.prompt","input":[{"type":"text","text":"Check main.go and fix the error https://example.com"},{"type":"image_url","image_url":{"url":"data:..."}}],"origin":{"kind":"user"},"turnId":0,"time":1700000001000}`,
		`{"type":"context.append_loop_event","event":{"type":"step.begin","uuid":"step-1","turnId":"0","step":1},"time":1700000001010}`,
		`{"type":"llm.request","kind":"loop","model":"k3.1-pro","modelAlias":"kimi-code/k3.1-pro","thinkingEffort":"high","time":1700000001020}`,
		`{"type":"usage.record","model":"kimi-code/k3.1-pro","usage":{"inputOther":1500,"output":350,"inputCacheRead":10000,"inputCacheCreation":500},"usageScope":"turn","time":1700000006020}`,
		`{"type":"context.append_loop_event","event":{"type":"content.part","uuid":"p1","turnId":"0","step":1,"stepUuid":"step-1","part":{"type":"think","think":"checking"}},"time":1700000006021}`,
		`{"type":"context.append_loop_event","event":{"type":"tool.call","uuid":"tc1","turnId":"0","step":1,"stepUuid":"step-1","toolCallId":"tool_edit_1","name":"Edit","args":{"path":"main.go","old_string":"a\nb\n","new_string":"a\nc\nd\n"}},"time":1700000006030}`,
		`{"type":"context.append_loop_event","event":{"type":"tool.result","parentUuid":"tc1","toolCallId":"tool_edit_1","result":{"output":"Replaced 1 occurrence","durationMs":15}},"time":1700000006045}`,
		`{"type":"context.append_loop_event","event":{"type":"tool.call","uuid":"tc2","turnId":"0","step":1,"stepUuid":"step-1","toolCallId":"tool_bash_1","name":"Bash","args":{"command":"go test ./... && git commit -m fix"}},"time":1700000006050}`,
		`{"type":"context.append_loop_event","event":{"type":"tool.result","parentUuid":"tc2","toolCallId":"tool_bash_1","result":{"output":"FAIL","isError":true,"durationMs":420}},"time":1700000006470}`,
		`{"type":"context.append_loop_event","event":{"type":"step.end","uuid":"step-1","turnId":"0","step":1,"finishReason":"tool_use","usage":{"inputOther":1500,"output":350,"inputCacheRead":10000,"inputCacheCreation":500},"llmFirstTokenLatencyMs":1200,"llmStreamDurationMs":3800,"messageId":"chatcmpl-1"},"time":1700000006475}`,
		// Second step: step.end written BEFORE usage.record (alternate Kimi version ordering)
		`{"type":"context.append_loop_event","event":{"type":"step.begin","uuid":"step-2","turnId":"0","step":2},"time":1700000006500}`,
		`{"type":"llm.request","kind":"loop","model":"k3.1-pro","thinkingEffort":"high","time":1700000006510}`,
		`{"type":"context.append_loop_event","event":{"type":"content.part","uuid":"p2","turnId":"0","step":2,"stepUuid":"step-2","part":{"type":"text","text":"All done."}},"time":1700000008000}`,
		`{"type":"context.append_loop_event","event":{"type":"step.end","uuid":"step-2","turnId":"0","step":2,"finishReason":"end_turn","usage":{"inputOther":200,"output":120,"inputCacheRead":12000,"inputCacheCreation":0},"llmFirstTokenLatencyMs":500,"llmStreamDurationMs":1000,"messageId":"chatcmpl-2"},"time":1700000008010}`,
		`{"type":"usage.record","model":"kimi-code/k3.1-pro","usage":{"inputOther":200,"output":120,"inputCacheRead":12000,"inputCacheCreation":0},"usageScope":"turn","time":1700000008011}`,
		`{"type":"turn.ended","turnId":0,"reason":"completed","durationMs":7020,"time":1700000008020}`,
		`{"type":"unknown.future.event","time":1700000008030}`,
		// Trailing incomplete line without newline must not be consumed.
		`{"type":"turn.prompt","incomp`,
	}, "\n")

	var (
		sessions []model.Session
		turns    []model.Turn
		reqs     []model.Request
		tools    []model.ToolCall
		events   []model.SessionEvent
	)
	res, err := New().Parse(context.Background(), model.SourceFile{Path: wirePath, Agent: model.AgentKimiCode}, strings.NewReader(lines), 0, func(r model.Record) {
		switch v := r.(type) {
		case model.Session:
			sessions = append(sessions, v)
		case model.Turn:
			turns = append(turns, v)
		case model.Request:
			reqs = append(reqs, v)
		case model.ToolCall:
			tools = append(tools, v)
		case model.SessionEvent:
			events = append(events, v)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	wantOff := int64(strings.LastIndex(lines, "\n") + 1)
	if res.NextOffset != wantOff {
		t.Errorf("NextOffset = %d, want %d", res.NextOffset, wantOff)
	}
	if res.UnknownTypes["unknown.future.event"] != 1 {
		t.Errorf("UnknownTypes = %v, want unknown.future.event:1", res.UnknownTypes)
	}

	if len(sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(sessions))
	}
	s := sessions[0]
	if s.ID != "kimi-code:session_abc-1" || s.Cwd != "/work/demo" || s.Title != "Fix build" || s.Client != "acp" || s.ParentID != "" {
		t.Errorf("session = %+v", s)
	}

	if len(turns) != 1 {
		t.Fatalf("turns = %d, want 1", len(turns))
	}
	tr := turns[0]
	if tr.ID != "km:t:session_abc-1:0" || tr.Ended != model.TurnCompleted || tr.DurationMS == nil || *tr.DurationMS != 7020 || tr.Model != "k3.1-pro" {
		t.Errorf("turn = %+v", tr)
	}
	wantFlags := model.PromptHasPath | model.PromptHasURL | model.PromptHasImage | model.PromptHasErrorText
	if tr.PromptFlags != wantFlags {
		t.Errorf("PromptFlags = %b, want %b", tr.PromptFlags, wantFlags)
	}

	// Must have exactly 2 requests (step-2's trailing usage.record must not duplicate).
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2: %+v", len(reqs), reqs)
	}
	r1 := reqs[0]
	if r1.ID != "km:r:step-1" || r1.Model != "k3.1-pro" || r1.Effort != "high" {
		t.Errorf("r1 identity = %+v", r1)
	}
	if r1.InputTokens != 1500 || r1.OutputTokens != 350 || r1.CacheReadTokens != 10000 || r1.CacheWriteTokens != 500 {
		t.Errorf("r1 tokens = %+v", r1)
	}
	if r1.TTFTMS == nil || *r1.TTFTMS != 1200 {
		t.Errorf("r1 TTFT = %v, want 1200", r1.TTFTMS)
	}
	if r1.DurationMS == nil || *r1.DurationMS != 5000 {
		t.Errorf("r1 DurationMS = %v, want 5000", r1.DurationMS)
	}
	if r1.GenTokens == nil || *r1.GenTokens != 349 || r1.GenMS == nil || *r1.GenMS != 3800 {
		t.Errorf("r1 Gen = (%v, %v), want (349, 3800)", r1.GenTokens, r1.GenMS)
	}
	if r1.TS != 1700000006020 || r1.StartedAt != 1700000001020 {
		t.Errorf("r1 times: started=%d ts=%d", r1.StartedAt, r1.TS)
	}

	r2 := reqs[1]
	// Output=120 < 200 so GenTokens/GenMS stay nil, TTFT still populated.
	if r2.ID != "km:r:step-2" || r2.OutputTokens != 120 || r2.TTFTMS == nil || *r2.TTFTMS != 500 || r2.GenTokens != nil {
		t.Errorf("r2 = %+v", r2)
	}

	if len(tools) != 2 {
		t.Fatalf("tools = %d, want 2", len(tools))
	}
	edit := tools[0]
	if edit.ID != "km:tool:tool_edit_1" || edit.Kind != model.ToolEdit || edit.OK == nil || !*edit.OK {
		t.Errorf("edit = %+v", edit)
	}
	if edit.LinesAdded == nil || *edit.LinesAdded != 2 || edit.LinesRemoved == nil || *edit.LinesRemoved != 1 {
		t.Errorf("edit lines = (%v, %v), want (2, 1)", edit.LinesAdded, edit.LinesRemoved)
	}
	bash := tools[1]
	if bash.Kind != model.ToolExec || bash.OK == nil || *bash.OK || !bash.Verify || !bash.GitCommit || bash.PRCreate {
		t.Errorf("bash = %+v", bash)
	}
	if bash.DurationMS == nil || *bash.DurationMS != 420 || bash.ResultChars != 4 {
		t.Errorf("bash result = %+v", bash)
	}

	if len(events) != 1 || events[0].Kind != model.EventModeChange {
		t.Errorf("events = %+v, want 1 mode_change", events)
	}
}

func TestParseErrorsCompactionInterruptAndSubagent(t *testing.T) {
	root := t.TempDir()
	sessDir := filepath.Join(root, "sessions", "wd_demo_123", "session_sub-1")
	wirePath := filepath.Join(sessDir, "agents", "agent-2", "wire.jsonl")
	if err := os.MkdirAll(filepath.Dir(wirePath), 0o755); err != nil {
		t.Fatal(err)
	}
	stateJSON := `{"workDir":"/work/old","createdAt":"2026-07-26T01:27:40.000Z","agents":{"agent-2":{"labels":{"profileName":"explore"}}}}`
	if err := os.WriteFile(filepath.Join(sessDir, "state.json"), []byte(stateJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	lines := strings.Join([]string{
		`{"type":"profile.bind","modelAlias":"kimi-code/k3","profileName":"explore","time":1700000100000}`,
		`{"type":"turn.prompt","input":[{"type":"text","text":"explore repo"}],"origin":{"kind":"user"},"time":1700000100100}`,
		// Retry error: step.end(error) enriched by turn.step.retrying (must emit ONE error request)
		`{"type":"context.append_loop_event","event":{"type":"step.begin","uuid":"s-retry","turnId":"0","step":1},"time":1700000100200}`,
		`{"type":"llm.request","kind":"loop","model":"k3","time":1700000100210}`,
		`{"type":"context.append_loop_event","event":{"type":"step.end","uuid":"s-retry","turnId":"0","step":1,"finishReason":"error"},"time":1700000101210}`,
		`{"type":"turn.step.retrying","turnId":0,"step":1,"stepId":"s-retry","failedAttempt":1,"errorName":"APIProviderRateLimitError","errorMessage":"429 overloaded","statusCode":429,"time":1700000101211}`,
		// Interrupted step where usage.record was written before cancellation during tool execution
		`{"type":"context.append_loop_event","event":{"type":"step.begin","uuid":"s-int","turnId":"0","step":2},"time":1700000102000}`,
		`{"type":"llm.request","kind":"loop","model":"k3","time":1700000102010}`,
		`{"type":"usage.record","model":"kimi-code/k3","usage":{"inputOther":500,"output":250,"inputCacheRead":1000,"inputCacheCreation":0},"usageScope":"turn","time":1700000105010}`,
		`{"type":"context.append_loop_event","event":{"type":"tool.call","uuid":"tc-int","turnId":"0","step":2,"stepUuid":"s-int","toolCallId":"tool_1","name":"Bash","args":{"command":"sleep 10"}},"time":1700000105020}`,
		`{"type":"turn.cancel","turnId":0,"reason":"aborted","time":1700000106000}`,
		`{"type":"context.append_loop_event","event":{"type":"step.end","uuid":"s-int","turnId":"0","step":2,"finishReason":"interrupted"},"time":1700000106010}`,
		`{"type":"turn.ended","turnId":0,"reason":"cancelled","time":1700000106020}`,
		// Compaction usage outside step + compaction event
		`{"type":"token_counting.measured","tokens":120000,"time":1700000106500}`,
		`{"type":"full_compaction.begin","source":"manual","time":1700000107000}`,
		`{"type":"llm.request","kind":"compaction","model":"k3","time":1700000107100}`,
		`{"type":"usage.record","model":"kimi-code/k3","usage":{"inputOther":80000,"output":1200,"inputCacheRead":20000,"inputCacheCreation":0},"usageScope":"session","time":1700000112100}`,
		`{"type":"token_counting.rebased","tokens":30000,"time":1700000112200}`,
		`{"type":"full_compaction.complete","time":1700000112201}`,
		// Turn failed with quota 403 error and no step.end
		`{"type":"turn.prompt","input":[{"type":"text","text":"next"}],"origin":{"kind":"task"},"time":1700000120000}`,
		`{"type":"context.append_loop_event","event":{"type":"step.begin","uuid":"s-fail","turnId":"1","step":1},"time":1700000120010}`,
		`{"type":"llm.request","kind":"loop","model":"k3","time":1700000120020}`,
		`{"type":"turn.ended","turnId":1,"reason":"failed","error":{"code":"provider.auth_error","name":"APIStatusError","message":"403 You've reached your usage limit for this billing cycle.","details":{"statusCode":403}},"durationMs":500,"time":1700000120520}`,
	}, "\n") + "\n"

	var (
		sess   model.Session
		reqs   []model.Request
		turns  []model.Turn
		events []model.SessionEvent
	)
	_, err := New().Parse(context.Background(), model.SourceFile{Path: wirePath, Agent: model.AgentKimiCode}, strings.NewReader(lines), 0, func(r model.Record) {
		switch v := r.(type) {
		case model.Session:
			sess = v
		case model.Request:
			reqs = append(reqs, v)
		case model.Turn:
			turns = append(turns, v)
		case model.SessionEvent:
			events = append(events, v)
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	if sess.ID != "kimi-code:session_sub-1/agent-2" || sess.ParentID != "kimi-code:session_sub-1" || sess.Title != "explore" || sess.Cwd != "/work/old" {
		t.Errorf("subagent session = %+v", sess)
	}
	if len(reqs) != 4 {
		t.Fatalf("reqs = %d, want 4: %+v", len(reqs), reqs)
	}
	// 1. Retrying error
	if reqs[0].ID != "km:err:s-retry" || reqs[0].ErrorType != model.ErrRateLimit || reqs[0].ErrorStatus != 429 || reqs[0].Origin != model.OriginSubagent {
		t.Errorf("req[0] = %+v", reqs[0])
	}
	// 2. Preserved interrupted usage
	if reqs[1].ID != "km:r:s-int" || reqs[1].OutputTokens != 250 || reqs[1].DurationMS == nil || *reqs[1].DurationMS != 3000 {
		t.Errorf("req[1] = %+v", reqs[1])
	}
	// 3. Standalone compaction usage
	if reqs[2].InputTokens != 80000 || reqs[2].OutputTokens != 1200 || reqs[2].DurationMS == nil || *reqs[2].DurationMS != 5000 {
		t.Errorf("req[2] = %+v", reqs[2])
	}
	// 4. Terminal 403 quota failure
	if reqs[3].ID != "km:err:s-fail" || reqs[3].ErrorType != model.ErrRateLimit || reqs[3].ErrorStatus != 403 {
		t.Errorf("req[3] = %+v", reqs[3])
	}

	if len(turns) != 2 || turns[0].Ended != model.TurnInterrupted || turns[1].Ended != model.TurnInterrupted {
		t.Errorf("turns = %+v", turns)
	}
	if len(events) != 2 || events[0].Kind != model.EventInterrupt || !strings.Contains(events[0].Data, `"during_tool":true`) || events[1].Kind != model.EventCompaction {
		t.Errorf("events = %+v", events)
	}
	if !strings.Contains(events[1].Data, `"pre_tokens":120000`) || !strings.Contains(events[1].Data, `"post_tokens":30000`) {
		t.Errorf("compaction event data = %s", events[1].Data)
	}
}

func TestIncrementalSince(t *testing.T) {
	part1 := strings.Join([]string{
		`{"type":"turn.prompt","input":[{"type":"text","text":"hi"}],"origin":{"kind":"user"},"time":1700000001000}`,
		`{"type":"context.append_loop_event","event":{"type":"step.begin","uuid":"s1","turnId":"0","step":1},"time":1700000001010}`,
		`{"type":"llm.request","kind":"loop","model":"k3","time":1700000001020}`,
		`{"type":"usage.record","model":"kimi-code/k3","usage":{"inputOther":100,"output":250,"inputCacheRead":500,"inputCacheCreation":0},"usageScope":"turn","time":1700000003020}`,
	}, "\n") + "\n"
	part2 := strings.Join([]string{
		`{"type":"context.append_loop_event","event":{"type":"step.end","uuid":"s1","turnId":"0","step":1,"finishReason":"end_turn","usage":{"inputOther":100,"output":250,"inputCacheRead":500,"inputCacheCreation":0},"llmFirstTokenLatencyMs":600,"llmStreamDurationMs":1400},"time":1700000003025}`,
		`{"type":"turn.ended","turnId":0,"reason":"completed","durationMs":2030,"time":1700000003030}`,
	}, "\n") + "\n"

	f := model.SourceFile{Path: "/tmp/sessions/wd_x/session_inc/agents/main/wire.jsonl", Agent: model.AgentKimiCode}
	var req1 model.Request
	res1, err := New().Parse(context.Background(), f, strings.NewReader(part1), 0, func(r model.Record) {
		if v, ok := r.(model.Request); ok {
			req1 = v
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if req1.ID != "km:r:s1" || req1.TTFTMS != nil {
		t.Fatalf("first pass req = %+v", req1)
	}

	var req2 model.Request
	var turn2 model.Turn
	res2, err := New().Parse(context.Background(), f, strings.NewReader(part1+part2), res1.NextOffset, func(r model.Record) {
		switch v := r.(type) {
		case model.Request:
			req2 = v
		case model.Turn:
			turn2 = v
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if res2.NextOffset != int64(len(part1+part2)) {
		t.Errorf("NextOffset = %d, want %d", res2.NextOffset, len(part1+part2))
	}
	// Must reuse the exact same request ID and enrich TTFT + GenTokens.
	if req2.ID != req1.ID || req2.TTFTMS == nil || *req2.TTFTMS != 600 || req2.GenTokens == nil || *req2.GenTokens != 249 {
		t.Errorf("second pass req = %+v", req2)
	}
	if turn2.Ended != model.TurnCompleted {
		t.Errorf("second pass turn = %+v", turn2)
	}
}
