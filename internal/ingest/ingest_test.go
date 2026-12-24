package ingest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/pricing"
	"github.com/710leo/tokendot/internal/project"
	"github.com/710leo/tokendot/internal/store"
)

// ---------------------------------------------------------------- fakes

// fakeAdapter reads files ending in .log. Each complete line "id,value"
// yields one Request with value input tokens, plus the file's Session when
// any line is emitted. Ids starting with "u" use a model without a price. A
// line "FAIL" makes Parse return an error.
type fakeAdapter struct {
	root    string
	version atomic.Int64

	mu     sync.Mutex
	sinces map[string][]int64
}

func (a *fakeAdapter) Name() string           { return "fake" }
func (a *fakeAdapter) Version() int           { return int(a.version.Load()) }
func (a *fakeAdapter) Roots() []string        { return []string{a.root} }
func (a *fakeAdapter) Match(path string) bool { return strings.HasSuffix(path, ".log") }

func (a *fakeAdapter) Parse(ctx context.Context, f model.SourceFile, r io.Reader, since int64, emit func(model.Record)) (model.ParseResult, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return model.ParseResult{}, err
	}
	a.mu.Lock()
	a.sinces[f.Path] = append(a.sinces[f.Path], since)
	a.mu.Unlock()

	stem := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(f.Path), ".z"), ".log")
	sid := "fake:" + stem
	var off int64
	emitted := false
	unknown := map[string]int{}
	for {
		i := bytes.IndexByte(data[off:], '\n')
		if i < 0 {
			break
		}
		line, at := string(data[off:off+int64(i)]), off
		off += int64(i) + 1
		if line == "FAIL" {
			return model.ParseResult{}, errors.New("broken line")
		}
		id, val, ok := strings.Cut(line, ",")
		if !ok {
			unknown["noise"]++
			continue
		}
		if at < since {
			continue
		}
		if !emitted {
			emit(model.Session{ID: sid, Agent: "fake", Cwd: "/work/" + stem, FilePath: f.Path})
			emitted = true
		}
		n, _ := strconv.ParseInt(val, 10, 64)
		m := "fake-model"
		if strings.HasPrefix(id, "u") {
			m = "unpriced-model"
		}
		emit(model.Request{ID: sid + ":" + id, SessionID: sid, Agent: "fake", Model: m, InputTokens: n, SrcOff: at})
	}
	return model.ParseResult{NextOffset: off, UnknownTypes: unknown}, nil
}

func (a *fakeAdapter) sincesFor(path string) []int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.sinces[path])
}

// fakeStore keeps file states in memory and records the ingest-side calls.
// The embedded nil API panics if ingest calls anything else.
type fakeStore struct {
	store.API

	applyDelay time.Duration
	inFlight   atomic.Int32
	maxFlight  atomic.Int32

	mu        sync.Mutex
	files     map[string]store.FileState
	batches   []store.Batch
	resets    []string
	missing   []string
	renames   []string
	failApply func(store.Batch) error
}

func newFakeStore() *fakeStore {
	return &fakeStore{files: map[string]store.FileState{}}
}

func (s *fakeStore) File(_ context.Context, path string) (store.FileState, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.files[path]
	return st, ok, nil
}

func (s *fakeStore) Files(context.Context) ([]store.FileState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.FileState
	for _, st := range s.files {
		out = append(out, st)
	}
	return out, nil
}

