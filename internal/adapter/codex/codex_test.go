package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

const testdata = "../../../testdata"

// codexFixtures lists the Codex fixtures as paths relative to testdata.
func codexFixtures(t *testing.T) []string {
	t.Helper()
	var out []string
	root := filepath.Join(testdata, "codex")
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".jsonl") {
			rel, _ := filepath.Rel(testdata, path)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatal("no Codex fixtures")
	}
	sort.Strings(out)
	return out
}

type parsed struct {
	records []model.Record
	res     model.ParseResult
}

func parseBytes(t testing.TB, path string, data []byte, since int64) parsed {
	t.Helper()
	var out parsed
	res, err := New().Parse(context.Background(), model.SourceFile{Path: path, Agent: model.AgentCodex},
		bytes.NewReader(data), since, func(r model.Record) { out.records = append(out.records, r) })
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	out.res = res
	return out
}

func readFixture(t *testing.T, rel string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(testdata, rel))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// summary has the shape of a Codex entry in testdata/expected.json.
type summary struct {
	SessionID  string `json:"session_id"`
	ParentID   string `json:"parent_id"`
	Cwd        string `json:"cwd"`
	Client     string `json:"client"`
	CLIVersion string `json:"cli_version"`
	Origin     string `json:"origin"`
	StartedAt  int64  `json:"started_at"`
	LastAt     int64  `json:"last_at"`
	Requests   struct {
		Message int `json:"message"`
	} `json:"requests"`
	RequestDurationMSSum int64             `json:"request_duration_ms_sum"`
	RequestsWithDuration int               `json:"requests_with_duration"`
	RequestsWithTTFT     int               `json:"requests_with_ttft"`
	RequestsWithThinking int               `json:"requests_with_thinking"`
	GenTokensSum         int64             `json:"request_gen_tokens_sum"`
	GenMSSum             int64             `json:"request_gen_ms_sum"`
	RequestsWithGen      int               `json:"requests_with_gen"`
	Tokens               map[string]tokens `json:"tokens"`
	Turns                struct {
		Count         int   `json:"count"`
		Completed     int   `json:"completed"`
		Interrupted   int   `json:"interrupted"`
		Open          int   `json:"open"`
		DurationMSSum int64 `json:"duration_ms_sum"`
		TTFTMSSum     int64 `json:"ttft_ms_sum"`
		WithTTFT      int   `json:"with_ttft"`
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
		Names           map[string]int `json:"names"`
		LinesAddedSum   int            `json:"lines_added_sum"`
		LinesRemovedSum int            `json:"lines_removed_sum"`
		WithLines       int            `json:"with_lines"`
		GitCommit       int            `json:"git_commit"`
		PRCreate        int            `json:"pr_create"`
	} `json:"tool_calls"`
	Events     map[string]int       `json:"events"`
	RateLimits map[string]rateLimit `json:"rate_limits"`
}

type tokens struct {
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
	CacheRead    int64 `json:"cache_read"`
	CacheWrite   int64 `json:"cache_write"`
	CacheWrite1h int64 `json:"cache_write_1h"`
	Reasoning    int64 `json:"reasoning"`
}

type rateLimit struct {
	TS            int64   `json:"ts"`
	UsedPercent   float64 `json:"used_percent"`
	WindowMinutes int64   `json:"window_minutes"`
	ResetsAt      int64   `json:"resets_at"`
	PlanType      string  `json:"plan_type"`
}

func summarize(t *testing.T, recs []model.Record) summary {
	t.Helper()
	s := summary{Tokens: map[string]tokens{}, Events: map[string]int{}, RateLimits: map[string]rateLimit{}}
	s.ToolCalls.ByKind = map[string]int{}
	s.ToolCalls.Names = map[string]int{}
	sessions := 0
	for _, r := range recs {
		switch r := r.(type) {
		case model.Session:
			sessions++
			s.SessionID, s.ParentID, s.Cwd, s.Client, s.CLIVersion = r.ID, r.ParentID, r.Cwd, r.Client, r.CLIVersion
			s.StartedAt, s.LastAt = r.StartedAt, r.LastAt
		case model.Request:
			s.Requests.Message++
			s.Origin = string(r.Origin)
			if r.DurationMS != nil {
				s.RequestDurationMSSum += *r.DurationMS
				s.RequestsWithDuration++
				if r.StartedAt+*r.DurationMS != r.TS {
					t.Errorf("request %s: started %d + duration %d != ts %d", r.ID, r.StartedAt, *r.DurationMS, r.TS)
				}
			}
			if r.TTFTMS != nil {
				s.RequestsWithTTFT++
			}
			if r.ThinkingMS != nil {
				s.RequestsWithThinking++
			}
			if (r.GenTokens == nil) != (r.GenMS == nil) {
				t.Errorf("request %s: gen tokens %v, gen ms %v", r.ID, r.GenTokens, r.GenMS)
			}
			if r.GenTokens != nil && r.GenMS != nil {
				s.GenTokensSum += *r.GenTokens
				s.GenMSSum += *r.GenMS
				s.RequestsWithGen++
			}
			tk := s.Tokens[r.Model]
			tk.Input += r.InputTokens
			tk.Output += r.OutputTokens
			tk.CacheRead += r.CacheReadTokens
			tk.CacheWrite += r.CacheWriteTokens
			tk.CacheWrite1h += r.CacheWrite1hTokens
			tk.Reasoning += r.ReasoningTokens
			s.Tokens[r.Model] = tk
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
			if r.TTFTMS != nil {
				s.Turns.TTFTMSSum += *r.TTFTMS
				s.Turns.WithTTFT++
			}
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
			s.ToolCalls.Names[r.Name]++
			if (r.LinesAdded == nil) != (r.LinesRemoved == nil) {
				t.Errorf("tool call %s: lines added %v, removed %v", r.ID, r.LinesAdded, r.LinesRemoved)
			}
			if r.LinesAdded != nil && r.LinesRemoved != nil {
				s.ToolCalls.LinesAddedSum += *r.LinesAdded
				s.ToolCalls.LinesRemovedSum += *r.LinesRemoved
				s.ToolCalls.WithLines++
			}
			if r.GitCommit {
				s.ToolCalls.GitCommit++
			}
			if r.PRCreate {
				s.ToolCalls.PRCreate++
			}
		case model.SessionEvent:
			s.Events[r.Kind]++
		case model.RateLimit:
			if r.Agent != model.AgentCodex {
				t.Errorf("rate limit agent %q", r.Agent)
			}
			s.RateLimits[r.Name] = rateLimit{r.TS, r.UsedPercent, r.WindowMinutes, r.ResetsAt, r.PlanType}
		}
	}
	if sessions != 1 {
		t.Errorf("got %d session records, want 1", sessions)
	}
	return s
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
	for _, rel := range codexFixtures(t) {
		t.Run(filepath.Base(rel), func(t *testing.T) {
			entry, ok := all[rel]
			if !ok {
				t.Fatalf("%s missing from expected.json", rel)
			}
			var want summary
			if err := json.Unmarshal(entry, &want); err != nil {
				t.Fatal(err)
			}
			got := summarize(t, parseBytes(t, rel, readFixture(t, rel), 0).records)
			// Every record carries the session's origin; a session without
			// requests has no origin to compare.
			if got.Requests.Message == 0 {
				got.Origin = want.Origin
			}
			normalize(&want)
			normalize(&got)
			if !reflect.DeepEqual(got, want) {
				g, _ := json.MarshalIndent(got, "", " ")
				w, _ := json.MarshalIndent(want, "", " ")
				t.Errorf("summary mismatch\n got: %s\nwant: %s", g, w)
			}
		})
	}
}

