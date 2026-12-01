package kimicode

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

// TestReal parses the user's real Kimi Code sessions when TOKENDOT_REAL=1.
// Only aggregate counts are logged, never paths or conversation text.
func TestReal(t *testing.T) {
	if os.Getenv("TOKENDOT_REAL") == "" {
		t.Skip("set TOKENDOT_REAL=1 to run against real Kimi Code sessions")
	}
	a := New()
	var files, sessions, turns, reqs, errs, tools, events, ttftTimed, genTimed int
	unknown := map[string]int{}
	for _, root := range a.Roots() {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() && a.SkipDir(path) {
				return filepath.SkipDir
			}
			if d.IsDir() || !a.Match(path) {
				return nil
			}
			f, err := os.Open(path)
			if err != nil {
				t.Errorf("open: %v", err)
				return nil
			}
			defer f.Close()
			files++
			res, err := a.Parse(context.Background(), model.SourceFile{Path: path, Agent: model.AgentKimiCode}, f, 0, func(r model.Record) {
				switch v := r.(type) {
				case model.Session:
					sessions++
				case model.Turn:
					turns++
				case model.Request:
					reqs++
					if v.ErrorType != "" {
						errs++
					}
					if v.TTFTMS != nil {
						ttftTimed++
					}
					if v.GenTokens != nil && v.GenMS != nil {
						genTimed++
					}
				case model.ToolCall:
					tools++
				case model.SessionEvent:
					events++
				}
			})
			if err != nil {
				t.Errorf("parse: %v", err)
			}
			for k, n := range res.UnknownTypes {
				unknown[k] += n
			}
			return nil
		})
	}
	t.Logf("files=%d sessions=%d turns=%d reqs=%d errs=%d tools=%d events=%d ttft=%d gen=%d unknown=%v",
		files, sessions, turns, reqs, errs, tools, events, ttftTimed, genTimed, unknown)
	if len(unknown) > 0 {
		t.Errorf("unexpected unknown record types: %v", unknown)
	}
}