func (s *fakeStore) Apply(_ context.Context, b store.Batch) error {
	n := s.inFlight.Add(1)
	defer s.inFlight.Add(-1)
	for {
		m := s.maxFlight.Load()
		if n <= m || s.maxFlight.CompareAndSwap(m, n) {
			break
		}
	}
	if s.applyDelay > 0 {
		time.Sleep(s.applyDelay)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failApply != nil {
		if err := s.failApply(b); err != nil {
			return err
		}
	}
	if b.File.Path != "" { // as in the store: a batch of limits has no file
		s.files[b.File.Path] = b.File
	}
	s.batches = append(s.batches, b)
	return nil
}

func (s *fakeStore) ResetFile(_ context.Context, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resets = append(s.resets, path)
	if st, ok := s.files[path]; ok {
		st.CommittedOff = 0
		s.files[path] = st
	}
	return nil
}

func (s *fakeStore) MarkMissing(_ context.Context, path string, at int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.missing = append(s.missing, path)
	st := s.files[path]
	st.MissingSince = at
	s.files[path] = st
	return nil
}

func (s *fakeStore) RenameFile(_ context.Context, from, to string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.renames = append(s.renames, from+" -> "+to)
	st := s.files[from]
	delete(s.files, from)
	st.Path, st.MissingSince = to, 0
	s.files[to] = st
	return nil
}

func (s *fakeStore) setFailApply(f func(store.Batch) error) {
	s.mu.Lock()
	s.failApply = f
	s.mu.Unlock()
}

// batchesFor returns the applied batches of one file.
func (s *fakeStore) batchesFor(path string) []store.Batch {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.Batch
	for _, b := range s.batches {
		if b.File.Path == path {
			out = append(out, b)
		}
	}
	return out
}

func (s *fakeStore) applyCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.batches)
}

func (s *fakeStore) state(path string) store.FileState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files[path]
}

func (s *fakeStore) calls() (resets, missing []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.resets), slices.Clone(s.missing)
}

// ---------------------------------------------------------------- helpers

type env struct {
	t     *testing.T
	root  string
	ad    *fakeAdapter
	store *fakeStore
}

func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	ad := &fakeAdapter{root: root, sinces: map[string][]int64{}}
	ad.version.Store(1)
	return &env{t: t, root: root, ad: ad, store: newFakeStore()}
}

func (e *env) service(opts ...func(*Options)) *Service {
	o := Options{
		Adapters: []model.Adapter{e.ad},
		Store:    e.store,
		Logger:   slog.New(slog.DiscardHandler),
	}
	for _, f := range opts {
		f(&o)
	}
	return New(o)
}

// write replaces the file at name (relative to the root) and returns its path.
func (e *env) write(name, content string) string {
	e.t.Helper()
	path := filepath.Join(e.root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return path
}

func (e *env) append(name, content string) {
	e.t.Helper()
	f, err := os.OpenFile(filepath.Join(e.root, name), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		e.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		e.t.Fatal(err)
	}
}

func syncOnce(t *testing.T, s *Service) {
	t.Helper()
	if err := s.SyncOnce(context.Background()); err != nil {
		t.Fatalf("SyncOnce: %v", err)
	}
}

// eventually polls cond until it holds or the deadline passes.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func requestIDs(b store.Batch) []string {
	var ids []string
	for _, r := range b.Requests {
		ids = append(ids, r.ID)
	}
	return ids
}

// hasRequest reports whether any applied batch of path carries request id.
func (e *env) hasRequest(path, id string) bool {
	for _, b := range e.store.batchesFor(path) {
		if slices.Contains(requestIDs(b), id) {
			return true
		}
	}
	return false
}

// startRun runs s in the background and returns a function that cancels it
// and fails the test unless Run returns nil promptly.
func startRun(t *testing.T, s *Service) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("Run returned %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("Run did not return after cancel")
			}
		})
	}
	t.Cleanup(stop)
	return stop
}

// ---------------------------------------------------------------- tests