// normalize makes empty and nil maps compare equal.
func normalize(s *summary) {
	if len(s.Tokens) == 0 {
		s.Tokens = nil
	}
	if len(s.Events) == 0 {
		s.Events = nil
	}
	if len(s.RateLimits) == 0 {
		s.RateLimits = nil
	}
	if len(s.ToolCalls.ByKind) == 0 {
		s.ToolCalls.ByKind = nil
	}
	if len(s.ToolCalls.Names) == 0 {
		s.ToolCalls.Names = nil
	}
}

func TestOriginOnEveryRecord(t *testing.T) {
	for _, rel := range codexFixtures(t) {
		recs := parseBytes(t, rel, readFixture(t, rel), 0).records
		var origin model.Origin
		check := func(o model.Origin) {
			if origin == "" {
				origin = o
			}
			if o == "" || o != origin {
				t.Errorf("%s: origin %q, want one origin per session (%q)", rel, o, origin)
			}
		}
		for _, r := range recs {
			switch r := r.(type) {
			case model.Request:
				check(r.Origin)
			case model.Turn:
				check(r.Origin)
			case model.ToolCall:
				check(r.Origin)
			}
		}
	}
}

// key identifies a record for upserts.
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
	case model.RateLimit:
		return "rate/" + r.Agent + "/" + r.Name + "/" + strconv.FormatInt(r.TS, 10)
	}
	panic(fmt.Sprintf("unexpected record %T", r))
}

func upsert(dst map[string]model.Record, recs []model.Record) {
	for _, r := range recs {
		dst[key(r)] = r
	}
}

// rateView is what the store keeps of one window's readings: each change,
// as the first reading of a run of equal ones, and the newest reading.
type rateView struct {
	changes []model.RateLimit
	newest  model.RateLimit
}

// rateHistory takes the limit readings out of recs and returns their views
// by window. Reading a file in two parts emits the newest reading of the
// first part, which reading it whole does not; the store drops it.
func rateHistory(recs map[string]model.Record) map[string]rateView {
	var all []model.RateLimit
	for k, r := range recs {
		if l, ok := r.(model.RateLimit); ok {
			all = append(all, l)
			delete(recs, k)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].TS < all[j].TS })
	out := map[string]rateView{}
	for _, l := range all {
		v := out[l.Name]
		if n := len(v.changes); n == 0 || changed(v.changes[n-1], l) {
			v.changes = append(v.changes, l)
		}
		v.newest = l
		out[l.Name] = v
	}
	return out
}

func TestIncremental(t *testing.T) {
	for _, rel := range codexFixtures(t) {
		t.Run(filepath.Base(rel), func(t *testing.T) {
			data := readFixture(t, rel)
			full := parseBytes(t, rel, data, 0)
			want := map[string]model.Record{}
			upsert(want, full.records)
			wantRates := rateHistory(want)

			splits := 0
			for i := 0; i <= len(data); i++ {
				if i != 0 && data[i-1] != '\n' {
					continue
				}
				splits++
				prefix := parseBytes(t, rel, data[:i], 0)
				if prefix.res.NextOffset != int64(i) {
					t.Fatalf("prefix %d: NextOffset %d", i, prefix.res.NextOffset)
				}
				rest := parseBytes(t, rel, data, int64(i))
				got := map[string]model.Record{}
				upsert(got, prefix.records)
				upsert(got, rest.records)
				if gotRates := rateHistory(got); !reflect.DeepEqual(gotRates, wantRates) {
					t.Fatalf("split at %d: rate limits\n got: %+v\nwant: %+v", i, gotRates, wantRates)
				}
				if !reflect.DeepEqual(got, want) {
					for k, w := range want {
						if g, ok := got[k]; !ok || !reflect.DeepEqual(g, w) {
							t.Fatalf("split at %d: %s\n got: %+v\nwant: %+v", i, k, g, w)
						}
					}
					for k := range got {
						if _, ok := want[k]; !ok {
							t.Fatalf("split at %d: extra record %s", i, k)
						}
					}
				}
				if i > 0 && i < len(data) {
					if _, ok := rest.records[0].(model.Session); !ok {
						t.Fatalf("split at %d: first record is %T, want Session", i, rest.records[0])
					}
				}
			}
			if splits < 10 {
				t.Fatalf("only %d split points", splits)
			}

			if again := parseBytes(t, rel, data, full.res.NextOffset); len(again.records) != 0 {
				t.Errorf("since=NextOffset emitted %d records", len(again.records))
			}
		})
	}
}

