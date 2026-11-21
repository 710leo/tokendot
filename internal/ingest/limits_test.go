package ingest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/store"
)

// fakeLimits is a limit file whose content is "name,percent" or "BAD".
type fakeLimits struct {
	mu    sync.Mutex
	path  string
	reads int
}

func (f *fakeLimits) file() *LimitFile {
	return &LimitFile{
		Path: func(context.Context) string {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.path
		},
		Read: func(path string) ([]model.RateLimit, int64, error) {
			f.mu.Lock()
			f.reads++
			f.mu.Unlock()
			b, err := os.ReadFile(path)
			if err != nil {
				return nil, 0, err
			}
			line := strings.TrimSpace(string(b))
			if line == "" {
				return nil, 0, nil
			}
			name, pct, ok := strings.Cut(line, ",")
			if !ok {
				return nil, 0, errors.New("not a snapshot")
			}
			n, _ := strconv.ParseFloat(pct, 64)
			return []model.RateLimit{{Agent: "fake", Name: name, UsedPercent: n}}, 0, nil
		},
	}
}

func (f *fakeLimits) readCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

// limitBatches returns the percentages stored by limit batches, in order.
func (s *fakeStore) limitBatches() []float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []float64
	for _, b := range s.batches {
		for _, l := range b.RateLimits {
			out = append(out, l.UsedPercent)
		}
	}
	return out
}

func TestLimitFile(t *testing.T) {
	e := newEnv(t)
	fl := &fakeLimits{}
	s := e.service(func(o *Options) { o.LimitFile = fl.file() })
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(e.root, "limits.txt"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	check := func(what string, want ...float64) {
		t.Helper()
		got := e.store.limitBatches()
		if len(got) != len(want) {
			t.Fatalf("%s: stored %v, want %v", what, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s: stored %v, want %v", what, got, want)
			}
		}
	}

	// No path set, then a path with no file: nothing is read.
	syncOnce(t, s)
	fl.path = filepath.Join(e.root, "limits.txt")
	syncOnce(t, s)
	if fl.readCount() != 0 {
		t.Fatalf("read %d times without a file", fl.readCount())
	}

	write("five_hour,42")
	syncOnce(t, s)
	check("first snapshot", 42)

	// Unchanged file: not read again.
	syncOnce(t, s)
	if fl.readCount() != 1 {
		t.Errorf("unchanged file read %d times", fl.readCount())
	}

	// Caught mid-write: nothing stored, and tried again on the next poll.
	write("BAD")
	syncOnce(t, s)
	syncOnce(t, s)
	check("broken file", 42)
	if fl.readCount() != 3 {
		t.Errorf("broken file read %d times, want a retry on each poll", fl.readCount())
	}

	write("five_hour,57.5")
	syncOnce(t, s)
	check("fixed file", 42, 57.5)

	// A snapshot without limits stores nothing.
	write("   ")
	syncOnce(t, s)
	check("empty snapshot", 42, 57.5)

	// A failed store write is retried even though the file did not change.
	write("five_hour,60")
	e.store.setFailApply(func(b store.Batch) error { return errors.New("disk full") })
	syncOnce(t, s)
	e.store.setFailApply(nil)
	syncOnce(t, s)
	check("after a failed write", 42, 57.5, 60)
}

func TestLimitFileWhileRunning(t *testing.T) {
	e := newEnv(t)
	path := filepath.Join(e.root, "limits.txt")
	fl := &fakeLimits{path: path}
	s := e.service(func(o *Options) {
		o.LimitFile = fl.file()
		o.LimitPoll = 10 * time.Millisecond
		o.RescanEvery = time.Hour
	})
	events, cancel := s.Subscribe()
	defer cancel()
	startRun(t, s)
	eventually(t, "backfill to finish", func() bool { return s.Progress().State == StateIdle })

	if err := os.WriteFile(path, []byte("seven_day,12"), 0o644); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the snapshot to be stored", func() bool { return len(e.store.limitBatches()) == 1 })
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.Kind == EventChanged {
				return
			}
		case <-deadline:
			t.Fatal("no changed event after the snapshot was stored")
		}
	}
}
