package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

const testdata = "../../../testdata"

// parseBytes runs the adapter over b and returns the emitted records in order.
func parseBytes(t *testing.T, path string, b []byte, since int64) ([]model.Record, model.ParseResult) {
	t.Helper()
	var recs []model.Record
	res, err := New().Parse(context.Background(), model.SourceFile{Path: path, Agent: model.AgentClaudeCode},
		bytes.NewReader(b), since, func(r model.Record) { recs = append(recs, r) })
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return recs, res
}

// key identifies a record the way the store upserts it.
func key(r model.Record) string {
	switch r := r.(type) {
	case model.Session:
		return "session/" + r.ID
	case model.Request:
		return "request/" + r.ID
	case model.Turn:
		return "turn/" + r.ID
	case model.ToolCall:
		return "tool/" + r.ID
	case model.SessionEvent:
		return "event/" + r.ID
	case model.ReportedCost:
		return fmt.Sprintf("cost/%s/%d/%s", r.SessionID, r.Seq, r.Model)
	case model.RateLimit:
		return "rate/" + r.Agent + "/" + r.Name
	}
	panic(fmt.Sprintf("unexpected record %T", r))
}

func upsert(m map[string]model.Record, recs []model.Record) {
	for _, r := range recs {
		m[key(r)] = r
	}
}

func fixtures(t *testing.T) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(filepath.Join(testdata, "claude-code"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".jsonl") {
			paths = append(paths, p)
		}
		return err
	})
	if err != nil || len(paths) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	sort.Strings(paths)
	return paths
}

// tokens matches the six token classes in expected.json.
type tokens struct {
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
	CacheRead    int64 `json:"cache_read"`
	CacheWrite   int64 `json:"cache_write"`
	CacheWrite1h int64 `json:"cache_write_1h"`
	Reasoning    int64 `json:"reasoning"`
}

type reported struct {
	Seq        int    `json:"seq"`
	Model      string `json:"model"`
	Input      int64  `json:"input"`
	Output     int64  `json:"output"`
	CacheRead  int64  `json:"cache_read"`
	CacheWrite int64  `json:"cache_write"`
}

// summary is the shape of one Claude Code entry in testdata/expected.json.
type summary struct {
	Agent      string  `json:"agent"`
	SessionID  string  `json:"session_id"`
	ParentID   string  `json:"parent_id"`
	Cwd        *string `json:"cwd"`
	Client     *string `json:"client"`
	CLIVersion *string `json:"cli_version"`
	Title      *string `json:"title"`
	StartedAt  int64   `json:"started_at"`
	LastAt     int64   `json:"last_at"`
	Requests   struct {
		Message int `json:"message"`
		Advisor int `json:"advisor"`
		Error   int `json:"error"`
	} `json:"requests"`
	Tokens               map[string]tokens `json:"tokens"`
	AdvisorTokens        map[string]tokens `json:"advisor_tokens"`
	MessageOrigins       map[string]int    `json:"message_origins"`
	Errors               map[string]int    `json:"errors"`
	DurationSum          int64             `json:"request_duration_ms_sum"`
	RequestsWithDuration int               `json:"requests_with_duration"`
	TTFTSum              int64             `json:"request_ttft_ms_sum"`
	RequestsWithTTFT     int               `json:"requests_with_ttft"`
	ThinkingSum          int64             `json:"request_thinking_ms_sum"`
	RequestsWithThinking int               `json:"requests_with_thinking"`
	GenTokensSum         int64             `json:"request_gen_tokens_sum"`
	GenMSSum             int64             `json:"request_gen_ms_sum"`
	RequestsWithGen      int               `json:"requests_with_gen"`
	Turns                struct {
		Count          int            `json:"count"`
		Completed      int            `json:"completed"`
		Interrupted    int            `json:"interrupted"`
		Open           int            `json:"open"`
		DurationMSSum  int64          `json:"duration_ms_sum"`
		PromptCharsSum int            `json:"prompt_chars_sum"`
		Origins        map[string]int `json:"origins"`
	} `json:"turns"`
	ToolCalls struct {
		Count           int            `json:"count"`
		OK              int            `json:"ok"`
		Failed          int            `json:"failed"`
		Unknown         int            `json:"unknown"`
		ResultCharsSum  int            `json:"result_chars_sum"`
		DurationMSSum   int64          `json:"duration_ms_sum"`
		WithDuration    int            `json:"with_duration"`
		ByKind          map[string]int `json:"by_kind"`
		LinesAddedSum   int            `json:"lines_added_sum"`
		LinesRemovedSum int            `json:"lines_removed_sum"`
		WithLines       int            `json:"with_lines"`
		GitCommit       int            `json:"git_commit"`
		PRCreate        int            `json:"pr_create"`
	} `json:"tool_calls"`
	Events     map[string]int       `json:"events"`
	Reported   []reported           `json:"reported"`
	RateLimits map[string]rateLimit `json:"rate_limits"`
}