func TestIDsUniqueAndStable(t *testing.T) {
	for _, rel := range codexFixtures(t) {
		data := readFixture(t, rel)
		a := parseBytes(t, rel, data, 0).records
		b := parseBytes(t, rel, data, 0).records
		if !reflect.DeepEqual(a, b) {
			t.Errorf("%s: two parses differ", rel)
		}
		seen := map[string]bool{}
		for _, r := range a {
			k := key(r)
			if seen[k] {
				t.Errorf("%s: duplicate %s", rel, k)
			}
			seen[k] = true
		}
	}
}

// Synthetic lines for the robustness tests. They mimic the shape of Codex
// rollout lines and contain no real data.
const (
	lMeta       = `{"timestamp":"2026-11-01T10:00:00.000Z","ordinal":0,"type":"session_meta","payload":{"id":"sess-1","cwd":"/w","originator":"codex_exec","source":"exec","cli_version":"1.0.0"}}`
	lStart      = `{"timestamp":"2026-11-01T10:00:01.000Z","ordinal":1,"type":"event_msg","payload":{"type":"task_started","started_at":1793527201,"turn_id":"t1"}}`
	lCtx        = `{"timestamp":"2026-11-01T10:00:01.500Z","ordinal":2,"type":"turn_context","payload":{"turn_id":"t1","model":"m-1","effort":"high"}}`
	lBad        = `{"timestamp":"2026-11-01T10:00:02.000Z","ordinal":3,"type":"event_msg","payload":{"type":`
	lRec        = `{"timestamp":"2026-11-01T10:00:03.000Z","ordinal":4,"type":"token_usage_record","payload":{"turn_id":"t1","response_id":"r1","usage":{"input_tokens":100,"cached_input_tokens":60,"cache_write_input_tokens":5,"output_tokens":20,"reasoning_output_tokens":7}}}`
	lRecDup     = `{"timestamp":"2026-11-01T10:00:04.000Z","ordinal":5,"type":"token_usage_record","payload":{"turn_id":"t1","response_id":"r1","usage":{"input_tokens":999,"cached_input_tokens":0,"output_tokens":999}}}`
	lMystery    = `{"timestamp":"2026-11-01T10:00:05.000Z","ordinal":6,"type":"mystery","payload":{}}`
	lOddEvent   = `{"timestamp":"2026-11-01T10:00:05.100Z","ordinal":7,"type":"event_msg","payload":{"type":"odd_event"}}`
	lOddItem    = `{"timestamp":"2026-11-01T10:00:05.200Z","ordinal":8,"type":"response_item","payload":{"type":"odd_item"}}`
	lNullInfo   = `{"timestamp":"2026-11-01T10:00:06.000Z","ordinal":9,"type":"event_msg","payload":{"type":"token_count","info":null,"rate_limits":null}}`
	lCall       = `{"timestamp":"2026-11-01T10:00:07.000Z","ordinal":10,"type":"response_item","payload":{"type":"function_call","call_id":"c1","name":"read","namespace":"mcp__fs","arguments":"{}"}}`
	lCallOut    = `{"timestamp":"2026-11-01T10:00:08.000Z","ordinal":11,"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":[{"type":"input_text","text":"h\u00e9"},{"type":"input_text","text":"Exit code: 0"}]}}`
	lCount      = `{"timestamp":"2026-11-01T10:00:09.000Z","ordinal":12,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":10,"cached_input_tokens":4,"output_tokens":3}},"rate_limits":{"primary":{"used_percent":12.5,"window_minutes":300,"resets_at":1793530000},"secondary":null,"plan_type":"plus"}}}`
	lAbort      = `{"timestamp":"2026-11-01T10:00:10.000Z","ordinal":13,"type":"event_msg","payload":{"type":"turn_aborted","turn_id":"t1","duration_ms":9000}}`
	lCompacted  = `{"timestamp":"2026-11-01T10:00:11.000Z","ordinal":14,"type":"compacted","payload":{"message":"","replacement_history":[]}}`
	lTruncated  = `{"timestamp":"2026-11-01T10:00:12.000Z","ordinal":15,"type":"token_usage_record","payload":{"turn_id":"t1","respo`
	syntheticFn = "rollout-2026-11-01T10-00-00-sess-1.jsonl"
)

func joinLines(lines ...string) []byte {
	return []byte(strings.Join(lines, "\n") + "\n")
}

func byType[T model.Record](recs []model.Record) []T {
	var out []T
	for _, r := range recs {
		if v, ok := r.(T); ok {
			out = append(out, v)
		}
	}
	return out
}

// rateLine is a token_count line carrying only a primary limit reading.
func rateLine(ord int, ts string, used float64, resetsAt int64) string {
	return fmt.Sprintf(`{"timestamp":"2026-11-01T%s.000Z","ordinal":%d,"type":"event_msg","payload":{"type":"token_count","info":null,"rate_limits":{"primary":{"used_percent":%g,"window_minutes":10080,"resets_at":%d},"secondary":null,"plan_type":"plus"}}}`, ts, ord, used, resetsAt)
}

