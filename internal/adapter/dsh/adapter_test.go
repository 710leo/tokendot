package dsh

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/710leo/tokendot/internal/model"
)

// The logs in testdata/sessions are synthetic. They follow dsh's writer as of
// 0.3.0-rc.1; the resumed one copies the event order and field names of logs
// dsh 0.2.2-rc.5 and 0.3.0-rc.1 wrote in live runs, with made-up content.
const (
	mainID    = "session-0b7e6c1e-5f0a-4c55-9d1e-2a4f3c9d8e01"
	childID   = "6f1c2d3e-4a5b-4c6d-8e7f-90a1b2c3d4e5"
	forkID    = "session-9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d"
	resumedID = "session-3c4d5e6f-7a8b-4c9d-8e0f-1a2b3c4d5e6f"
	t0        = int64(1796090400000)
)

func samplePath(id string) string {
	return filepath.Join("testdata", "sessions", "--work-demo--", id, "session.v4.jsonl")
}

type parsed struct {
	res      model.ParseResult
	sessions []model.Session
	turns    map[string]model.Turn
	reqs     map[string]model.Request
	tools    map[string]model.ToolCall
	events   []model.SessionEvent
	order    []string
}

func parseBytes(t *testing.T, path string, data []byte, since int64) parsed {
	t.Helper()
	out := parsed{turns: map[string]model.Turn{}, reqs: map[string]model.Request{}, tools: map[string]model.ToolCall{}}
	res, err := New().Parse(context.Background(), model.SourceFile{Path: path, Agent: model.AgentDsh}, bytes.NewReader(data), since, func(r model.Record) {
		switch v := r.(type) {
		case model.Session:
			out.sessions = append(out.sessions, v)
			out.order = append(out.order, v.ID)
		case model.Turn:
			out.turns[v.ID] = v
			out.order = append(out.order, v.ID)
		case model.Request:
			out.reqs[v.ID] = v
			out.order = append(out.order, v.ID)
		case model.ToolCall:
			out.tools[v.ID] = v
			out.order = append(out.order, v.ID)
		case model.SessionEvent:
			out.events = append(out.events, v)
			out.order = append(out.order, v.ID)
		default:
			t.Fatalf("unexpected record %T", r)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	out.res = res
	return out
}

func parseFile(t *testing.T, path string) parsed {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return parseBytes(t, path, data, 0)
}

func val[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestMatch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DSH_HOME", home)
	a := New()
	dir := filepath.Join(home, "sessions", "--work-demo--", "session-1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"session.v3.jsonl.zstd", "session.v4.jsonl.zstd", "session.lock"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	good := []string{
		filepath.Join(dir, "session.v4.jsonl.zstd"),
		filepath.Join(home, "sessions", "_no-cwd", "s2", "session.v4.jsonl"),
		filepath.Join(home, "sessions", "--work-demo--", "s3", "session.v12.jsonl.zstd"),
	}
	bad := []string{
		filepath.Join(dir, "session.v3.jsonl.zstd"), // an older generation beside a newer one
		filepath.Join(dir, "session.lock"),
		filepath.Join(home, "sessions", "--work-demo--", "s4", "session.v1.jsonl"),
		filepath.Join(home, "sessions", "--work-demo--", "s4", "session.jsonl"),
		filepath.Join(home, "sessions", "--work-demo--", "s4", "session.v0.jsonl"),
		filepath.Join(home, "sessions", "--work-demo--", "session.v4.jsonl"),
		filepath.Join(home, "sessions", "a", "b", "c", "session.v4.jsonl"),
		filepath.Join(t.TempDir(), "--work-demo--", "s5", "session.v4.jsonl"),
	}
	for _, p := range good {
		if !a.Match(p) {
			t.Errorf("Match(%q) = false, want true", p)
		}
	}
	for _, p := range bad {
		if a.Match(p) {
			t.Errorf("Match(%q) = true, want false", p)
		}
	}
}

func TestHomeDir(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	for env, want := range map[string]string{
		"":         filepath.Join(home, ".dsh"),
		"  ":       filepath.Join(home, ".dsh"),
		"~/alt":    filepath.Join(home, "alt"),
		"/srv/dsh": filepath.Clean("/srv/dsh"),
	} {
		t.Setenv("DSH_HOME", env)
		if got := HomeDir(); got != want && !(env == "/srv/dsh" && filepath.IsAbs(got)) {
			t.Errorf("DSH_HOME=%q: HomeDir() = %q, want %q", env, got, want)
		}
	}
}

func TestParseMainSession(t *testing.T) {
	p := parseFile(t, samplePath(mainID))
	if len(p.res.UnknownTypes) != 0 {
		t.Errorf("unknown types: %v", p.res.UnknownTypes)
	}
	if len(p.sessions) != 1 {
		t.Fatalf("sessions = %d", len(p.sessions))
	}
	s := p.sessions[0]
	if s.ID != "dsh:"+mainID || s.Agent != model.AgentDsh || s.ParentID != "" || s.Cwd != "/work/demo" ||
		s.Title != "Fix failing main test" || s.StartedAt != t0 || s.LastAt != t0+52002 {
		t.Errorf("session = %+v", s)
	}

	if len(p.turns) != 3 {
		t.Fatalf("turns = %d: %v", len(p.turns), p.turns)
	}
	t1 := p.turns["ds:t:"+mainID+":1"]
	if t1.Origin != model.OriginHuman || t1.Ended != model.TurnCompleted || val(t1.DurationMS) != int64(14320) ||
		t1.Model != "deepseek-flash" || t1.PromptChars != 44 || t1.PromptFlags != model.PromptHasPath {
		t.Errorf("turn 1 = %+v", t1)
	}
	t2 := p.turns["ds:t:"+mainID+":2"]
	if t2.Origin != model.OriginHuman || t2.Ended != model.TurnInterrupted || t2.PromptFlags&model.PromptHasImage == 0 {
		t.Errorf("turn 2 = %+v", t2)
	}
	t3 := p.turns["ds:t:"+mainID+":3"]
	if t3.Origin != model.OriginAutomation || t3.Ended != model.TurnCompleted {
		t.Errorf("turn 3 = %+v", t3)
	}

	if len(p.reqs) != 6 {
		t.Fatalf("requests = %d: %v", len(p.reqs), p.order)
	}
	e1 := p.reqs["ds:err:"+mainID+":1.1.0"]
	if e1.ErrorType != model.ErrRateLimit || e1.ErrorStatus != 429 || e1.Model != "deepseek-flash" || e1.Effort != "high" ||
		e1.StartedAt != t0+1015 || e1.TS != t0+1390 || e1.TurnID != t1.ID || e1.OutputTokens != 0 {
		t.Errorf("rate-limit error = %+v", e1)
	}
	r1 := p.reqs["ds:r:a-1"]
	if r1.InputTokens != 1200 || r1.OutputTokens != 300 || r1.CacheReadTokens != 8000 || r1.Model != "deepseek-flash" ||
		r1.Effort != "high" || r1.Origin != model.OriginHuman || r1.TurnID != t1.ID {
		t.Errorf("request 1 = %+v", r1)
	}
	// The retry started at llm/retry-started; reasoning came first.
	if r1.StartedAt != t0+2400 || r1.TS != t0+6060 || val(r1.DurationMS) != int64(3660) || val(r1.TTFTMS) != int64(800) ||
		val(r1.ThinkingMS) != int64(1300) || val(r1.GenTokens) != int64(299) || val(r1.GenMS) != int64(2860) {
		t.Errorf("request 1 timing: start=%d ts=%d dur=%v ttft=%v think=%v gen=%v/%v", r1.StartedAt-t0, r1.TS-t0,
			val(r1.DurationMS), val(r1.TTFTMS), val(r1.ThinkingMS), val(r1.GenTokens), val(r1.GenMS))
	}
	r2 := p.reqs["ds:r:a-2"]
	// An empty first fragment is not a token.
	if r2.StartedAt != t0+9220 || val(r2.TTFTMS) != int64(2780) || r2.ThinkingMS != nil || val(r2.GenTokens) != int64(449) || val(r2.GenMS) != int64(3250) {
		t.Errorf("request 2 timing: start=%d ttft=%v think=%v gen=%v/%v", r2.StartedAt-t0, val(r2.TTFTMS), val(r2.ThinkingMS), val(r2.GenTokens), val(r2.GenMS))
	}
	e2 := p.reqs["ds:err:"+mainID+":2.1.0"]
	if e2.ErrorType != model.ErrServerError || e2.ErrorStatus != 503 || e2.StartedAt != t0+21005 || e2.TurnID != t2.ID {
		t.Errorf("server error = %+v", e2)
	}
	if _, ok := p.reqs["ds:r:a-3"]; ok {
		t.Error("a response cancelled before its usage arrived became a request")
	}
	c := p.reqs["ds:cmp:"+mainID+":cmp-1"]
	if c.Origin != model.OriginHuman || c.TurnID != "" || c.InputTokens != 9000 || c.OutputTokens != 800 ||
		c.StartedAt != t0+30000 || c.TS != t0+34000 || c.Model != "deepseek-flash" {
		t.Errorf("compaction request = %+v", c)
	}
	r4 := p.reqs["ds:r:a-4"]
	if r4.Origin != model.OriginAutomation || r4.TurnID != t3.ID || r4.GenTokens != nil {
		t.Errorf("request 4 = %+v", r4)
	}

	if len(p.tools) != 3 {
		t.Fatalf("tools = %d", len(p.tools))
	}
	edit := p.tools["ds:tool:"+mainID+":call_00_a1"]
	if edit.Kind != model.ToolEdit || val(edit.OK) != true || val(edit.LinesAdded) != 2 || val(edit.LinesRemoved) != 1 ||
		edit.Model != "deepseek-flash" || edit.TurnID != t1.ID || edit.InputHash == "" {
		t.Errorf("edit = %+v", edit)
	}
	bash := p.tools["ds:tool:"+mainID+":call_01_b2"]
	if bash.Kind != model.ToolExec || val(bash.OK) != false || !bash.Verify || !bash.GitCommit || bash.PRCreate ||
		val(bash.DurationMS) != int64(3089) || bash.ResultChars != 4 {
		t.Errorf("bash = %+v", bash)
	}
	sub := p.tools["ds:tool:"+mainID+":call_00_c3"]
	if sub.Kind != model.ToolAgent || sub.Origin != model.OriginAutomation || val(sub.OK) != true {
		t.Errorf("subagent call = %+v", sub)
	}

	var kinds []string
	for _, e := range p.events {
		kinds = append(kinds, e.Kind+" "+e.Data)
	}
	want := []string{
		`mode_change {"mode":"plan"}`,
		`interrupt {"during_tool":false}`,
		`mode_change {"mode":"default"}`,
		`compaction {"pre_tokens":9700,"trigger":"manual"}`,
	}
	if strings.Join(kinds, "\n") != strings.Join(want, "\n") {
		t.Errorf("events:\n%s\nwant:\n%s", strings.Join(kinds, "\n"), strings.Join(want, "\n"))
	}
}

func TestParseSubagent(t *testing.T) {
	p := parseFile(t, samplePath(childID))
	if len(p.sessions) != 1 {
		t.Fatalf("sessions = %d", len(p.sessions))
	}
	s := p.sessions[0]
	if s.ID != "dsh:"+childID || s.ParentID != "dsh:"+mainID || s.Title != "Review the diff" {
		t.Errorf("session = %+v", s)
	}
	r := p.reqs["ds:r:ca-1"]
	if r.Origin != model.OriginSubagent || r.Model != "deepseek-v4-pro" || r.Effort != "max" || r.InputTokens != 4000 {
		t.Errorf("request = %+v", r)
	}
	for _, tr := range p.turns {
		if tr.Origin != model.OriginSubagent {
			t.Errorf("turn = %+v", tr)
		}
	}
	read := p.tools["ds:tool:"+childID+":call_00_d4"]
	if read.Kind != model.ToolRead || read.Origin != model.OriginSubagent || read.ResultChars != 5 {
		t.Errorf("read = %+v", read)
	}
}

func TestParseForkSkipsInheritedHistory(t *testing.T) {
	p := parseFile(t, samplePath(forkID))
	if len(p.sessions) != 1 {
		t.Fatalf("sessions = %d", len(p.sessions))
	}
	s := p.sessions[0]
	if s.ParentID != "" || s.Title != "Fix failing main test" || s.StartedAt != t0+60000 || s.LastAt != t0+63002 {
		t.Errorf("session = %+v", s)
	}
	if len(p.turns) != 1 || len(p.reqs) != 1 || len(p.tools) != 0 || len(p.events) != 0 {
		t.Fatalf("records: %v", p.order)
	}
	r, ok := p.reqs["ds:r:fa-1"]
	if !ok || r.Model != "deepseek-v4-pro" || r.Effort != "max" || r.TurnID != "ds:t:"+forkID+":2" {
		t.Errorf("request = %+v", r)
	}
}

// compress writes a log the way dsh does: the header alone in the first
// frame, then the events in frames of n rows.
func compress(t *testing.T, plain []byte, n int) (data []byte, frameStarts []int64) {
	t.Helper()
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderCRC(true))
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	rows := bytes.SplitAfter(plain, []byte("\n"))
	if len(rows[len(rows)-1]) == 0 {
		rows = rows[:len(rows)-1]
	}
	groups := [][][]byte{rows[:1]}
	for i := 1; i < len(rows); i += n {
		groups = append(groups, rows[i:min(i+n, len(rows))])
	}
	for _, g := range groups {
		frameStarts = append(frameStarts, int64(len(data)))
		data = enc.EncodeAll(bytes.Join(g, nil), data)
	}
	return data, frameStarts
}

// A session resumed by later processes, as live dsh logs lay it out: a
// non-inherited end-seed before each resumed turn, bookkeeping events, a failed
// compaction, two compactions back to back, a response killed before its usage
// arrived and a request for a model the API does not serve.
func TestParseResumedSession(t *testing.T) {
	p := parseFile(t, samplePath(resumedID))
	if len(p.res.UnknownTypes) != 0 {
		t.Errorf("unknown types: %v", p.res.UnknownTypes)
	}
	r0, r1, r3 := t0+3600000, t0+3660000, t0+3780000
	if len(p.sessions) != 1 {
		t.Fatalf("sessions = %d", len(p.sessions))
	}
	if s := p.sessions[0]; s.Title != "Count notes lines" || s.StartedAt != r0 || s.LastAt != r3+322 {
		t.Errorf("session = %+v", s)
	}

	if len(p.turns) != 4 {
		t.Fatalf("turns = %d: %v", len(p.turns), p.order)
	}
	durs := []int64{826, 8191, 2293, 313}
	ends := []string{model.TurnCompleted, model.TurnCompleted, model.TurnInterrupted, model.TurnInterrupted}
	for i := range 4 {
		tr := p.turns[fmt.Sprintf("ds:t:%s:%d", resumedID, i+1)]
		if tr.Origin != model.OriginHuman || tr.Ended != ends[i] || val(tr.DurationMS) != durs[i] {
			t.Errorf("turn %d = %+v", i+1, tr)
		}
	}

	// Four answered steps, two compaction summaries and the rejected model;
	// neither the failed compaction nor the killed response left usage.
	if len(p.reqs) != 7 {
		t.Fatalf("requests = %d: %v", len(p.reqs), p.order)
	}
	type timing struct{ start, ts, ttft, think any }
	check := func(id string, in, out, cached int64, want timing) {
		t.Helper()
		r, ok := p.reqs[id]
		if !ok {
			t.Errorf("no request %s", id)
			return
		}
		got := timing{r.StartedAt, r.TS, val(r.TTFTMS), val(r.ThinkingMS)}
		if r.InputTokens != in || r.OutputTokens != out || r.CacheReadTokens != cached || got != want ||
			r.Model != "deepseek-flash" || r.Origin != model.OriginHuman || r.GenTokens != nil {
			t.Errorf("%s = %+v, timing %+v", id, r, got)
		}
	}
	check("ds:r:ra-1", 6000, 60, 0, timing{r0 + 425, r0 + 630, int64(105), int64(70)})
	check("ds:r:ra-2", 150, 5, 6016, timing{r0 + 680, r0 + 820, int64(100), nil})
	check("ds:r:ra-3", 170, 60, 6650, timing{r1 + 2584, r1 + 2784, int64(170), nil})
	check("ds:r:ra-4", 2300, 2, 5630, timing{r1 + 8054, r1 + 8194, int64(100), nil})
	check("ds:cmp:"+resumedID+":cmp-b", 420, 660, 6780, timing{r1 + 2830, r1 + 5430, nil, nil})
	check("ds:cmp:"+resumedID+":cmp-c", 1300, 700, 5500, timing{r1 + 5440, r1 + 8040, nil, nil})
	e := p.reqs["ds:err:"+resumedID+":4.1.0"]
	if e.ErrorType != model.ErrOther || e.ErrorStatus != 400 || e.Model != "deepseek-nope" || e.StartedAt != r3+204 || e.TS != r3+317 {
		t.Errorf("error = %+v", e)
	}
	if c := p.reqs["ds:cmp:"+resumedID+":cmp-b"]; c.TurnID != "ds:t:"+resumedID+":2" {
		t.Errorf("compaction turn = %q", c.TurnID)
	}

	if len(p.tools) != 2 {
		t.Fatalf("tools = %d", len(p.tools))
	}
	for _, id := range []string{"call_00_r1", "call_00_r2"} {
		if b := p.tools["ds:tool:"+resumedID+":"+id]; b.Kind != model.ToolExec || val(b.OK) != true || val(b.DurationMS) != int64(34) {
			t.Errorf("%s = %+v", id, b)
		}
	}

	var kinds []string
	for _, e := range p.events {
		kinds = append(kinds, e.Kind+" "+e.Data)
	}
	// The second compaction follows the first with no request between them,
	// so the context it started from is unknown.
	want := []string{
		`compaction {"pre_tokens":6820,"trigger":"auto"}`,
		`compaction {"trigger":"auto"}`,
		`interrupt {"during_tool":false}`,
	}
	if strings.Join(kinds, "\n") != strings.Join(want, "\n") {
		t.Errorf("events:\n%s\nwant:\n%s", strings.Join(kinds, "\n"), strings.Join(want, "\n"))
	}
}

func TestParseCompressed(t *testing.T) {
	plain, err := os.ReadFile(samplePath(mainID))
	if err != nil {
		t.Fatal(err)
	}
	want := parseBytes(t, "session.v4.jsonl", plain, 0)
	data, starts := compress(t, plain, 7)
	path := "session.v4.jsonl.zstd"

	got := parseBytes(t, path, data, 0)
	if got.res.NextOffset != int64(len(data)) || len(got.res.UnknownTypes) != 0 {
		t.Errorf("NextOffset = %d of %d, unknown %v", got.res.NextOffset, len(data), got.res.UnknownTypes)
	}
	if strings.Join(got.order, " ") != strings.Join(want.order, " ") {
		t.Errorf("records differ:\n%v\n%v", got.order, want.order)
	}
	for id, r := range want.reqs {
		g := got.reqs[id]
		g.SrcOff, r.SrcOff = 0, 0
		if val(g.TTFTMS) != val(r.TTFTMS) || g.InputTokens != r.InputTokens || g.StartedAt != r.StartedAt || g.TS != r.TS {
			t.Errorf("%s: %+v, want %+v", id, g, r)
		}
	}

	// A frame torn at the end of the file is left for the next read.
	torn := append(bytes.Clone(data), data[starts[3]:starts[4]-3]...)
	got = parseBytes(t, path, torn, 0)
	if got.res.NextOffset != int64(len(data)) || len(got.reqs) != len(want.reqs) {
		t.Errorf("torn: NextOffset = %d, want %d; %d requests", got.res.NextOffset, len(data), len(got.reqs))
	}

	// Reading on from a frame emits only what that frame and later ones changed.
	since := starts[len(starts)-2]
	got = parseBytes(t, path, data, since)
	if len(got.sessions) != 1 {
		t.Errorf("incremental read emitted %d sessions", len(got.sessions))
	}
	for _, id := range got.order[1:] {
		if strings.Contains(id, ":t:") {
			if tr := got.turns[id]; tr.SrcOff < since {
				t.Errorf("%s emitted with SrcOff %d < %d", id, tr.SrcOff, since)
			}
		}
	}
	if _, ok := got.reqs["ds:r:a-1"]; ok {
		t.Error("an earlier frame's request was emitted again")
	}
	if _, ok := got.turns["ds:t:"+mainID+":3"]; !ok {
		t.Error("the last turn was not emitted")
	}

	// A frame that fails its checksum is skipped and counted.
	bad := bytes.Clone(data)
	bad[starts[2]-1] ^= 0xff
	got = parseBytes(t, path, bad, 0)
	if got.res.UnknownTypes["(unreadable zstd frame)"] != 1 || got.res.NextOffset != int64(len(data)) {
		t.Errorf("corrupt frame: unknown %v, NextOffset %d", got.res.UnknownTypes, got.res.NextOffset)
	}
}

func TestParseEdgeCases(t *testing.T) {
	header := `{"type":"session","version":4,"id":"session-x","createdAt":1796090400000,"cwd":"/work/demo","isSeeded":false,"delegationDepth":0}` + "\n"
	// A log with no prompt yet holds no work.
	got := parseBytes(t, "session.v4.jsonl", []byte(header+`{"type":"permission/preset","seq":1,"time":1796090400005,"data":{"preset":"default"}}`+"\n"), 0)
	if len(got.order) != 0 || got.res.NextOffset == 0 {
		t.Errorf("empty session: %v, NextOffset %d", got.order, got.res.NextOffset)
	}
	// A header cut short is not consumed.
	got = parseBytes(t, "session.v4.jsonl", []byte(header[:40]), 0)
	if got.res.NextOffset != 0 || len(got.order) != 0 {
		t.Errorf("torn header: %+v", got)
	}
	// Unknown event types are counted; a turn killed mid-way ends at its last event when the next starts.
	lines := header + strings.Join([]string{
		`{"type":"turn/start","seq":1,"time":1796090401000,"data":{"turn":1}}`,
		`{"type":"step/start","seq":2,"time":1796090401001,"data":{"turn":1,"step":1}}`,
		`{"type":"user/message","seq":3,"time":1796090401002,"data":{"role":"user","content":[{"type":"text","text":"/review the change"}],"source":{"kind":"user"},"id":"u"}}`,
		`{"type":"future/thing","seq":4,"time":1796090401500,"data":{}}`,
		`{"type":"turn/start","seq":5,"time":1796090409000,"data":{"turn":2}}`,
		`{"type":"step/start","seq":6,"time":1796090409001,"data":{"turn":2,"step":1}}`,
		`{"type":"user/message","seq":7,"time":1796090409002,"data":{"role":"user","content":[{"type":"text","text":"go on"}],"source":{"kind":"subagent-settled"},"id":"u2"}}`,
	}, "\n") + "\n"
	got = parseBytes(t, "session.v4.jsonl", []byte(lines), 0)
	if got.res.UnknownTypes["future/thing"] != 1 {
		t.Errorf("unknown = %v", got.res.UnknownTypes)
	}
	t1 := got.turns["ds:t:session-x:1"]
	if t1.Ended != model.TurnInterrupted || val(t1.DurationMS) != int64(500) || t1.PromptFlags&model.PromptIsCommand == 0 {
		t.Errorf("turn 1 = %+v", t1)
	}
	if t2 := got.turns["ds:t:session-x:2"]; t2.Ended != model.TurnOpen || t2.Origin != model.OriginAutomation {
		t.Errorf("turn 2 = %+v", t2)
	}
}

func TestReadLogSkipsInherited(t *testing.T) {
	var types []string
	err := ReadLog(samplePath(forkID), func(h *Header, ev *Event) bool {
		if h.ID != forkID {
			t.Errorf("header id = %q", h.ID)
		}
		types = append(types, ev.Type)
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(types, " "); got != "turn/start step/start user/message assistant/message step/end turn/end" {
		t.Errorf("events = %s", got)
	}
}

func TestClassifyError(t *testing.T) {
	for _, c := range []struct {
		code   string
		status int
		want   string
	}{
		{"RATE_LIMIT", 429, model.ErrRateLimit},
		{"QUOTA", 402, model.ErrRateLimit},
		{"SERVER", 503, model.ErrServerError},
		{"HTTP_502", 0, model.ErrServerError},
		{"AUTH", 401, model.ErrAuth},
		{"MISSING_CREDENTIAL", 0, model.ErrAuth},
		{"TIMEOUT", 0, model.ErrOther},
		{"CONTEXT_WINDOW_EXCEEDED", 400, model.ErrOther},
	} {
		if got := classifyError(c.code, c.status); got != c.want {
			t.Errorf("classifyError(%q, %d) = %q, want %q", c.code, c.status, got, c.want)
		}
	}
}

func TestToolKindsAndEditLines(t *testing.T) {
	for name, want := range map[string]string{
		"bash": model.ToolExec, "pwsh": model.ToolExec, "read": model.ToolRead, "glob": model.ToolSearch,
		"apply_patch": model.ToolEdit, "web_fetch": model.ToolWeb, "subagent_fork": model.ToolAgent,
		"mcp__github__search": model.ToolMCP, "todo_write": model.ToolOther, "run_code": model.ToolOther,
	} {
		if got := toolKind(name); got != want {
			t.Errorf("toolKind(%q) = %q, want %q", name, got, want)
		}
	}
	for _, c := range []struct {
		name, args string
		added      int
		removed    int
		ok         bool
	}{
		{"write", `{"file_path":"a.go","content":"x\ny\n"}`, 2, 0, true},
		{"edit", `{"file_path":"a.go","old_string":"x","new_string":"y\nz"}`, 2, 1, true},
		{"str_replace_editor", `{"command":"str_replace","path":"a.go","old_str":"x\ny"}`, 0, 2, true},
		{"str_replace_editor", `{"command":"create","path":"a.go","file_text":"x"}`, 1, 0, true},
		{"str_replace_editor", `{"command":"view","path":"a.go"}`, 0, 0, false},
		{"apply_patch", `{"input":"*** Begin Patch\n*** Update File: a.go\n@@\n-x\n+y\n+z\n*** Delete File: b.go\n*** End Patch"}`, 2, 1, true},
		{"read", `{"file_path":"a.go"}`, 0, 0, false},
	} {
		a, r, ok := editLines(c.name, []byte(c.args))
		if a != c.added || r != c.removed || ok != c.ok {
			t.Errorf("editLines(%s, %s) = %d, %d, %v", c.name, c.args, a, r, ok)
		}
	}
}