type rateLimit struct {
	TS            int64   `json:"ts"`
	UsedPercent   float64 `json:"used_percent"`
	WindowMinutes int64   `json:"window_minutes"`
	ResetsAt      int64   `json:"resets_at"`
}

func strp(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func addTokens(m map[string]tokens, r model.Request) {
	t := m[r.Model]
	t.Input += r.InputTokens
	t.Output += r.OutputTokens
	t.CacheRead += r.CacheReadTokens
	t.CacheWrite += r.CacheWriteTokens
	t.CacheWrite1h += r.CacheWrite1hTokens
	t.Reasoning += r.ReasoningTokens
	m[r.Model] = t
}

func summarize(recs []model.Record) summary {
	s := summary{
		Tokens: map[string]tokens{}, AdvisorTokens: map[string]tokens{}, MessageOrigins: map[string]int{},
		Errors: map[string]int{}, Events: map[string]int{}, Reported: []reported{}, RateLimits: map[string]rateLimit{},
	}
	s.Turns.Origins = map[string]int{}
	s.ToolCalls.ByKind = map[string]int{}
	for _, r := range recs {
		switch r := r.(type) {
		case model.Session:
			s.Agent, s.SessionID, s.ParentID, s.StartedAt, s.LastAt = r.Agent, r.ID, r.ParentID, r.StartedAt, r.LastAt
			s.Cwd, s.Client, s.CLIVersion, s.Title = strp(r.Cwd), strp(r.Client), strp(r.CLIVersion), strp(r.Title)
		case model.Request:
			switch {
			case r.ErrorType != "":
				s.Requests.Error++
				s.Errors[r.ErrorType]++
			case r.Kind == model.KindAdvisor:
				s.Requests.Advisor++
				addTokens(s.AdvisorTokens, r)
			default:
				s.Requests.Message++
				addTokens(s.Tokens, r)
				s.MessageOrigins[string(r.Origin)]++
				if r.DurationMS != nil {
					s.DurationSum += *r.DurationMS
					s.RequestsWithDuration++
				}
				if r.TTFTMS != nil {
					s.TTFTSum += *r.TTFTMS
					s.RequestsWithTTFT++
				}
				if r.ThinkingMS != nil {
					s.ThinkingSum += *r.ThinkingMS
					s.RequestsWithThinking++
				}
				if r.GenTokens != nil && r.GenMS != nil {
					s.GenTokensSum += *r.GenTokens
					s.GenMSSum += *r.GenMS
					s.RequestsWithGen++
				}
			}
		case model.Turn:
			s.Turns.Count++
			switch r.Ended {
			case model.TurnCompleted:
				s.Turns.Completed++
			case model.TurnInterrupted:
				s.Turns.Interrupted++
			case model.TurnOpen:
				s.Turns.Open++
			}
			if r.DurationMS != nil {
				s.Turns.DurationMSSum += *r.DurationMS
			}
			s.Turns.PromptCharsSum += r.PromptChars
			s.Turns.Origins[string(r.Origin)]++
		case model.ToolCall:
			s.ToolCalls.Count++
			switch {
			case r.OK == nil:
				s.ToolCalls.Unknown++
			case *r.OK:
				s.ToolCalls.OK++
			default:
				s.ToolCalls.Failed++
			}
			s.ToolCalls.ResultCharsSum += r.ResultChars
			if r.DurationMS != nil {
				s.ToolCalls.DurationMSSum += *r.DurationMS
				s.ToolCalls.WithDuration++
			}
			s.ToolCalls.ByKind[r.Kind]++
			if r.LinesAdded != nil {
				s.ToolCalls.LinesAddedSum += *r.LinesAdded
				s.ToolCalls.WithLines++
			}
			if r.LinesRemoved != nil {
				s.ToolCalls.LinesRemovedSum += *r.LinesRemoved
			}
			if r.GitCommit {
				s.ToolCalls.GitCommit++
			}
			if r.PRCreate {
				s.ToolCalls.PRCreate++
			}
		case model.SessionEvent:
			s.Events[r.Kind]++
		case model.ReportedCost:
			s.Reported = append(s.Reported, reported{r.Seq, r.Model, r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens})
		case model.RateLimit:
			s.RateLimits[r.Name] = rateLimit{r.TS, r.UsedPercent, r.WindowMinutes, r.ResetsAt}
		}
	}
	sortReported(s.Reported)
	return s
}

func sortReported(r []reported) {
	sort.Slice(r, func(i, j int) bool {
		if r[i].Seq != r[j].Seq {
			return r[i].Seq < r[j].Seq
		}
		return r[i].Model < r[j].Model
	})
}

func TestFixturesMatchReference(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(testdata, "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	for _, path := range fixtures(t) {
		rel, _ := filepath.Rel(testdata, path)
		t.Run(filepath.Base(path), func(t *testing.T) {
			entry, ok := all[filepath.ToSlash(rel)]
			if !ok {
				t.Fatalf("no expected entry for %s", rel)
			}
			var want summary
			if err := json.Unmarshal(entry, &want); err != nil {
				t.Fatal(err)
			}
			if want.Reported == nil {
				want.Reported = []reported{}
			}
			sortReported(want.Reported)
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			recs, _ := parseBytes(t, path, b, 0)
			got := summarize(recs)
			// The reference names a parent only for subagent files. Asking it
			// rather than the path keeps the separator out of the test, so the
			// adapter's own reading of the path is checked through the IDs.
			if want.ParentID != "" {
				// The reference does not read .meta.json files; check the
				// title against the sidecar instead.
				var meta struct {
					Description string `json:"description"`
				}
				mb, _ := os.ReadFile(strings.TrimSuffix(path, ".jsonl") + ".meta.json")
				_ = json.Unmarshal(mb, &meta)
				if got.Title == nil || *got.Title != meta.Description {
					t.Errorf("subagent title = %v, want meta description %q", got.Title, meta.Description)
				}
				got.Title, want.Title = nil, nil
			}
			gv, wv := reflect.ValueOf(got), reflect.ValueOf(want)
			for i := 0; i < gv.NumField(); i++ {
				g, w := gv.Field(i).Interface(), wv.Field(i).Interface()
				if !reflect.DeepEqual(g, w) {
					gj, _ := json.Marshal(g)
					wj, _ := json.Marshal(w)
					t.Errorf("%s:\n got  %s\n want %s", gv.Type().Field(i).Name, gj, wj)
				}
			}
		})
	}
}

// lineEnds returns the offset just past each newline in b.
func lineEnds(b []byte) []int {
	var ends []int
	for i, c := range b {
		if c == '\n' {
			ends = append(ends, i+1)
		}
	}
	return ends
}

func fullMap(t *testing.T, path string, b []byte) map[string]model.Record {
	recs, _ := parseBytes(t, path, b, 0)
	m := map[string]model.Record{}
	upsert(m, recs)
	return m
}

func diffMaps(t *testing.T, label string, got, want map[string]model.Record) {
	t.Helper()
	for k, w := range want {
		if g, ok := got[k]; !ok {
			t.Errorf("%s: missing %s", label, k)
		} else if !reflect.DeepEqual(g, w) {
			t.Errorf("%s: %s differs:\n got  %+v\n want %+v", label, k, g, w)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("%s: extra %s", label, k)
		}
	}
}

func TestIncremental(t *testing.T) {
	for _, path := range fixtures(t) {
		t.Run(filepath.Base(path), func(t *testing.T) {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			want := fullMap(t, path, b)
			ends := lineEnds(b)
			// Every boundary on small files, an even spread on larger ones.
			step := max(1, len(ends)/150)
			for i := 0; i < len(ends); i += step {
				split := ends[i]
				prefix, res := parseBytes(t, path, b[:split], 0)
				if res.NextOffset != int64(split) {
					t.Fatalf("prefix NextOffset = %d, want %d", res.NextOffset, split)
				}
				rest, _ := parseBytes(t, path, b, int64(split))
				got := map[string]model.Record{}
				upsert(got, prefix)
				upsert(got, rest)
				diffMaps(t, fmt.Sprintf("split at line %d", i+1), got, want)
				if t.Failed() {
					return
				}
			}

			// Nothing new past the end means nothing to emit.
			_, res := parseBytes(t, path, b, 0)
			if recs, _ := parseBytes(t, path, b, res.NextOffset); len(recs) != 0 {
				t.Errorf("since = NextOffset emitted %d records", len(recs))
			}

			// A cut inside a line leaves that line for the next run.
			if len(ends) > 3 {
				cut := ends[len(ends)/2] + 5
				recs, res := parseBytes(t, path, b[:cut], 0)
				if res.NextOffset != int64(ends[len(ends)/2]) {
					t.Errorf("mid-line cut NextOffset = %d, want %d", res.NextOffset, ends[len(ends)/2])
				}
				whole, _ := parseBytes(t, path, b[:ends[len(ends)/2]], 0)
				if !reflect.DeepEqual(recs, whole) {
					t.Errorf("mid-line cut emitted different records than the parse up to the boundary")
				}
			}
		})
	}
}

func TestIDsUniqueAndStable(t *testing.T) {
	for _, path := range fixtures(t) {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		first, _ := parseBytes(t, path, b, 0)
		second, _ := parseBytes(t, path, b, 0)
		seen := map[string]bool{}
		for _, r := range first {
			k := key(r)
			if seen[k] {
				t.Errorf("%s: duplicate %s", filepath.Base(path), k)
			}
			seen[k] = true
		}
		if !reflect.DeepEqual(first, second) {
			t.Errorf("%s: two parses differ", filepath.Base(path))
		}
	}
}

// Synthetic lines for the robustness cases. Field order follows Claude Code,
// which writes "type" after the large "message" object.
const (
	lnUser      = `{"parentUuid":null,"message":{"role":"user","content":"hello"},"type":"user","uuid":"u1","timestamp":"2026-11-01T10:00:00.000Z","cwd":"/w","entrypoint":"cli","version":"2.1.0","origin":{"kind":"human"}}`
	lnAssistant = `{"message":{"id":"msg_1","model":"claude-opus-5-5","stop_reason":"end_turn","content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":3,"output_tokens":5,"cache_read_input_tokens":7,"cache_creation_input_tokens":11,"cache_creation":{"ephemeral_1h_input_tokens":2},"iterations":[{"type":"message","input_tokens":3},{"type":"advisor_message","model":"claude-opus-5-5","input_tokens":100,"output_tokens":10},{"type":"mystery","input_tokens":1}]}},"requestId":"req_1","type":"assistant","uuid":"a1","timestamp":"2026-11-01T10:00:02.000Z","entrypoint":"cli"}`
	lnNoReqID   = `{"message":{"id":"msg_2","model":"claude-opus-5-5","stop_reason":"end_turn","content":[],"usage":{"input_tokens":1,"output_tokens":1}},"type":"assistant","uuid":"a2","timestamp":"2026-11-01T10:00:03.000Z"}`
	lnUnknown   = `{"type":"brand-new-thing","timestamp":"2026-11-01T10:00:04.000Z"}`
)

func lines(ls ...string) []byte { return []byte(strings.Join(ls, "\n") + "\n") }

func byKey(recs []model.Record) map[string]model.Record {
	m := map[string]model.Record{}
	upsert(m, recs)
	return m
}

func TestRobustness(t *testing.T) {
	const path = "/x/projects/p/s1.jsonl"

	t.Run("malformed line", func(t *testing.T) {
		recs, res := parseBytes(t, path, lines(lnUser, `{"type":"assistant","message":{`, lnAssistant), 0)
		m := byKey(recs)
		if _, ok := m["request/cc:msg_1:req_1"]; !ok {
			t.Errorf("request after the malformed line is missing: %v", keys(m))
		}
		if len(res.UnknownTypes) != 1 || res.UnknownTypes["iteration:mystery"] != 1 {
			t.Errorf("UnknownTypes = %v", res.UnknownTypes)
		}
	})

	t.Run("truncated last line", func(t *testing.T) {
		b := append(lines(lnUser), []byte(lnAssistant)...)
		recs, res := parseBytes(t, path, b, 0)
		if res.NextOffset != int64(len(lnUser)+1) {
			t.Errorf("NextOffset = %d, want %d", res.NextOffset, len(lnUser)+1)
		}
		for _, r := range recs {
			if _, ok := r.(model.Request); ok {
				t.Errorf("the unterminated line produced %v", key(r))
			}
		}
	})

	t.Run("unknown record type", func(t *testing.T) {
		recs, res := parseBytes(t, path, lines(lnUser, lnUnknown), 0)
		if res.UnknownTypes["brand-new-thing"] != 1 {
			t.Errorf("UnknownTypes = %v", res.UnknownTypes)
		}
		// Its timestamp still extends the session, as in the reference.
		s := byKey(recs)["session/claude-code:s1"].(model.Session)
		if s.LastAt != 1793527204000 {
			t.Errorf("LastAt = %d", s.LastAt)
		}
	})

	t.Run("advisor and unknown iteration", func(t *testing.T) {
		recs, res := parseBytes(t, path, lines(lnUser, lnAssistant), 0)
		m := byKey(recs)
		adv, ok := m["request/cc:msg_1:req_1:adv1"].(model.Request)
		if !ok || adv.Kind != model.KindAdvisor || adv.InputTokens != 100 || adv.Origin != model.OriginHuman || adv.TurnID != "cc:t:u1" {
			t.Errorf("advisor = %+v (%v)", adv, keys(m))
		}
		msg := m["request/cc:msg_1:req_1"].(model.Request)
		if msg.InputTokens != 3 || msg.CacheWrite1hTokens != 2 || msg.Origin != model.OriginHuman {
			t.Errorf("message = %+v", msg)
		}
		if res.UnknownTypes["iteration:mystery"] != 1 {
			t.Errorf("UnknownTypes = %v", res.UnknownTypes)
		}
		turn := m["turn/cc:t:u1"].(model.Turn)
		if turn.Ended != model.TurnCompleted || turn.DurationMS == nil || *turn.DurationMS != 2000 || turn.PromptChars != 5 || turn.Model != "claude-opus-5-5" {
			t.Errorf("turn = %+v", turn)
		}
	})

	t.Run("empty file", func(t *testing.T) {
		recs, res := parseBytes(t, path, nil, 0)
		if len(recs) != 0 || res.NextOffset != 0 || len(res.UnknownTypes) != 0 {
			t.Errorf("recs=%d res=%+v", len(recs), res)
		}
	})

	t.Run("request without requestId", func(t *testing.T) {
		recs, _ := parseBytes(t, path, lines(lnUser, lnNoReqID), 0)
		if _, ok := byKey(recs)["request/cc:msg_2"]; !ok {
			t.Errorf("missing cc:msg_2: %v", keys(byKey(recs)))
		}
	})

	t.Run("very long line", func(t *testing.T) {
		blob := `{"type":"api-request-blob","sessionId":"s","blob":"` + strings.Repeat(`ab\"c`, 1<<20) + `"}`
		recs, res := parseBytes(t, path, lines(lnUser, blob, lnNoReqID), 0)
		if _, ok := byKey(recs)["request/cc:msg_2"]; !ok || len(res.UnknownTypes) != 0 {
			t.Errorf("records after a long line: %v, unknown %v", keys(byKey(recs)), res.UnknownTypes)
		}
	})
}

func keys(m map[string]model.Record) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func TestMatchAndRoots(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	a := New()
	root := filepath.Join(dir, "projects")
	if got := a.Roots(); len(got) != 1 || got[0] != root {
		t.Fatalf("Roots = %v", got)
	}
	cases := map[string]bool{
		"p/s.jsonl":                          true,
		"p/s/subagents/agent-1.jsonl":        true,
		"p/s/subagents/agent-1.meta.json":    false,
		"p/s/tool-results/x.jsonl":           false,
		"p/s/tool-results/x.txt":             false,
		"s.jsonl":                            false,
		"p/s.json":                           false,
		"p/s/other/agent-1.jsonl":            false,
		"p/s/subagents/deeper/agent-1.jsonl": false,
	}
	for rel, want := range cases {
		if got := a.Match(filepath.Join(root, filepath.FromSlash(rel))); got != want {
			t.Errorf("Match(%s) = %v, want %v", rel, got, want)
		}
	}
	if a.Match(filepath.Join(t.TempDir(), "p", "s.jsonl")) {
		t.Error("Match accepted a file outside the root")
	}
	if a.Name() != model.AgentClaudeCode || a.Version() != 10 {
		t.Errorf("Name/Version = %s/%d", a.Name(), a.Version())
	}
}