func TestRateHistory(t *testing.T) {
	lines := []string{lMeta,
		rateLine(1, "10:01:00", 10, 1793600000),
		rateLine(2, "10:02:00", 10, 1793600001), // the reset moved by a second: the same reading
		rateLine(3, "10:03:00", 12, 1793600000),
		rateLine(4, "10:04:00", 12, 1793600000),
		rateLine(5, "10:05:00", 12, 1793600000),
	}
	data := joinLines(lines...)
	at := func(ts int64, used float64) model.RateLimit {
		return model.RateLimit{Agent: model.AgentCodex, Name: "primary", TS: ts, UsedPercent: used, WindowMinutes: 10080, ResetsAt: 1793600000000, PlanType: "plus"}
	}
	// The two changes, then the newest reading, which repeats the second.
	want := []model.RateLimit{at(1793527260000, 10), at(1793527380000, 12), at(1793527500000, 12)}
	if got := byType[model.RateLimit](parseBytes(t, syntheticFn, data, 0).records); !reflect.DeepEqual(got, want) {
		t.Errorf("rate limits\n got %+v\nwant %+v", got, want)
	}

	// Read from the fifth line on: only the newest reading is new.
	since := int64(len(joinLines(lines[:5]...)))
	if got := byType[model.RateLimit](parseBytes(t, syntheticFn, data, since).records); !reflect.DeepEqual(got, want[2:]) {
		t.Errorf("since %d: rate limits = %+v", since, got)
	}
}

func TestRobustness(t *testing.T) {
	complete := joinLines(lMeta, lStart, lCtx, lBad, lRec, lRecDup, lMystery, lOddEvent, lOddItem, lNullInfo, lCall, lCallOut, lCount, lAbort, lCompacted)
	data := append(append([]byte{}, complete...), lTruncated...)
	p := parseBytes(t, syntheticFn, data, 0)

	if p.res.NextOffset != int64(len(complete)) {
		t.Errorf("NextOffset = %d, want %d", p.res.NextOffset, len(complete))
	}
	wantUnknown := map[string]int{"mystery": 1, "event_msg:odd_event": 1, "response_item:odd_item": 1}
	if !reflect.DeepEqual(p.res.UnknownTypes, wantUnknown) {
		t.Errorf("UnknownTypes = %v, want %v", p.res.UnknownTypes, wantUnknown)
	}

	reqs := byType[model.Request](p.records)
	if len(reqs) != 1 {
		t.Fatalf("got %d requests, want 1 (token_usage_record only, first response_id wins)", len(reqs))
	}
	r := reqs[0]
	want := model.Request{
		ID: "cx:r1", SessionID: "codex:sess-1", TurnID: "cx:t1", Agent: model.AgentCodex,
		TS: 1793527203000, Model: "m-1", Effort: "high", Origin: model.OriginAutomation, Kind: model.KindMessage,
		InputTokens: 40, OutputTokens: 20, CacheReadTokens: 60, CacheWriteTokens: 5, ReasoningTokens: 7,
		// The request is taken to start when the step before it ended: here
		// the turn_context at 10:00:01.500.
		StartedAt: 1793527201500, DurationMS: ptr(int64(1500)),
		SrcOff: r.SrcOff,
	}
	if !reflect.DeepEqual(r, want) {
		t.Errorf("request\n got %+v\nwant %+v", r, want)
	}

	turns := byType[model.Turn](p.records)
	if len(turns) != 1 || turns[0].Ended != model.TurnInterrupted || turns[0].StartedAt != 1793527201000 ||
		turns[0].DurationMS == nil || *turns[0].DurationMS != 9000 || turns[0].Model != "m-1" || turns[0].PromptChars != 0 {
		t.Errorf("turns = %+v", turns)
	}

	tools := byType[model.ToolCall](p.records)
	if len(tools) != 1 {
		t.Fatalf("got %d tool calls", len(tools))
	}
	tc := tools[0]
	if tc.ID != "cx:tool:c1" || tc.Name != "mcp__fs.read" || tc.Kind != model.ToolMCP || tc.OK == nil || !*tc.OK ||
		tc.ResultChars != len([]rune("hé\nExit code: 0")) || tc.Model != "m-1" || tc.TurnID != "cx:t1" || tc.InputHash == "" ||
		tc.DurationMS == nil || *tc.DurationMS != 1000 {
		t.Errorf("tool call = %+v", tc)
	}

	events := byType[model.SessionEvent](p.records)
	wantEvents := []model.SessionEvent{
		{ID: "cx:evt:sess-1:13", SessionID: "codex:sess-1", TS: 1793527210000, Kind: model.EventInterrupt, Data: `{"during_tool":false}`, SrcOff: events[0].SrcOff},
		{ID: "cx:evt:sess-1:14", SessionID: "codex:sess-1", TS: 1793527211000, Kind: model.EventCompaction, Data: `{}`, SrcOff: events[1].SrcOff},
	}
	if !reflect.DeepEqual(events, wantEvents) {
		t.Errorf("events\n got %+v\nwant %+v", events, wantEvents)
	}

	rates := byType[model.RateLimit](p.records)
	wantRate := []model.RateLimit{{Agent: model.AgentCodex, Name: "primary", TS: 1793527209000, UsedPercent: 12.5, WindowMinutes: 300, ResetsAt: 1793530000000, PlanType: "plus"}}
	if !reflect.DeepEqual(rates, wantRate) {
		t.Errorf("rate limits = %+v", rates)
	}

	sess := byType[model.Session](p.records)
	if len(sess) != 1 || sess[0].ID != "codex:sess-1" || sess[0].StartedAt != 1793527200000 || sess[0].LastAt != 1793527211000 {
		t.Errorf("session = %+v", sess)
	}
	if _, ok := p.records[0].(model.Session); !ok {
		t.Errorf("first record is %T, want Session", p.records[0])
	}
}

