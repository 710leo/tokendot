package insight

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/transcript"
)

func buildFor(t *testing.T, f *fixture, id string) digest {
	t.Helper()
	e := newEngine(t, f, newFakeRunner(), nil)
	sessions, err := loadSessions(context.Background(), querier{f.db})
	if err != nil {
		t.Fatal(err)
	}
	d, err := e.buildDigest(context.Background(), sessions, sessions[id], time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDigestClaudeCode(t *testing.T) {
	f := newFixture(t)
	f.project(1, "tokendot")
	id := "claude-code:fmt"
	file := f.writeCC("fmt", []ccTurn{
		{uuid: "u1", prompt: "Fix   the\n\tbug in main.go", last: "Fixed it."},
		{uuid: "u2", prompt: "<task-notification>done</task-notification>", last: "automation text"},
		{uuid: "u3", prompt: "another notification"},
		{uuid: "u4", prompt: "stop"},
	})
	f.session(id, model.AgentClaudeCode, "", 1, day(18, 10, 0), day(18, 11, 0), file)
	f.session(id+"/agent-x", model.AgentClaudeCode, id, 1, day(18, 10, 1), day(18, 10, 2), "/x")
	f.turn("cc:t:u1", id, day(18, 10, 0), 192_000, "human", "completed")
	f.turn("cc:t:u2", id, day(18, 10, 5), 1000, "automation", "completed")
	f.turn("cc:t:u3", id, day(18, 10, 6), 1000, "automation", "completed")
	f.turn("cc:t:u4", id, day(18, 10, 10), 45_000, "human", "interrupted")
	f.tool("t1", id, "cc:t:u1", day(18, 10, 1), "read", 1, 0)
	f.tool("t2", id, "cc:t:u1", day(18, 10, 1), "read", 1, 0)
	f.tool("t3", id, "cc:t:u1", day(18, 10, 1), "edit", 1, 0)
	f.tool("t4", id, "cc:t:u1", day(18, 10, 2), "exec", 1, 1)
	f.tool("t5", id, "cc:t:u1", day(18, 10, 2), "exec", 0, 0)
	f.tool("t6", id, "cc:t:u2", day(18, 10, 5), "other", -1, 0)
	f.tool("t7", id, "cc:t:u3", day(18, 10, 6), "mcp", 1, 0)
	f.event("ev0", id, day(18, 9, 59), "compaction")
	f.event("ev1", id, day(18, 10, 10)+45_000, "interrupt")
	f.event("ev2", id, day(18, 10, 11), "compaction")
	f.event("ev3", id, day(18, 10, 11), "mode_change")
	f.request("r1", id, day(18, 10, 0), "human", "message", 1.5, "")
	f.request("r2", id+"/agent-x", day(18, 10, 1), "subagent", "message", 0.25, "")

	d := buildFor(t, f, id)
	want := `Session: agent=claude-code project=tokendot started=2026-11-18 10:00 turns=2 cost=$1.75
[1] user (10:00): Fix the bug in main.go
    agent: 5 tool calls (read 2, edit 1, exec 2; verify 1; failed 1), 3m12s, completed
    agent said last: Fixed it.
    (+2 automation turns, 2 tool calls)
[2] user (10:10): stop
    agent: no tool calls, 45s, interrupted
    agent said last: looking
events: compaction at turn 2; interrupted at turn 2`
	if d.text != want {
		t.Fatalf("digest:\n%s\nwant:\n%s", d.text, want)
	}
	if d.redacted != 0 || len(d.prompts) != 2 || d.prompts[0] != "Fix the bug in main.go" {
		t.Fatalf("redacted %d prompts %q", d.redacted, d.prompts)
	}

	// With the file gone the turns are still listed, without text.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE sessions SET last_at = last_at + 1 WHERE id = ?`, id) // invalidate the cache
	d = buildFor(t, f, id)
	if strings.Contains(d.text, "Fix the bug") || !strings.Contains(d.text, "[1] user (10:00)\n    agent: 5 tool calls") ||
		!strings.Contains(d.text, "[2] user (10:10)\n") || strings.Contains(d.text, "said last") || len(d.prompts) != 0 {
		t.Fatalf("missing file:\n%s", d.text)
	}
}

func TestDigestCodex(t *testing.T) {
	f := newFixture(t)
	id := "codex:s1"
	file := f.writeCodex("s1", []cxTurn{
		{id: "t1", prompt: "Add a flag", last: "Added."},
		{id: "t2", prompt: "/review", aborted: true},
	})
	f.session(id, model.AgentCodex, "", 0, day(18, 10, 0), day(18, 11, 0), file)
	f.turn("cx:t1", id, day(18, 10, 0), 5000, "human", "completed")
	f.turn("cx:t2", id, day(18, 10, 30), 7000, "human", "interrupted")
	d := buildFor(t, f, id)
	for _, s := range []string{
		"Session: agent=codex project=(none) started=2026-11-18 10:00 turns=2 cost=$0.00",
		"[1] user (10:00): Add a flag\n    agent: no tool calls, 5s, completed\n    agent said last: Added.",
		"[2] user (10:30): /review\n    agent: no tool calls, 7s, interrupted\n",
	} {
		if !strings.Contains(d.text+"\n", s) {
			t.Fatalf("digest lacks %q:\n%s", s, d.text)
		}
	}
	if strings.Contains(d.text, "AGENTS") || strings.Contains(d.text, "environment_context") || strings.Contains(d.text, "second user message") {
		t.Fatalf("injected or later message used:\n%s", d.text)
	}
}

func TestReadCodexRestartedTurn(t *testing.T) {
	f := newFixture(t)
	// A repeated task_started restarts the turn: the copied history of a
	// forked thread is not the prompt.
	path := f.writeCodex("fork", []cxTurn{{id: "t1", prompt: "parent prompt", last: "parent last"}, {id: "t1", prompt: "fork prompt", last: "fork last"}})
	got, err := transcript.TurnTexts(model.AgentCodex, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got["cx:t1"].Prompt != "fork prompt" || got["cx:t1"].Last != "fork last" {
		t.Fatalf("got %+v", got)
	}
}

func TestReadClaudeTolerant(t *testing.T) {
	f := newFixture(t)
	path := f.writeCC("tol", []ccTurn{{uuid: "u1", prompt: "hello", last: "bye"}})
	b, _ := os.ReadFile(path)
	// A corrupt line, blocks as content, and an unfinished last line.
	extra := "{not json\n" +
		`{"type":"user","uuid":"u2","message":{"content":[{"type":"text","text":"block one"},{"type":"image"},{"type":"text","text":"block two"}]}}` + "\n" +
		`{"type":"assistant","uuid":"x","message":{"content":[{"type":"text","text":"first"},{"type":"text","text":"second"}]}}` + "\n" +
		`{"type":"assistant","uuid":"y","message":{"content":[{"type":"text","text":"partial`
	os.WriteFile(path, append(b, extra...), 0o600)
	got, err := transcript.TurnTexts(model.AgentClaudeCode, path, []string{"cc:t:u1", "cc:t:u2"})
	if err != nil {
		t.Fatal(err)
	}
	if got["cc:t:u1"] != (transcript.TurnText{Prompt: "hello", Last: "bye"}) || got["cc:t:u2"] != (transcript.TurnText{Prompt: "block one\nblock two", Last: "second"}) {
		t.Fatalf("got %+v", got)
	}
}

// humanTurns returns n human turns, one minute apart.
func humanTurns(n int) []digestTurn {
	var out []digestTurn
	for i := range n {
		d := int64(1000)
		out = append(out, digestTurn{id: fmt.Sprintf("t%d", i+1), started: day(18, 10, 0) + int64(i)*60_000, duration: &d, origin: "human", ended: "completed"})
	}
	return out
}

func noEvents(func(int64, string)) {}

func TestDigestTruncation(t *testing.T) {
	s := &sessionRow{id: "s", agent: model.AgentClaudeCode, started: day(18, 10, 0)}

	t.Run("prompt and last text", func(t *testing.T) {
		texts := map[string]transcript.TurnText{"t1": {Prompt: strings.Repeat("p", 700), Last: strings.Repeat("界", 400)}}
		d := assembleDigest(s, humanTurns(1), nil, texts, time.UTC, 0, noEvents)
		wantPrompt := strings.Repeat("p", 599) + "…"
		if !strings.Contains(d.text, ": "+wantPrompt+"\n") || d.prompts[0] != wantPrompt {
			t.Fatalf("prompt not cut to 600:\n%s", d.text)
		}
		if !strings.Contains(d.text, "agent said last: "+strings.Repeat("界", 299)+"…") {
			t.Fatalf("last text not cut to 300:\n%s", d.text)
		}
		short := map[string]transcript.TurnText{"t1": {Prompt: strings.Repeat("p", 600)}}
		if d := assembleDigest(s, humanTurns(1), nil, short, time.UTC, 0, noEvents); !strings.Contains(d.text, strings.Repeat("p", 600)+"\n") {
			t.Fatal("600 characters cut")
		}
	})

	t.Run("24 turns", func(t *testing.T) {
		texts := map[string]transcript.TurnText{}
		for i := range 30 {
			texts[fmt.Sprintf("t%d", i+1)] = transcript.TurnText{Prompt: fmt.Sprintf("prompt %d", i+1)}
		}
		d := assembleDigest(s, humanTurns(30), nil, texts, time.UTC, 0, noEvents)
		if !strings.Contains(d.text, "[12] user") || strings.Contains(d.text, "[13] user") || strings.Contains(d.text, "[18] user") ||
			!strings.Contains(d.text, "[19] user") || !strings.Contains(d.text, "[30] user") || !strings.Contains(d.text, "\n... 6 turns omitted ...\n[19]") {
			t.Fatalf("digest:\n%s", d.text)
		}
		if !strings.Contains(d.text, "turns=30") || len(d.prompts) != 24 {
			t.Fatalf("header or prompts: %d", len(d.prompts))
		}
		d = assembleDigest(s, humanTurns(24), nil, texts, time.UTC, 0, noEvents)
		if strings.Contains(d.text, "omitted") {
			t.Fatal("24 turns shortened")
		}
	})

	t.Run("8000 characters", func(t *testing.T) {
		texts := map[string]transcript.TurnText{}
		for i := range 20 {
			texts[fmt.Sprintf("t%d", i+1)] = transcript.TurnText{Prompt: fmt.Sprintf("%d %s", i+1, strings.Repeat("x", 700)), Last: strings.Repeat("y", 400)}
		}
		d := assembleDigest(s, humanTurns(20), nil, texts, time.UTC, 0, func(add func(int64, string)) { add(day(18, 10, 0), "compaction") })
		n := utf8.RuneCountInString(d.text)
		if n > maxDigestChars {
			t.Fatalf("%d characters", n)
		}
		// The first and the last turns stay, the middle goes.
		if !strings.Contains(d.text, "[1] user") || !strings.Contains(d.text, "[20] user") || strings.Contains(d.text, "[10] user") ||
			!strings.Contains(d.text, "turns omitted") || !strings.HasSuffix(d.text, "events: compaction at turn 1") {
			t.Fatalf("digest:\n%s", d.text)
		}
		if n < maxDigestChars-1200 {
			t.Fatalf("dropped more than needed: %d characters", n)
		}
	})
}

func TestDigestCacheInvalidation(t *testing.T) {
	f := newFixture(t)
	f.eligible("claude-code:c", model.AgentClaudeCode, 0, day(18, 10, 0))
	e := newEngine(t, f, newFakeRunner(), nil)
	sessions, _ := loadSessions(context.Background(), querier{f.db})
	build := func() string {
		d, err := e.buildDigest(context.Background(), sessions, sessions["claude-code:c"], time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		return d.text
	}
	d1 := build()
	if build() != d1 {
		t.Fatal("unstable")
	}
	f.writeCC("claude-code:c", []ccTurn{{uuid: "claude-code:c-u1", prompt: "a much longer rewritten first prompt"}})
	if d2 := build(); d2 == d1 || !strings.Contains(d2, "rewritten") {
		t.Fatalf("file change not picked up:\n%s", d2)
	}
}