func TestFirstPassThenNothing(t *testing.T) {
	e := newEnv(t)
	a := e.write("p1/a.log", "1,10\n2,20\n")
	b := e.write("p2/deep/b.log", "x,5\n")
	e.write("p1/ignored.txt", "1,1\n")
	s := e.service()

	syncOnce(t, s)
	if n := e.store.applyCount(); n != 2 {
		t.Fatalf("first pass: %d applies, want 2", n)
	}
	ba := e.store.batchesFor(a)
	if len(ba) != 1 || len(ba[0].Requests) != 2 || len(ba[0].Sessions) != 1 {
		t.Fatalf("a.log batches = %+v", ba)
	}
	if ba[0].Requests[0].CostUSD != nil {
		t.Errorf("cost set without a price table")
	}
	if ba[0].Projects != nil {
		t.Errorf("projects set without a resolver: %v", ba[0].Projects)
	}
	st := e.store.state(a)
	want := store.FileState{Path: a, Agent: "fake", SessionID: "fake:a", Size: 10, MtimeMS: st.MtimeMS, CommittedOff: 10, ParserVersion: 1, UnknownTypes: map[string]int{}}
	if fmt.Sprint(st) != fmt.Sprint(want) {
		t.Errorf("file state = %+v, want %+v", st, want)
	}
	info, _ := os.Stat(a)
	if st.MtimeMS != info.ModTime().UnixMilli() {
		t.Errorf("mtime = %d, want %d", st.MtimeMS, info.ModTime().UnixMilli())
	}
	if got := e.store.batchesFor(b); len(got) != 1 {
		t.Errorf("b.log applied %d times", len(got))
	}

	syncOnce(t, s)
	if n := e.store.applyCount(); n != 2 {
		t.Fatalf("second pass applied again: %d applies", n)
	}
}

func TestAppendStoresOnlyNewRecords(t *testing.T) {
	e := newEnv(t)
	a := e.write("a.log", "1,10\n2,20\n")
	s := e.service()
	syncOnce(t, s)

	e.append("a.log", "3,30\n")
	syncOnce(t, s)
	bs := e.store.batchesFor(a)
	if len(bs) != 2 {
		t.Fatalf("%d applies, want 2", len(bs))
	}
	if got := requestIDs(bs[1]); !slices.Equal(got, []string{"fake:a:3"}) {
		t.Errorf("second batch requests = %v", got)
	}
	if got := e.ad.sincesFor(a); !slices.Equal(got, []int64{0, 10}) {
		t.Errorf("since values = %v, want [0 10]", got)
	}
	if st := e.store.state(a); st.CommittedOff != 15 || st.Size != 15 || st.SessionID != "fake:a" {
		t.Errorf("file state = %+v", st)
	}
}

func TestPartialLastLine(t *testing.T) {
	e := newEnv(t)
	a := e.write("a.log", "1,10\n2,2")
	s := e.service()
	syncOnce(t, s)
	if st := e.store.state(a); st.CommittedOff != 5 || st.Size != 8 {
		t.Fatalf("file state = %+v, want offset 5 size 8", st)
	}
	if got := requestIDs(e.store.batchesFor(a)[0]); !slices.Equal(got, []string{"fake:a:1"}) {
		t.Fatalf("requests = %v", got)
	}

	e.append("a.log", "0\n")
	syncOnce(t, s)
	bs := e.store.batchesFor(a)
	if len(bs) != 2 || len(bs[1].Requests) != 1 || bs[1].Requests[0].ID != "fake:a:2" || bs[1].Requests[0].InputTokens != 20 {
		t.Fatalf("second batch = %+v", bs[len(bs)-1])
	}
	if st := e.store.state(a); st.CommittedOff != 10 {
		t.Errorf("offset = %d, want 10", st.CommittedOff)
	}
}

func TestResetOnVersionChangeAndShrink(t *testing.T) {
	e := newEnv(t)
	a := e.write("a.log", "1,10\n2,20\n")
	s := e.service()
	syncOnce(t, s)

	// A new parser version rereads the file even though it did not change.
	e.ad.version.Store(2)
	syncOnce(t, s)
	resets, _ := e.store.calls()
	if !slices.Equal(resets, []string{a}) {
		t.Fatalf("resets = %v", resets)
	}
	bs := e.store.batchesFor(a)
	if len(bs) != 2 || len(bs[1].Requests) != 2 || bs[1].File.ParserVersion != 2 {
		t.Fatalf("after version change: %+v", bs[len(bs)-1])
	}
	if got := e.ad.sincesFor(a); !slices.Equal(got, []int64{0, 0}) {
		t.Errorf("since values = %v", got)
	}

	// A file that shrank is reread from zero.
	e.write("a.log", "9,9\n")
	syncOnce(t, s)
	resets, _ = e.store.calls()
	if !slices.Equal(resets, []string{a, a}) {
		t.Fatalf("resets = %v", resets)
	}
	bs = e.store.batchesFor(a)
	if got := requestIDs(bs[len(bs)-1]); len(bs) != 3 || !slices.Equal(got, []string{"fake:a:9"}) {
		t.Fatalf("after shrink: %d batches, last requests %v", len(bs), got)
	}
	if got := e.ad.sincesFor(a); got[len(got)-1] != 0 {
		t.Errorf("since after shrink = %d", got[len(got)-1])
	}
	if st := e.store.state(a); st.CommittedOff != 4 || st.Size != 4 {
		t.Errorf("file state = %+v", st)
	}
}