// itemLine is an item_completed event whose item streamed from start to end,
// in milliseconds after 10:00:01. tokens is the raw JSON of
// content_token_count, "" to leave it out.
func itemLine(ord int, typ string, start, end int64, tokens string) string {
	const t0 = 1793527201000
	l := fmt.Sprintf(`{"timestamp":"2026-11-01T10:00:20.000Z","ordinal":%d,"type":"event_msg","payload":{"type":"item_completed",`+
		`"thread_id":"sess-1","turn_id":"t1","item":{"type":"%s","id":"item-%d","content":[{"type":"text","text":"x"}]},`+
		`"started_at_ms":%d,"completed_at_ms":%d`, ord, typ, ord, t0+start, t0+end)
	if tokens != "" {
		l += `,"content_token_count":` + tokens
	}
	return l + `}}`
}

// recordLine is a token_usage_record for the response resp of turn.
func recordLine(ord int, turn, resp string) string {
	return fmt.Sprintf(`{"timestamp":"2026-11-01T10:00:20.000Z","ordinal":%d,"type":"token_usage_record","payload":{"turn_id":"%s",`+
		`"response_id":"%s","usage":{"input_tokens":10,"output_tokens":400}}}`, ord, turn, resp)
}

func TestGenStretch(t *testing.T) {
	type stretch struct{ tokens, ms int64 }
	gens := func(recs []model.Record) map[string]*stretch {
		out := map[string]*stretch{}
		for _, r := range byType[model.Request](recs) {
			if (r.GenTokens == nil) != (r.GenMS == nil) {
				t.Errorf("request %s: gen tokens %v, gen ms %v", r.ID, r.GenTokens, r.GenMS)
			}
			out[r.ID] = nil
			if r.GenTokens != nil && r.GenMS != nil {
				out[r.ID] = &stretch{*r.GenTokens, *r.GenMS}
			}
		}
		return out
	}
	start2 := `{"timestamp":"2026-11-01T10:00:30.000Z","ordinal":40,"type":"event_msg","payload":{"type":"task_started","turn_id":"t2"}}`
	data := joinLines(lMeta, lStart, lCtx,
		// r1: two replies summed; the rest is left out.
		itemLine(20, "AgentMessage", 1000, 3000, "120"),
		itemLine(21, "Reasoning", 3000, 3002, "500"), // thinking is written in one go
		itemLine(22, "AgentMessage", 3000, 4000, "80"),
		itemLine(23, "AgentMessage", 4000, 4100, "49"),   // too short to time
		itemLine(24, "AgentMessage", 4100, 4100, "300"),  // no time
		itemLine(25, "AgentMessage", 4100, 4000, "300"),  // ends before it starts
		itemLine(26, "AgentMessage", 4100, 5100, ""),     // no token count
		itemLine(27, "AgentMessage", 4100, 5100, "60.5"), // not a whole number
		itemLine(28, "UserMessage", 4100, 5100, "300"),
		recordLine(29, "t1", "r1"),
		// r2: what completes after r1's record is r2's.
		itemLine(30, "AgentMessage", 6000, 6500, "50"),
		recordLine(31, "t1", "r2"),
		// r3: a response without replies.
		itemLine(32, "Reasoning", 7000, 7001, "900"),
		recordLine(33, "t1", "r3"),
		// A repeated record takes the replies before it along, so they
		// reach neither r1 nor r4.
		itemLine(34, "AgentMessage", 8000, 9000, "500"),
		recordLine(35, "t1", "r1"),
		recordLine(36, "t1", "r4"),
		// A new turn starts afresh: the reply before it belongs to no
		// response, as at the top of a forked thread.
		itemLine(37, "AgentMessage", 9000, 10000, "500"),
		start2,
		itemLine(41, "AgentMessage", 30000, 31500, "90"),
		recordLine(42, "t2", "r5"),
		// A reply after the last record has no response yet.
		itemLine(43, "AgentMessage", 32000, 33000, "500"),
	)
	p := parseBytes(t, syntheticFn, data, 0)
	if len(p.res.UnknownTypes) != 0 {
		t.Errorf("UnknownTypes = %v", p.res.UnknownTypes)
	}
	want := map[string]*stretch{
		"cx:r1": {198, 3000},
		"cx:r2": {49, 500},
		"cx:r3": nil,
		"cx:r4": nil,
		"cx:r5": {89, 1500},
	}
	if got := gens(p.records); !reflect.DeepEqual(got, want) {
		for id, w := range want {
			if g := got[id]; !reflect.DeepEqual(g, w) {
				t.Errorf("%s: got %+v, want %+v", id, g, w)
			}
		}
		t.Errorf("requests %v", keys(got))
	}

	// Files without token_usage_record lines fall back to token_count,
	// which cannot be tied to replies.
	data = joinLines(lMeta, lStart, lCtx, itemLine(20, "AgentMessage", 1000, 3000, "120"), lCount)
	if got := gens(parseBytes(t, syntheticFn, data, 0).records); !reflect.DeepEqual(got, map[string]*stretch{"cx:sess-1:12": nil}) {
		t.Errorf("fallback requests = %v", got)
	}
}

