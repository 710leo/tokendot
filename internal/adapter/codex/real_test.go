package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

// TestRealData parses every Codex session on this machine and logs totals.
// It reads the user's real sessions, so it runs only with TOKENDOT_REAL=1 and
// logs aggregate numbers only.
func TestRealData(t *testing.T) {
	if os.Getenv("TOKENDOT_REAL") != "1" {
		t.Skip("set TOKENDOT_REAL=1 to parse ~/.codex/sessions")
	}
	a := New()
	var files []string
	for _, root := range a.Roots() {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && a.Match(path) {
				files = append(files, path)
			}
			return nil
		})
	}
	if len(files) == 0 {
		t.Skip("no Codex sessions found")
	}

	var (
		requests     int
		turnsTotal   int
		prompted     int
		humanTurns   int
		humanFlags   = map[string]int{}
		execCalls    int
		verifyCalls  int
		titled       int
		tokensBy     = map[string]*tokens{}
		byOrigin     = map[model.Origin]int{}
		byClient     = map[string]int{}
		turnsBy      = map[string]int{}
		durations    []int64
		ttfts        []int64
		reqTTFTs     []int64
		reqThinkings []int64
		reqGenTPS    []int64
		toolOK       int
		toolFailed   int
		toolUnknown  int
		eventsBy     = map[string]int{}
		unknown      = map[string]int{}
		idFiles      = map[string]map[string]bool{} // record key -> files that emitted it
		largestSize  int64
		largestTime  time.Duration
		totalBytes   int64
		start        = time.Now()
		parseElapsed time.Duration
	)
	for _, path := range files {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		info, _ := f.Stat()
		var recs []model.Record
		t0 := time.Now()
		res, err := a.Parse(context.Background(), model.SourceFile{Path: path, Agent: model.AgentCodex}, f, 0,
			func(r model.Record) { recs = append(recs, r) })
		el := time.Since(t0)
		f.Close()
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		parseElapsed += el
		totalBytes += info.Size()
		if info.Size() > largestSize {
			largestSize, largestTime = info.Size(), el
		}
		for k, v := range res.UnknownTypes {
			unknown[k] += v
		}
		for _, r := range recs {
			k := key(r)
			if _, ok := r.(model.Session); !ok {
				if _, ok := r.(model.RateLimit); !ok {
					if idFiles[k] == nil {
						idFiles[k] = map[string]bool{}
					}
					idFiles[k][path] = true
				}
			}
			switch r := r.(type) {
			case model.Session:
				byClient[r.Client]++
				if r.Title != "" {
					titled++
				}
			case model.Request:
				requests++
				tk := tokensBy[r.Model]
				if tk == nil {
					tk = &tokens{}
					tokensBy[r.Model] = tk
				}
				tk.Input += r.InputTokens
				tk.Output += r.OutputTokens
				tk.CacheRead += r.CacheReadTokens
				tk.CacheWrite += r.CacheWriteTokens
				tk.Reasoning += r.ReasoningTokens
				if r.TTFTMS != nil {
					reqTTFTs = append(reqTTFTs, *r.TTFTMS)
				}
				if r.ThinkingMS != nil {
					reqThinkings = append(reqThinkings, *r.ThinkingMS)
				}
				if r.GenTokens != nil && r.GenMS != nil && *r.GenMS > 0 {
					reqGenTPS = append(reqGenTPS, *r.GenTokens*1000 / *r.GenMS)
				}
			case model.Turn:
				turnsBy[r.Ended]++
				turnsTotal++
				if r.PromptChars > 0 || r.PromptFlags != 0 {
					prompted++
				}
				if r.Origin == model.OriginHuman {
					humanTurns++
					for _, fl := range promptFlagNames {
						if r.PromptFlags&fl.bit != 0 {
							humanFlags[fl.name]++
						}
					}
				}
				if r.Ended != model.TurnOpen && r.DurationMS != nil {
					durations = append(durations, *r.DurationMS)
				}
				if r.TTFTMS != nil {
					ttfts = append(ttfts, *r.TTFTMS)
				}
			case model.ToolCall:
				if r.Kind == model.ToolExec {
					execCalls++
					if r.Verify {
						verifyCalls++
					}
				}
				switch {
				case r.OK == nil:
					toolUnknown++
				case *r.OK:
					toolOK++
				default:
					toolFailed++
				}
			case model.SessionEvent:
				eventsBy[r.Kind]++
			}
		}
		// Origin is per session; take it from any record that carries it.
		for _, r := range recs {
			if req, ok := r.(model.Request); ok {
				byOrigin[req.Origin]++
				break
			}
			if tc, ok := r.(model.Turn); ok {
				byOrigin[tc.Origin]++
				break
			}
		}
	}
	wall := time.Since(start)

	// The hand-written validator decides which lines count; check it against
	// encoding/json on every real line.
	lines, disagree := 0, 0
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range bytes.SplitAfter(data, []byte("\n")) {
			lines++
			if valid(line) != json.Valid(line) {
				disagree++
			}
		}
	}
	if disagree > 0 {
		t.Errorf("valid and json.Valid disagree on %d of %d lines", disagree, lines)
	}

	shared := map[string]int{}
	for k, fs := range idFiles {
		if len(fs) > 1 {
			typ, _, _ := strings.Cut(k, "/")
			shared[typ]++
		}
	}

	t.Logf("files: %d (%.1f MB), wall %v, parse %v", len(files), float64(totalBytes)/1e6, wall.Round(time.Millisecond), parseElapsed.Round(time.Millisecond))
	t.Logf("largest file: %.1f MB parsed in %v", float64(largestSize)/1e6, largestTime.Round(time.Millisecond))
	t.Logf("requests: %d, median ttft %s ms (%d), median thinking %s ms (%d), median gen %s tok/s (%d)",
		requests, median(reqTTFTs), len(reqTTFTs), median(reqThinkings), len(reqThinkings), median(reqGenTPS), len(reqGenTPS))
	for _, m := range sortedKeys(tokensBy) {
		tk := tokensBy[m]
		t.Logf("  %s: input %d, output %d, cache_read %d, cache_write %d, reasoning %d", m, tk.Input, tk.Output, tk.CacheRead, tk.CacheWrite, tk.Reasoning)
	}
	t.Logf("sessions by origin: %v", byOrigin)
	t.Logf("sessions by originator: %v", byClient)
	t.Logf("sessions with a title: %d of %d", titled, len(files))
	t.Logf("turns: %v, median duration %s ms (%d), median ttft %s ms (%d)", turnsBy, median(durations), len(durations), median(ttfts), len(ttfts))
	t.Logf("turns with a prompt: %d of %d; human turns %d, by flag %v", prompted, turnsTotal, humanTurns, humanFlags)
	t.Logf("exec tool calls: %d, verify %d", execCalls, verifyCalls)
	t.Logf("tool calls: ok %d, failed %d, unknown %d", toolOK, toolFailed, toolUnknown)
	t.Logf("events: %v", eventsBy)
	t.Logf("unknown types: %v", unknown)
	t.Logf("record IDs emitted by more than one file: %v", shared)
	t.Logf("validator checked against encoding/json on %d lines", lines)
}

var promptFlagNames = []struct {
	name string
	bit  int
}{
	{"path", model.PromptHasPath},
	{"url", model.PromptHasURL},
	{"image", model.PromptHasImage},
	{"error_text", model.PromptHasErrorText},
	{"command", model.PromptIsCommand},
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// median follows the store's rule: the mean of the middle two, truncated.
func median(v []int64) string {
	if len(v) == 0 {
		return "-"
	}
	s := append([]int64(nil), v...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	n := len(s)
	if n%2 == 1 {
		return itoa(s[n/2])
	}
	return itoa((s[n/2-1] + s[n/2]) / 2)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