func TestDeletedFileMarkedMissingOnce(t *testing.T) {
	e := newEnv(t)
	a := e.write("a.log", "1,10\n")
	b := e.write("b.log", "1,10\n")
	s := e.service()
	syncOnce(t, s)

	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		syncOnce(t, s)
	}
	_, missing := e.store.calls()
	if !slices.Equal(missing, []string{a}) {
		t.Fatalf("MarkMissing calls = %v, want [%s]", missing, a)
	}
	if e.store.state(a).MissingSince == 0 {
		t.Errorf("missing_since not set")
	}
	if len(e.store.batchesFor(b)) != 1 {
		t.Errorf("unrelated file reapplied")
	}

	// The file comes back: its row stops saying missing.
	e.write("a.log", "1,10\n")
	syncOnce(t, s)
	if st := e.store.state(a); st.MissingSince != 0 {
		t.Errorf("file came back but missing_since = %d", st.MissingSince)
	}
}

func TestFileErrors(t *testing.T) {
	e := newEnv(t)
	good := e.write("good.log", "1,1\n")
	bad := e.write("bad.log", "1,1\nFAIL\n")
	flaky := e.write("flaky.log", "1,1\n")
	e.store.setFailApply(func(b store.Batch) error {
		if b.File.Path == flaky && hasRecords(b) {
			return errors.New("disk full")
		}
		return nil
	})
	s := e.service()
	syncOnce(t, s)

	if len(e.store.batchesFor(good)) != 1 {
		t.Errorf("good file not stored")
	}
	if st := e.store.state(bad); !strings.Contains(st.LastError, "broken line") || st.CommittedOff != 0 || st.Size != 9 {
		t.Errorf("bad state = %+v", st)
	}
	if st := e.store.state(flaky); !strings.Contains(st.LastError, "disk full") || st.CommittedOff != 0 {
		t.Errorf("flaky state = %+v", st)
	}
	if n := s.Progress().FileErrors; n != 2 {
		t.Errorf("FileErrors = %d, want 2", n)
	}

	// Unchanged broken files are not retried on every pass.
	before := e.store.applyCount()
	syncOnce(t, s)
	if n := e.store.applyCount(); n != before {
		t.Errorf("unchanged failed files retried: %d applies, want %d", n, before)
	}
	if n := s.Progress().FileErrors; n != 2 {
		t.Errorf("FileErrors after idle pass = %d, want 2", n)
	}

	// Fix both.
	e.write("bad.log", "1,1\n2,2\n3,3\n")
	e.store.setFailApply(nil)
	e.append("flaky.log", "2,2\n")
	syncOnce(t, s)
	for _, p := range []string{bad, flaky} {
		st := e.store.state(p)
		if st.LastError != "" || st.CommittedOff != st.Size {
			t.Errorf("%s after fix: %+v", filepath.Base(p), st)
		}
	}
	if !e.hasRequest(flaky, "fake:flaky:1") || !e.hasRequest(flaky, "fake:flaky:2") {
		t.Errorf("flaky records not all stored after fix")
	}
	if got := e.ad.sincesFor(flaky); got[len(got)-1] != 0 {
		t.Errorf("flaky resumed at %d, want the previous offset 0", got[len(got)-1])
	}
	if n := s.Progress().FileErrors; n != 0 {
		t.Errorf("FileErrors after fix = %d", n)
	}
}