func TestTTFTAndThinking(t *testing.T) {
	const t0 = int64(1793527201000) // 2026-11-01T10:00:01.000Z
	tsISO := func(offMS int64) string {
		sec := (t0 + offMS) / 1000
		ms := (t0 + offMS) % 1000
		return fmt.Sprintf("2026-11-01T10:%02d:%02d.%03dZ", (sec-1793527200)/60, (sec-1793527200)%60, ms)
	}
	toolCall := func(ord int, callID string, offMS int64, ctOffMS *int64) string {
		meta := ""
		if ctOffMS != nil {
			meta = fmt.Sprintf(`,"internal_chat_message_metadata_passthrough":{"create_time":%.3f}`, float64(t0+*ctOffMS)/1000.0)
		}
		return fmt.Sprintf(`{"timestamp":"%s","ordinal":%d,"type":"response_item","payload":{"type":"custom_tool_call","call_id":"%s","name":"exec","input":"ls"%s}}`,
			tsISO(offMS), ord, callID, meta)
	}
	asstMsg := func(ord int, offMS int64, ctOffMS *int64) string {
		meta := ""
		if ctOffMS != nil {
			meta = fmt.Sprintf(`,"internal_chat_message_metadata_passthrough":{"create_time":%.3f}`, float64(t0+*ctOffMS)/1000.0)
		}
		return fmt.Sprintf(`{"timestamp":"%s","ordinal":%d,"type":"response_item","payload":{"type":"message","role":"assistant","content":[]%s}}`,
			tsISO(offMS), ord, meta)
	}
	toolOut := func(ord int, callID string, offMS int64) string {
		return fmt.Sprintf(`{"timestamp":"%s","ordinal":%d,"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"%s","output":"ok"}}`,
			tsISO(offMS), ord, callID)
	}
	reasItem := func(ord int, start, end int64, summary string) string {
		return fmt.Sprintf(`{"timestamp":"%s","ordinal":%d,"type":"event_msg","payload":{"type":"item_completed","thread_id":"sess-1","turn_id":"t1",`+
			`"item":{"type":"Reasoning","id":"rs-%d","summary_text":%s},"started_at_ms":%d,"completed_at_ms":%d}}`,
			tsISO(end), ord, ord, summary, t0+start, t0+end)
	}
	agentItem := func(ord int, start, end int64) string {
		return fmt.Sprintf(`{"timestamp":"%s","ordinal":%d,"type":"event_msg","payload":{"type":"item_completed","thread_id":"sess-1","turn_id":"t1",`+
			`"item":{"type":"AgentMessage","id":"am-%d","content":[]},"started_at_ms":%d,"completed_at_ms":%d,"content_token_count":20}}`,
			tsISO(end), ord, ord, t0+start, t0+end)
	}
	usageRec := func(ord int, resp string, offMS, reas int64) string {
		return fmt.Sprintf(`{"timestamp":"%s","ordinal":%d,"type":"token_usage_record","payload":{"turn_id":"t1","response_id":"%s",`+
			`"usage":{"input_tokens":100,"output_tokens":200,"reasoning_output_tokens":%d}}}`,
			tsISO(offMS), ord, resp, reas)
	}
	ms := func(v int64) *int64 { return &v }

	// lCtx has timestamp 10:00:01.500Z (offMS = 500).
	data := joinLines(lMeta, lStart, lCtx,
		// r1: reas==0, AgentMessage (local start 2500) preferred over message create_time (2450), before tool (3000).
		// start=500 -> ttft=2000.
		agentItem(10, 2500, 2900),
		asstMsg(11, 2905, ms(2450)),
		toolCall(12, "c1", 3500, ms(3000)),
		usageRec(13, "r1", 3600, 0),
		toolOut(14, "c1", 4000),
		// r2: reas==0, tool_call create_time (5200) comes before AgentMessage (6000); start=4000 -> ttft=1200.
		toolCall(15, "c2", 5900, ms(5200)),
		agentItem(16, 6000, 6400),
		usageRec(17, "r2", 6500, 0),
		toolOut(18, "c2", 7000),
		// r3: reas==0, only assistant message create_time (no AgentMessage item_completed); start=7000 -> ttft=1400.
		asstMsg(19, 9000, ms(8400)),
		usageRec(20, "r3", 9100, 0),
		// r4: reas==0, create_time before stepEnd (skew) -> nil. start=9100, ct=9000.
		toolCall(21, "c4", 10000, ms(9000)),
		usageRec(22, "r4", 10100, 0),
		// r5: reas==0, create_time after token_usage_record -> nil. start=10100, ct=11500, rec=11000.
		toolCall(23, "c5", 10900, ms(11500)),
		usageRec(24, "r5", 11000, 0),
		// r6: reas>0 without summary_text -> ttft nil, thinking nil.
		reasItem(25, 16000, 16010, `[]`),
		usageRec(26, "r6", 16500, 400),
		// r7: reas>0 with summary_text on first Reasoning + trailing untitled Reasoning chunk.
		// start=16500, r1=[17800,23800] (6000ms), r2=[23805,24305] (500ms) -> ttft=1300, thinking=6500.
		reasItem(27, 17800, 23800, `["**Checking files**"]`),
		reasItem(28, 23805, 24305, `[]`),
		agentItem(29, 24400, 25000),
		usageRec(30, "r7", 25100, 500),
		// r8: reas>0 where first Reasoning has no summary, second has summary -> both nil.
		reasItem(31, 29000, 29010, `[]`),
		reasItem(32, 29100, 32100, `["**Late summary**"]`),
		usageRec(33, "r8", 32500, 500),
		// r9: reas>0 where visible output comes BEFORE summary Reasoning -> both nil.
		agentItem(34, 33500, 34000),
		reasItem(35, 34100, 37100, `["**After message**"]`),
		usageRec(36, "r9", 37500, 300),
		// r10: reas>0 with summary_text containing only whitespace / zero duration -> both nil.
		reasItem(37, 39000, 40000, `["  "]`),
		usageRec(38, "r10", 40500, 200),
		// r11: reas>0 with summary_text but 0ms duration -> both nil.
		reasItem(39, 42000, 42000, `["**Instant**"]`),
		usageRec(40, "r11", 42500, 200),
		// Duplicate r1 drains pending items so they do not leak into r12.
		agentItem(41, 43500, 44000),
		usageRec(42, "r1", 44100, 0),
		usageRec(43, "r12", 45000, 0),
	)

	type timing struct{ ttft, thinking *int64 }
	got := map[string]timing{}
	for _, r := range byType[model.Request](parseBytes(t, syntheticFn, data, 0).records) {
		got[r.ID] = timing{r.TTFTMS, r.ThinkingMS}
	}
	want := map[string]timing{
		"cx:r1":  {ms(2000), nil},
		"cx:r2":  {ms(1200), nil},
		"cx:r3":  {ms(1400), nil},
		"cx:r4":  {nil, nil},
		"cx:r5":  {nil, nil},
		"cx:r6":  {nil, nil},
		"cx:r7":  {ms(1300), ms(6500)},
		"cx:r8":  {nil, nil},
		"cx:r9":  {nil, nil},
		"cx:r10": {nil, nil},
		"cx:r11": {nil, nil},
		"cx:r12": {nil, nil},
	}
	if !reflect.DeepEqual(got, want) {
		for id, w := range want {
			if g := got[id]; !reflect.DeepEqual(g, w) {
				t.Errorf("%s: got (ttft=%v, think=%v), want (ttft=%v, think=%v)", id, fmtI64(g.ttft), fmtI64(g.thinking), fmtI64(w.ttft), fmtI64(w.thinking))
			}
		}
	}
}

