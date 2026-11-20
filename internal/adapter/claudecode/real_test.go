package claudecode

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

// TestRealSessions runs the adapter over this machine's Claude Code sessions
// and logs aggregate totals only: no paths, titles or content, since these are
// the user's real sessions. Opt in with TOKENDOT_REAL=1.
func TestRealSessions(t *testing.T) {
	if os.Getenv("TOKENDOT_REAL") != "1" {
		t.Skip("set TOKENDOT_REAL=1 to scan real sessions")
	}
	a := New()
	var paths []string
	for _, root := range a.Roots() {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && a.Match(p) {
				paths = append(paths, p)
			}
			return nil
		})
	}

	type totals struct {
		Files          int               `json:"files"`
		Bytes          int64             `json:"bytes"`
		Requests       map[string]int    `json:"requests"`
		Tokens         map[string]tokens `json:"tokens"`
		AdvisorTokens  map[string]tokens `json:"advisor_tokens"`
		Errors         map[string]int    `json:"errors"`
		Turns          map[string]int    `json:"turns"`
		PromptCharsSum int               `json:"prompt_chars_sum"`
		Tools          map[string]int    `json:"tools"`
		ResultCharsSum int               `json:"result_chars_sum"`
		Events         map[string]int    `json:"events"`
		Unknown        map[string]int    `json:"unknown_types"`
		ReportedFiles  int               `json:"files_with_cost_state"`
		Elapsed        string            `json:"elapsed"`
		Largest        map[string]any    `json:"largest_file"`
		Findings       map[string]int    `json:"findings_inputs"`
	}
	tot := totals{
		Requests: map[string]int{}, Tokens: map[string]tokens{}, AdvisorTokens: map[string]tokens{},
		Errors: map[string]int{}, Turns: map[string]int{}, Tools: map[string]int{}, Events: map[string]int{},
		Unknown: map[string]int{}, Findings: map[string]int{},
	}
	// Edit and verify activity per session file and per top-level session
	// (a subagent's work counted with its parent).
	type activity struct{ edit, verify bool }
	perFile := map[string]*activity{}
	perTop := map[string]*activity{}
	note := func(m map[string]*activity, id string, edit, verify bool) {
		a := m[id]
		if a == nil {
			a = &activity{}
			m[id] = a
		}
		a.edit = a.edit || edit
		a.verify = a.verify || verify
	}
	add := func(dst map[string]tokens, src map[string]tokens) {
		for m, v := range src {
			d := dst[m]
			d.Input += v.Input
			d.Output += v.Output
			d.CacheRead += v.CacheRead
			d.CacheWrite += v.CacheWrite
			d.CacheWrite1h += v.CacheWrite1h
			d.Reasoning += v.Reasoning
			dst[m] = d
		}
	}

	var largestSize int64
	var largestTime time.Duration
	start := time.Now()
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		st, _ := f.Stat()
		var recs []model.Record
		t0 := time.Now()
		res, err := a.Parse(context.Background(), model.SourceFile{Path: p, Agent: model.AgentClaudeCode}, f, 0,
			func(r model.Record) { recs = append(recs, r) })
		el := time.Since(t0)
		f.Close()
		if err != nil {
			t.Errorf("parse error: %v", err)
			continue
		}
		if st.Size() > largestSize {
			largestSize, largestTime = st.Size(), el
		}
		tot.Files++
		tot.Bytes += st.Size()
		for _, r := range recs {
			switch r := r.(type) {
			case model.Turn:
				if r.Origin != model.OriginHuman {
					continue
				}
				tot.Findings["human_turns"]++
				for bit, name := range map[int]string{model.PromptHasPath: "path", model.PromptHasURL: "url",
					model.PromptHasImage: "image", model.PromptHasErrorText: "error_text", model.PromptIsCommand: "command"} {
					if r.PromptFlags&bit != 0 {
						tot.Findings["human_turns_"+name]++
					}
				}
				const anchors = model.PromptHasPath | model.PromptHasURL | model.PromptHasImage | model.PromptHasErrorText
				if r.PromptChars >= 20 && r.PromptFlags&model.PromptIsCommand == 0 {
					tot.Findings["human_turns_20plus_not_command"]++
					if r.PromptFlags&anchors == 0 {
						tot.Findings["human_turns_20plus_not_command_no_anchor"]++
					}
				}
			case model.ToolCall:
				if r.Kind == model.ToolExec {
					tot.Findings["exec_calls"]++
					if r.Verify {
						tot.Findings["exec_calls_verify"]++
					}
				}
				top, _, _ := strings.Cut(r.SessionID, "/")
				edit := r.Kind == model.ToolEdit
				note(perFile, r.SessionID, edit, r.Verify)
				note(perTop, top, edit, r.Verify)
			}
		}
		s := summarize(recs)
		tot.Requests["message"] += s.Requests.Message
		tot.Requests["advisor"] += s.Requests.Advisor
		tot.Requests["error"] += s.Requests.Error
		add(tot.Tokens, s.Tokens)
		add(tot.AdvisorTokens, s.AdvisorTokens)
		for k, v := range s.Errors {
			tot.Errors[k] += v
		}
		tot.Turns["count"] += s.Turns.Count
		tot.Turns["completed"] += s.Turns.Completed
		tot.Turns["interrupted"] += s.Turns.Interrupted
		tot.Turns["open"] += s.Turns.Open
		tot.PromptCharsSum += s.Turns.PromptCharsSum
		tot.Tools["count"] += s.ToolCalls.Count
		tot.Tools["ok"] += s.ToolCalls.OK
		tot.Tools["failed"] += s.ToolCalls.Failed
		tot.Tools["unknown"] += s.ToolCalls.Unknown
		tot.ResultCharsSum += s.ToolCalls.ResultCharsSum
		for k, v := range s.Events {
			tot.Events[k] += v
		}
		for k, v := range res.UnknownTypes {
			tot.Unknown[k] += v
		}
		if len(s.Reported) > 0 {
			tot.ReportedFiles++
		}
	}
	for _, m := range []struct {
		name string
		acts map[string]*activity
	}{{"sessions", perFile}, {"top_sessions", perTop}} {
		for _, a := range m.acts {
			if a.edit {
				tot.Findings[m.name+"_with_edit"]++
				if !a.verify {
					tot.Findings[m.name+"_with_edit_no_verify"]++
				}
			}
		}
	}
	tot.Elapsed = time.Since(start).Round(time.Millisecond).String()
	tot.Largest = map[string]any{"bytes": largestSize, "parse": largestTime.Round(time.Millisecond).String()}
	out, _ := json.MarshalIndent(tot, "", " ")
	t.Logf("real sessions:\n%s", out)
}