func TestCostsAndProjects(t *testing.T) {
	e := newEnv(t)
	a := e.write("a.log", "1,1000000\nu2,5\n")
	n := e.write("noproj.log", "1,1\n")
	prices := &pricing.Table{}
	prices.SetOverrides(map[string]pricing.Price{"fake-model": {Input: 2}})
	s := e.service(func(o *Options) {
		o.Prices = prices
		o.Resolve = func(cwd string) project.Info {
			if strings.HasSuffix(cwd, "noproj") {
				return project.Info{}
			}
			return project.Info{Root: cwd, Name: filepath.Base(cwd), Kind: project.KindDir}
		}
	})
	syncOnce(t, s)

	b := e.store.batchesFor(a)[0]
	if c := b.Requests[0].CostUSD; c == nil || math.Abs(*c-2) > 1e-9 {
		t.Errorf("priced cost = %v, want 2", c)
	}
	if c := b.Requests[1].CostUSD; c != nil {
		t.Errorf("unpriced cost = %v, want nil", *c)
	}
	want := map[string]store.ProjectInfo{"/work/a": {Root: "/work/a", Name: "a", Kind: "dir"}}
	if fmt.Sprint(b.Projects) != fmt.Sprint(want) {
		t.Errorf("projects = %v, want %v", b.Projects, want)
	}
	if p := e.store.batchesFor(n)[0].Projects; len(p) != 0 {
		t.Errorf("zero Info stored as a project: %v", p)
	}
}

func TestManyFilesWithWorkers(t *testing.T) {
	e := newEnv(t)
	const files = 200
	var paths []string
	for i := range files {
		paths = append(paths, e.write(fmt.Sprintf("d%d/f%d.log", i%7, i), fmt.Sprintf("%d,1\n", i)))
	}
	e.store.applyDelay = 50 * time.Microsecond
	s := e.service(func(o *Options) { o.Workers = 8 })
	syncOnce(t, s)

	for _, p := range paths {
		if n := len(e.store.batchesFor(p)); n != 1 {
			t.Fatalf("%s applied %d times", p, n)
		}
	}
	if n := e.store.applyCount(); n != files {
		t.Errorf("%d applies, want %d", n, files)
	}
	if m := e.store.maxFlight.Load(); m != 1 {
		t.Errorf("Apply ran %d at once", m)
	}
}

func TestRunBackfillAndWatch(t *testing.T) {
	e := newEnv(t)
	a := e.write("p/a.log", "1,1\n")
	e.write("p/b.log", "1,1\n")
	e.write("q/c.log", "1,1\n")
	s := e.service(func(o *Options) {
		o.Debounce = 20 * time.Millisecond
		o.RescanEvery = time.Hour // only the watcher can see changes
	})
	events, cancel := s.Subscribe()
	defer cancel()
	var (
		mu  sync.Mutex
		got []Event
	)
	collected := make(chan struct{})
	go func() {
		defer close(collected)
		for ev := range events {
			mu.Lock()
			got = append(got, ev)
			mu.Unlock()
		}
	}()

	stop := startRun(t, s)
	eventually(t, "backfill to finish", func() bool {
		p := s.Progress()
		return p.State == StateIdle && e.store.applyCount() == 3
	})
	if p := s.Progress(); p.FilesTotal != 3 || p.FilesDone != 3 || p.LastSyncAt == 0 {
		t.Errorf("progress after backfill = %+v", p)
	}

	// The watches go up right after the backfill turns idle, so keep
	// appending until one append is seen. Only the watcher can see it.
	appended := func() bool {
		for _, b := range e.store.batchesFor(a) {
			for _, id := range requestIDs(b) {
				if strings.HasPrefix(id, "fake:a:w") {
					return true
				}
			}
		}
		return false
	}
	for i := 0; !appended(); i++ {
		if i == 50 {
			t.Fatal("appended lines never seen by the watcher")
		}
		e.append("p/a.log", fmt.Sprintf("w%d,1\n", i))
		for j := 0; j < 20 && !appended(); j++ {
			time.Sleep(5 * time.Millisecond)
		}
	}

	n := e.write("r/new/n.log", "1,1\n")
	eventually(t, "file in a new directory", func() bool { return e.hasRequest(n, "fake:n:1") })

	stop()
	cancel()
	<-collected
	mu.Lock()
	defer mu.Unlock()
	var sawBackfill, sawIdle, sawChanged bool
	for _, ev := range got {
		switch {
		case ev.Kind == EventProgress && ev.Progress.State == StateBackfill:
			sawBackfill = true
		case ev.Kind == EventProgress && ev.Progress.State == StateIdle && ev.Progress.FilesDone == 3:
			sawIdle = true
		case ev.Kind == EventChanged:
			sawChanged = true
		}
	}
	if !sawBackfill || !sawIdle || !sawChanged {
		t.Errorf("events: backfill=%v idle=%v changed=%v (%+v)", sawBackfill, sawIdle, sawChanged, got)
	}
}