func fmtI64(p *int64) string {
	if p == nil {
		return "nil"
	}
	return fmt.Sprintf("%d", *p)
}

func TestGenStretchToolCalls(t *testing.T) {
	const t0 = int64(1793527201000) // 2026-11-01T10:00:01.000Z
	tsISO := func(offMS int64) string {
		sec := (t0 + offMS) / 1000
		ms := (t0 + offMS) % 1000
		return fmt.Sprintf("2026-11-01T10:%02d:%02d.%03dZ", (sec-1793527200)/60, (sec-1793527200)%60, ms)
	}
	toolCall := func(ord int, typ, callID string, offMS int64, ctOffMS *int64) string {
		meta := ""
		if ctOffMS != nil {
			meta = fmt.Sprintf(`,"internal_chat_message_metadata_passthrough":{"create_time":%.3f}`, float64(t0+*ctOffMS)/1000.0)
		}
		field := "input"
		if typ == "function_call" {
			field = "arguments"
		}
		return fmt.Sprintf(`{"timestamp":"%s","ordinal":%d,"type":"response_item","payload":{"type":"%s","call_id":"%s","name":"exec","%s":"ls"%s}}`,
			tsISO(offMS), ord, typ, callID, field, meta)
	}
	toolOut := func(ord int, callID string, offMS int64) string {
		return fmt.Sprintf(`{"timestamp":"%s","ordinal":%d,"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"%s","output":"ok"}}`,
			tsISO(offMS), ord, callID)
	}
	agentItem := func(ord int, start, end, tokens int64) string {
		return fmt.Sprintf(`{"timestamp":"%s","ordinal":%d,"type":"event_msg","payload":{"type":"item_completed","thread_id":"sess-1","turn_id":"t1",`+
			`"item":{"type":"AgentMessage","id":"am-%d","content":[]},"started_at_ms":%d,"completed_at_ms":%d,"content_token_count":%d}}`,
			tsISO(end), ord, ord, t0+start, t0+end, tokens)
	}
	usageRec := func(ord int, resp string, offMS, out, reas int64) string {
		return fmt.Sprintf(`{"timestamp":"%s","ordinal":%d,"type":"token_usage_record","payload":{"turn_id":"t1","response_id":"%s",`+
			`"usage":{"input_tokens":100,"output_tokens":%d,"reasoning_output_tokens":%d}}}`,
			tsISO(offMS), ord, resp, out, reas)
	}
	ms := func(v int64) *int64 { return &v }

	// lCtx has timestamp 10:00:01.500Z (offMS = 500).
	data := joinLines(lMeta, lStart, lCtx,
		// r1: reas==0 custom_tool_call only, out=200 -> (199, 2500).
		toolCall(10, "custom_tool_call", "c1", 4500, ms(2000)),
		usageRec(11, "r1", 4600, 200, 0),
		toolOut(12, "c1", 5000),
		// r2: reas==0 function_call only at minimum 50 tokens -> (49, 800).
		toolCall(13, "function_call", "c2", 7000, ms(6200)),
		usageRec(14, "r2", 7100, 50, 0),
		toolOut(15, "c2", 7500),
		// r3: reas==0 tool call below 50 tokens -> nil.
		toolCall(16, "custom_tool_call", "c3", 9500, ms(8800)),
		usageRec(17, "r3", 9600, 49, 0),
		toolOut(18, "c3", 10000),
		// r4: reas==0 short commentary AgentMessage (30 < 50) + tool call -> full visible stretch [11200, 14200] (3000ms), out=180 -> (179, 3000).
		agentItem(19, 11200, 11800, 30),
		toolCall(20, "custom_tool_call", "c4", 14200, ms(11900)),
		usageRec(21, "r4", 14300, 180, 0),
		toolOut(22, "c4", 15000),
		// r5: reas==0 long AgentMessage (100 >= 50) + tool call -> AgentMessage local stretch takes priority (99, 1500).
		agentItem(23, 16500, 18000, 100),
		toolCall(24, "custom_tool_call", "c5", 20000, ms(18100)),
		usageRec(25, "r5", 20100, 300, 0),
		toolOut(26, "c5", 21000),
		// r6: reas>0 tool call only -> nil (reasoning requests do not use tool-call fallback).
		toolCall(27, "custom_tool_call", "c6", 26000, ms(24000)),
		usageRec(28, "r6", 26100, 400, 200),
		toolOut(29, "c6", 27000),
		// r7: reas==0 skewed create_time before stepEnd (26900 < 27000) -> nil.
		toolCall(30, "custom_tool_call", "c7", 29000, ms(26900)),
		usageRec(31, "r7", 29100, 200, 0),
		// r8: reas==0 create_time >= line timestamp -> nil.
		toolCall(32, "custom_tool_call", "c8", 31000, ms(31000)),
		usageRec(33, "r8", 31100, 200, 0),
	)

	type stretch struct{ tokens, ms int64 }
	got := map[string]*stretch{}
	for _, r := range byType[model.Request](parseBytes(t, syntheticFn, data, 0).records) {
		if (r.GenTokens == nil) != (r.GenMS == nil) {
			t.Errorf("%s: mismatched gen fields %v / %v", r.ID, r.GenTokens, r.GenMS)
		}
		if r.GenTokens != nil && r.GenMS != nil {
			got[r.ID] = &stretch{*r.GenTokens, *r.GenMS}
		} else {
			got[r.ID] = nil
		}
	}
	want := map[string]*stretch{
		"cx:r1": {199, 2500},
		"cx:r2": {49, 800},
		"cx:r3": nil,
		"cx:r4": {179, 3000},
		"cx:r5": {99, 1500},
		"cx:r6": nil,
		"cx:r7": nil,
		"cx:r8": nil,
	}
	if !reflect.DeepEqual(got, want) {
		for id, w := range want {
			if g := got[id]; !reflect.DeepEqual(g, w) {
				t.Errorf("%s: got %+v, want %+v", id, g, w)
			}
		}
	}
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestFallbackWithoutRecords(t *testing.T) {
	data := joinLines(lMeta, lStart, lCtx, lNullInfo, lCount, lCount)
	p := parseBytes(t, syntheticFn, data, 0)
	reqs := byType[model.Request](p.records)
	// The duplicated ordinal is one request; info:null is none.
	if len(reqs) != 1 {
		t.Fatalf("got %d requests, want 1", len(reqs))
	}
	r := reqs[0]
	if r.ID != "cx:sess-1:12" || r.InputTokens != 6 || r.CacheReadTokens != 4 || r.OutputTokens != 3 || r.Model != "m-1" || r.TurnID != "cx:t1" {
		t.Errorf("request = %+v", r)
	}
}

func TestEmptyAndTruncatedOnly(t *testing.T) {
	for name, data := range map[string][]byte{"empty": nil, "truncated": []byte(lMeta)} {
		p := parseBytes(t, syntheticFn, data, 0)
		if len(p.records) != 0 || p.res.NextOffset != 0 {
			t.Errorf("%s: %d records, NextOffset %d", name, len(p.records), p.res.NextOffset)
		}
	}
}

// A model resolved from a turn_context that appears after the request must
// be re-emitted once that context line arrives.
func TestLateTurnContextReemits(t *testing.T) {
	prefix := joinLines(lMeta, lStart, lRec)
	data := joinLines(lMeta, lStart, lRec, lCtx)
	first := byType[model.Request](parseBytes(t, syntheticFn, prefix, 0).records)
	if len(first) != 1 || first[0].Model != "unknown" {
		t.Fatalf("prefix requests = %+v", first)
	}
	second := byType[model.Request](parseBytes(t, syntheticFn, data, int64(len(prefix))).records)
	if len(second) != 1 || second[0].Model != "m-1" || second[0].SrcOff != int64(len(prefix)) {
		t.Fatalf("re-emitted requests = %+v", second)
	}
}

func TestLongLines(t *testing.T) {
	big := strings.Repeat("x", 3<<20)
	long := `{"timestamp":"2026-11-01T10:00:02.000Z","ordinal":3,"type":"response_item","payload":{"type":"message","content":[{"type":"input_text","text":"` + big + `"}]}}`
	out := `{"timestamp":"2026-11-01T10:00:08.000Z","ordinal":11,"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"` + big + `"}}`
	data := joinLines(lMeta, lStart, lCtx, long, lCall, out)
	p := parseBytes(t, syntheticFn, data, 0)
	if p.res.NextOffset != int64(len(data)) {
		t.Errorf("NextOffset = %d, want %d", p.res.NextOffset, len(data))
	}
	tools := byType[model.ToolCall](p.records)
	if len(tools) != 1 || tools[0].ResultChars != len(big) {
		t.Errorf("tool calls = %+v", tools)
	}
}

func TestForkedSubagentUsesFirstMeta(t *testing.T) {
	sub := `{"timestamp":"2026-11-01T10:00:00.000Z","ordinal":0,"type":"session_meta","payload":{"id":"child","originator":"codex-tui","source":{"subagent":{"thread_spawn":{"parent_thread_id":"parent"}}}}}`
	parent := `{"timestamp":"2026-11-01T10:00:00.000Z","ordinal":1,"type":"session_meta","payload":{"id":"parent","originator":"codex-tui","source":"cli"}}`
	p := parseBytes(t, syntheticFn, joinLines(sub, parent, lStart, lRec), 0)
	s := byType[model.Session](p.records)[0]
	if s.ID != "codex:child" || s.ParentID != "codex:parent" {
		t.Errorf("session = %+v", s)
	}
	if r := byType[model.Request](p.records)[0]; r.Origin != model.OriginSubagent || r.SessionID != "codex:child" {
		t.Errorf("request = %+v", r)
	}
}

func TestMatchAndRoots(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	a := New()
	root := filepath.Join(home, "sessions")
	if got := a.Roots(); !reflect.DeepEqual(got, []string{root}) {
		t.Fatalf("Roots = %v", got)
	}
	cases := map[string]bool{
		filepath.Join(root, "2026", "11", "01", "rollout-2026-11-01T10-00-00-x.jsonl"):            true,
		filepath.Join(root, "2026", "11", "01", "other.jsonl"):                                    false,
		filepath.Join(root, "2026", "11", "rollout-2026-11-01T10-00-00-x.jsonl"):                  false,
		filepath.Join(root, "2026", "1", "01", "rollout-x.jsonl"):                                 false,
		filepath.Join(home, "elsewhere", "2026", "11", "01", "rollout-2026-11-01T10-00-00.jsonl"): false,
		filepath.Join(root, "2026", "11", "01", "rollout-x.json"):                                 false,
	}
	for path, want := range cases {
		if got := a.Match(path); got != want {
			t.Errorf("Match(%s) = %v, want %v", path, got, want)
		}
	}
	if a.Name() != model.AgentCodex || a.Version() != 11 {
		t.Errorf("Name/Version = %s/%d", a.Name(), a.Version())
	}
}