func TestRunPeriodicScanWithoutWatcher(t *testing.T) {
	e := newEnv(t)
	a := e.write("a.log", "1,1\n")
	s := e.service(func(o *Options) {
		o.Debounce = time.Millisecond
		o.RescanEvery = 30 * time.Millisecond
	})
	s.newWatcher = func() (*fsnotify.Watcher, error) { return nil, errors.New("no watcher here") }
	startRun(t, s)
	eventually(t, "backfill", func() bool { return e.store.applyCount() == 1 })

	e.append("a.log", "2,2\n")
	eventually(t, "append via periodic scan", func() bool { return e.hasRequest(a, "fake:a:2") })
	n := e.write("sub/n.log", "1,1\n")
	eventually(t, "new file via periodic scan", func() bool { return e.hasRequest(n, "fake:n:1") })
}

func TestRunRootCreatedLater(t *testing.T) {
	e := newEnv(t)
	e.ad.root = filepath.Join(e.root, "later")
	s := e.service(func(o *Options) {
		o.Debounce = time.Millisecond
		o.RescanEvery = 30 * time.Millisecond
	})
	startRun(t, s)
	eventually(t, "backfill", func() bool { return s.Progress().State == StateIdle })
	n := e.write("later/x/n.log", "1,1\n")
	eventually(t, "file under a root that appeared", func() bool { return e.hasRequest(n, "fake:n:1") })
}

func TestRunStopsCleanly(t *testing.T) {
	e := newEnv(t)
	for i := range 20 {
		e.write(fmt.Sprintf("d%d/f.log", i), "1,1\n")
	}
	s := e.service(func(o *Options) {
		o.Debounce = time.Millisecond
		o.RescanEvery = 10 * time.Millisecond
	})
	before := runtime.NumGoroutine()
	stop := startRun(t, s)
	eventually(t, "backfill", func() bool { return e.store.applyCount() == 20 })
	// Keep the loop busy with changes while it is cancelled.
	e.append("d0/f.log", "2,2\n")
	stop()
	eventually(t, "goroutines to exit", func() bool { return runtime.NumGoroutine() <= before })
}

func TestSubscribers(t *testing.T) {
	e := newEnv(t)
	e.write("a.log", "1,1\n")
	e.write("b.log", "1,1\n")
	s := e.service()

	// A subscriber that never reads must not hold anything up.
	_, cancelStuck := s.Subscribe()
	defer cancelStuck()
	s.mu.Lock()
	for range 10 * subBuffer {
		s.publishLocked(EventProgress)
	}
	s.mu.Unlock()

	events, cancel := s.Subscribe()
	syncOnce(t, s)
	// Two applies in a burst: one event now, the rest folded into one later.
	select {
	case ev := <-events:
		if ev.Kind != EventChanged || ev.Progress.LastSyncAt == 0 {
			t.Errorf("first event = %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no changed event")
	}
	select {
	case ev := <-events:
		if ev.Kind != EventChanged {
			t.Errorf("trailing event = %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no trailing changed event")
	}
	select {
	case ev := <-events:
		t.Errorf("unexpected third event %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}

	cancel()
	cancel() // idempotent
	e.append("a.log", "2,2\n")
	syncOnce(t, s)
	s.flushChanged()
	for ev := range events { // closed: drains without blocking
		t.Errorf("event after cancel: %+v", ev)
	}
}

// cursorAdapter reads files ending in .cdb as a database with a cursor: the
// file holds the latest cursor value, and each read emits one request.
type cursorAdapter struct {
	root    string
	version atomic.Int64

	mu      sync.Mutex
	cursors []int64
}

var _ model.CursorSnapshotAdapter = (*cursorAdapter)(nil)

func (a *cursorAdapter) Name() string                { return "cursor" }
func (a *cursorAdapter) Version() int                { return int(a.version.Load()) }
func (a *cursorAdapter) Roots() []string             { return []string{a.root} }
func (a *cursorAdapter) Match(path string) bool      { return strings.HasSuffix(path, ".cdb") }
func (a *cursorAdapter) CompanionSuffixes() []string { return nil }

func (a *cursorAdapter) ParseSnapshot(context.Context, model.SourceFile, func(model.Record)) (model.ParseResult, error) {
	return model.ParseResult{}, errors.New("ParseSnapshot called on a cursor adapter")
}

func (a *cursorAdapter) ParseSnapshotSince(_ context.Context, f model.SourceFile, cursor int64, emit func(model.Record)) (model.ParseResult, error) {
	a.mu.Lock()
	a.cursors = append(a.cursors, cursor)
	a.mu.Unlock()
	data, err := os.ReadFile(f.Path)
	if err != nil {
		return model.ParseResult{}, err
	}
	next, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return model.ParseResult{}, err
	}
	emit(model.Session{ID: "cursor:s", Agent: "cursor", FilePath: f.Path})
	emit(model.Request{ID: fmt.Sprintf("cursor:%d", next), SessionID: "cursor:s", Agent: "cursor", Model: "fake-model"})
	return model.ParseResult{NextOffset: next}, nil
}

func (a *cursorAdapter) seen() []int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.cursors)
}

func TestCursorSnapshotAdapter(t *testing.T) {
	e := newEnv(t)
	ad := &cursorAdapter{root: e.root}
	ad.version.Store(1)
	s := e.service(func(o *Options) { o.Adapters = []model.Adapter{ad} })
	db := e.write("all.cdb", "100\n")

	syncOnce(t, s)
	syncOnce(t, s) // unchanged: not read again
	if st := e.store.state(db); st.CommittedOff != 100 {
		t.Fatalf("cursor stored = %d", st.CommittedOff)
	}
	e.write("all.cdb", "2500\n") // sizes differ, in case mtimes do not
	syncOnce(t, s)
	if got := ad.seen(); !slices.Equal(got, []int64{0, 100}) {
		t.Fatalf("cursors passed = %v", got)
	}

	// A failed store keeps the cursor; the retry resumes from it.
	e.store.setFailApply(func(b store.Batch) error {
		if hasRecords(b) {
			return errors.New("disk full")
		}
		return nil
	})
	e.write("all.cdb", "30000\n")
	syncOnce(t, s)
	if st := e.store.state(db); st.CommittedOff != 2500 || st.LastError == "" {
		t.Fatalf("after a failed store: %+v", st)
	}
	e.store.setFailApply(nil)
	syncOnce(t, s)
	if got := ad.seen(); !slices.Equal(got, []int64{0, 100, 2500, 2500}) {
		t.Fatalf("cursors after the retry = %v", got)
	}

	// A new parser version reads everything again, without deleting what
	// is stored.
	ad.version.Store(2)
	syncOnce(t, s)
	if got := ad.seen(); got[len(got)-1] != 0 {
		t.Errorf("cursor after a version change = %d", got[len(got)-1])
	}
	if resets, _ := e.store.calls(); len(resets) != 0 {
		t.Errorf("snapshot reset: %v", resets)
	}

	// A file that comes back may be another one.
	if err := os.Remove(db); err != nil {
		t.Fatal(err)
	}
	syncOnce(t, s)
	e.write("all.cdb", "50\n")
	syncOnce(t, s)
	if got := ad.seen(); got[len(got)-1] != 0 {
		t.Errorf("cursor after the file came back = %d", got[len(got)-1])
	}
	if st := e.store.state(db); st.CommittedOff != 50 || st.MissingSince != 0 {
		t.Errorf("file state = %+v", st)
	}
}

// packedAdapter is a fakeAdapter whose agent may compress a log to .log.z.
type packedAdapter struct{ *fakeAdapter }

func (a packedAdapter) Match(path string) bool {
	return a.fakeAdapter.Match(strings.TrimSuffix(path, ".z"))
}

func (a packedAdapter) OtherName(path string) (string, bool) {
	if p, ok := strings.CutSuffix(path, ".z"); ok {
		return p, true
	}
	return path + ".z", false
}

// TestCompressedFile follows one log that its agent compresses and later
// unpacks again: it stays one file, and is never counted twice or as gone.
func TestCompressedFile(t *testing.T) {
	e := newEnv(t)
	plain := e.write("a.log", "1,10\n2,20\n")
	packed := plain + ".z"
	s := e.service(func(o *Options) { o.Adapters = []model.Adapter{packedAdapter{e.ad}} })
	syncOnce(t, s)

	// Both are there for a moment: the plain one counts.
	e.write("a.log.z", "1,10\n2,20\n")
	syncOnce(t, s)
	s.syncPath(context.Background(), packed)
	if got := len(e.store.batchesFor(packed)); got != 0 {
		t.Fatalf("the compressed copy was read next to the plain file: %d batches", got)
	}

	if err := os.Remove(plain); err != nil {
		t.Fatal(err)
	}
	syncOnce(t, s)
	bs := e.store.batchesFor(packed)
	if _, missing := e.store.calls(); len(bs) != 1 || len(missing) != 0 || !slices.Equal(e.store.renames, []string{plain + " -> " + packed}) {
		t.Fatalf("after compressing: %d batches, missing %v, renames %v", len(bs), missing, e.store.renames)
	}
	syncOnce(t, s)
	if got := len(e.store.batchesFor(packed)); got != 1 {
		t.Errorf("an unchanged compressed file was read again: %d batches", got)
	}

	// The user goes on with the session. The watcher sees it first.
	e.write("a.log", "1,10\n2,20\n3,30\n")
	s.syncPath(context.Background(), plain)
	if err := os.Remove(packed); err != nil {
		t.Fatal(err)
	}
	syncOnce(t, s)
	bs = e.store.batchesFor(plain)
	if last := bs[len(bs)-1]; len(e.store.renames) != 2 || !slices.Equal(requestIDs(last), []string{"fake:a:3"}) {
		t.Errorf("after unpacking: renames %v, last requests %v", e.store.renames, requestIDs(bs[len(bs)-1]))
	}
	if _, missing := e.store.calls(); len(missing) != 0 {
		t.Errorf("reported as gone: %v", missing)
	}
}

// TestUnreadableRereadKeepsData checks that a file which has to be read again
// but cannot be keeps what is stored of it.
func TestUnreadableRereadKeepsData(t *testing.T) {
	e := newEnv(t)
	a := e.write("a.log", "1,10\n")
	s := e.service()
	syncOnce(t, s)
	e.ad.version.Store(2)
	e.write("a.log", "1,10\nFAIL\n")
	syncOnce(t, s)
	if resets, _ := e.store.calls(); len(resets) != 0 {
		t.Errorf("the stored data was deleted: resets %v", resets)
	}
	if st := e.store.state(a); st.LastError == "" || st.CommittedOff != 0 {
		t.Errorf("file state = %+v", st)
	}
	e.write("a.log", "1,10\n2,2000\n")
	syncOnce(t, s)
	bs := e.store.batchesFor(a)
	if got := requestIDs(bs[len(bs)-1]); len(got) != 2 {
		t.Errorf("read again: %v, want both requests", got)
	}
}
