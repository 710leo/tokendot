package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/ingest"
	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/pricing"
	"github.com/710leo/tokendot/internal/store"
)

const testToken = "s3cret-token"

// fakeStore records the arguments of each query and returns canned results.
type fakeStore struct {
	mu sync.Mutex

	err error // returned by every query method when set

	gotFilter     store.Filter
	gotSeries     store.SeriesQuery
	gotSpans      store.SpanQuery
	gotSpanSeries store.SpanSeriesQuery
	gotTurn       string
	gotTable      store.TableQuery
	gotSessions   store.SessionQuery
	gotSessionID  string
	gotToday      store.TodayQuery
	gotReconcile  store.Filter
	gotErrors     store.ErrorQuery
	gotStats      store.StatsQuery
	gotUsage      store.UsageQuery

	usage      store.Usage
	summary    store.Summary
	series     store.Series
	spanStats  store.SpanStats
	turnSpans  []store.Span
	files      []store.SessionFile
	sources    map[string]store.SpanSource
	table      []store.TableRow
	page       store.SessionPage
	detail     store.SessionDetail
	todayRes   store.Today
	projects   []store.Project
	models     []string
	overview   store.Overview
	reconcile  []store.ReconcileRow
	errGroups  []store.ErrorGroup
	errList    store.ErrorList
	headsRes   store.HeadSummary
	cacheRes   store.CacheStats
	contextRes store.ContextStats
	uploadRes  store.UploadStats
	modelRows  []store.ModelEffortRow
	toolRows   []store.ToolRow
	turnsRes   store.TurnStats
	errorsRes  store.ErrorStats
	limitRes   store.LimitStats
	yieldRes   store.LimitYield

	panicOnProjects bool

	overrides map[string]store.PriceOverride
	settings  map[string]string

	reprices      int
	repriceActive int
	repriceMax    int
	// repriceGate, when set, makes Reprice signal on repriceStarted and wait
	// for a value before returning.
	repriceGate    chan struct{}
	repriceStarted chan struct{}
}

func newFakeStore() *fakeStore {
	return &fakeStore{overrides: map[string]store.PriceOverride{}, settings: map[string]string{}}
}

func (f *fakeStore) File(context.Context, string) (store.FileState, bool, error) {
	return store.FileState{}, false, nil
}
func (f *fakeStore) Files(context.Context) ([]store.FileState, error) { return nil, nil }
func (f *fakeStore) Apply(context.Context, store.Batch) error         { return nil }
func (f *fakeStore) ResetFile(context.Context, string) error          { return nil }
func (f *fakeStore) RenameFile(context.Context, string, string) error { return nil }
func (f *fakeStore) MarkMissing(context.Context, string, int64) error {
	return nil
}
func (f *fakeStore) SetPricer(store.Pricer)               {}
func (f *fakeStore) RebuildRollups(context.Context) error { return nil }
func (f *fakeStore) Prune(context.Context, int64) error   { return nil }
func (f *fakeStore) FindingStates(context.Context) ([]store.FindingState, error) {
	return nil, nil
}
func (f *fakeStore) SetFindingState(context.Context, store.FindingState) error { return nil }
func (f *fakeStore) Reader() *sql.DB                                           { return nil }
func (f *fakeStore) Review(context.Context, string) (store.ReviewRow, bool, error) {
	return store.ReviewRow{}, false, nil
}
func (f *fakeStore) SaveReview(context.Context, store.ReviewRow) error   { return nil }
func (f *fakeStore) Reports(context.Context) ([]store.ReportMeta, error) { return nil, nil }
func (f *fakeStore) SaveReport(context.Context, store.ReportRow) error   { return nil }
func (f *fakeStore) InsightCounts(context.Context) (int, int, error)     { return 0, 0, nil }
func (f *fakeStore) DeleteInsightData(context.Context) error             { return nil }
func (f *fakeStore) PruneInsight(context.Context, int64, int64) error    { return nil }
func (f *fakeStore) Report(context.Context, string) (store.ReportRow, bool, error) {
	return store.ReportRow{}, false, nil
}
func (f *fakeStore) RecordRequests(context.Context, model.Session, []model.Request) error {
	return nil
}
func (f *fakeStore) Close() error                             { return nil }
func (f *fakeStore) lock() func()                             { f.mu.Lock(); return f.mu.Unlock }
func (f *fakeStore) Models(context.Context) ([]string, error) { return f.models, f.err }

func (f *fakeStore) Summary(_ context.Context, q store.Filter) (store.Summary, error) {
	defer f.lock()()
	f.gotFilter = q
	return f.summary, f.err
}

func (f *fakeStore) Usage(_ context.Context, q store.UsageQuery) (store.Usage, error) {
	defer f.lock()()
	f.gotUsage = q
	return f.usage, f.err
}

func (f *fakeStore) Series(_ context.Context, q store.SeriesQuery) (store.Series, error) {
	defer f.lock()()
	f.gotSeries = q
	return f.series, f.err
}

func (f *fakeStore) Table(_ context.Context, q store.TableQuery) ([]store.TableRow, error) {
	defer f.lock()()
	f.gotTable = q
	return f.table, f.err
}

func (f *fakeStore) Spans(_ context.Context, q store.SpanQuery) (store.SpanStats, error) {
	defer f.lock()()
	f.gotSpans = q
	return f.spanStats, f.err
}

func (f *fakeStore) SpanSeries(_ context.Context, q store.SpanSeriesQuery) (store.Series, error) {
	defer f.lock()()
	f.gotSpanSeries = q
	return f.series, f.err
}

func (f *fakeStore) Heads(_ context.Context, q store.Filter) (store.HeadSummary, error) {
	defer f.lock()()
	f.gotFilter = q
	return f.headsRes, f.err
}

func (f *fakeStore) CacheStats(_ context.Context, q store.StatsQuery) (store.CacheStats, error) {
	defer f.lock()()
	f.gotStats = q
	return f.cacheRes, f.err
}

func (f *fakeStore) ContextStats(_ context.Context, q store.StatsQuery) (store.ContextStats, error) {
	defer f.lock()()
	f.gotStats = q
	return f.contextRes, f.err
}

func (f *fakeStore) UploadStats(_ context.Context, q store.StatsQuery) (store.UploadStats, error) {
	defer f.lock()()
	f.gotStats = q
	return f.uploadRes, f.err
}

func (f *fakeStore) ModelStats(_ context.Context, q store.Filter) ([]store.ModelEffortRow, error) {
	defer f.lock()()
	f.gotFilter = q
	return f.modelRows, f.err
}

func (f *fakeStore) ToolStats(_ context.Context, q store.Filter) ([]store.ToolRow, error) {
	defer f.lock()()
	f.gotFilter = q
	return f.toolRows, f.err
}

func (f *fakeStore) TurnStats(_ context.Context, q store.StatsQuery) (store.TurnStats, error) {
	defer f.lock()()
	f.gotStats = q
	return f.turnsRes, f.err
}

func (f *fakeStore) ErrorStats(_ context.Context, q store.StatsQuery) (store.ErrorStats, error) {
	defer f.lock()()
	f.gotStats = q
	return f.errorsRes, f.err
}

func (f *fakeStore) LimitStats(_ context.Context, q store.StatsQuery) (store.LimitStats, error) {
	defer f.lock()()
	f.gotStats = q
	return f.limitRes, f.err
}

func (f *fakeStore) LimitYield(_ context.Context, q store.Filter) (store.LimitYield, error) {
	defer f.lock()()
	f.gotFilter = q
	return f.yieldRes, f.err
}

func (f *fakeStore) TurnSpans(_ context.Context, turnID string) ([]store.Span, error) {
	defer f.lock()()
	f.gotTurn = turnID
	return f.turnSpans, f.err
}

func (f *fakeStore) SessionFiles(_ context.Context, id string) ([]store.SessionFile, error) {
	defer f.lock()()
	f.gotSessionID = id
	return f.files, f.err
}

func (f *fakeStore) SpanSource(_ context.Context, id string) (store.SpanSource, bool, error) {
	defer f.lock()()
	src, ok := f.sources[id]
	return src, ok, f.err
}

func (f *fakeStore) ErrorGroups(_ context.Context, fl store.Filter) ([]store.ErrorGroup, error) {
	defer f.lock()()
	f.gotFilter = fl
	return f.errGroups, f.err
}

func (f *fakeStore) ErrorSpans(_ context.Context, q store.ErrorQuery) (store.ErrorList, error) {
	defer f.lock()()
	f.gotErrors = q
	return f.errList, f.err
}

func (f *fakeStore) Sessions(_ context.Context, q store.SessionQuery) (store.SessionPage, error) {
	defer f.lock()()
	f.gotSessions = q
	return f.page, f.err
}

func (f *fakeStore) Session(_ context.Context, id string) (store.SessionDetail, error) {
	defer f.lock()()
	f.gotSessionID = id
	return f.detail, f.err
}

func (f *fakeStore) Today(_ context.Context, q store.TodayQuery) (store.Today, error) {
	defer f.lock()()
	f.gotToday = q
	return f.todayRes, f.err
}

func (f *fakeStore) Projects(context.Context) ([]store.Project, error) {
	if f.panicOnProjects {
		panic("boom")
	}
	return f.projects, f.err
}

func (f *fakeStore) Overview(context.Context) (store.Overview, error) { return f.overview, f.err }

func (f *fakeStore) Reconcile(_ context.Context, q store.Filter) ([]store.ReconcileRow, error) {
	defer f.lock()()
	f.gotReconcile = q
	return f.reconcile, f.err
}

func (f *fakeStore) PriceOverrides(context.Context) ([]store.PriceOverride, error) {
	defer f.lock()()
	var out []store.PriceOverride
	for _, o := range f.overrides {
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Model < out[j].Model })
	return out, nil
}

func (f *fakeStore) SetPriceOverride(_ context.Context, p store.PriceOverride) error {
	defer f.lock()()
	f.overrides[p.Model] = p
	return nil
}

func (f *fakeStore) DeletePriceOverride(_ context.Context, model string) error {
	defer f.lock()()
	if _, ok := f.overrides[model]; !ok {
		return errNotFound
	}
	delete(f.overrides, model)
	return nil
}

func (f *fakeStore) Reprice(ctx context.Context) error {
	f.mu.Lock()
	f.reprices++
	f.repriceActive++
	f.repriceMax = max(f.repriceMax, f.repriceActive)
	gate, started := f.repriceGate, f.repriceStarted
	f.mu.Unlock()
	if gate != nil {
		started <- struct{}{}
		<-gate
	}
	f.mu.Lock()
	f.repriceActive--
	f.mu.Unlock()
	return ctx.Err()
}

func (f *fakeStore) Setting(_ context.Context, key string) (string, bool, error) {
	defer f.lock()()
	v, ok := f.settings[key]
	return v, ok, nil
}

func (f *fakeStore) SetSetting(_ context.Context, key, value string) error {
	defer f.lock()()
	f.settings[key] = value
	return nil
}

// Stand-ins for store.ErrBadQuery and store.ErrNotFound.
var (
	errBadQuery = errors.New("bad query")
	errNotFound = errors.New("not found")
)

// useStoreErrors wires IsBadQuery and IsNotFound the way the caller will.
func useStoreErrors(t *testing.T) {
	t.Helper()
	oldBad, oldNF := IsBadQuery, IsNotFound
	IsBadQuery = func(err error) bool { return errors.Is(err, errBadQuery) }
	IsNotFound = func(err error) bool { return errors.Is(err, errNotFound) }
	t.Cleanup(func() { IsBadQuery, IsNotFound = oldBad, oldNF })
}

// fakeIngest hands out one subscription at a time.
type fakeIngest struct {
	mu           sync.Mutex
	progress     ingest.Progress
	ch           chan ingest.Event
	subscribed   chan struct{} // receives once per Subscribe
	unsubscribed chan struct{} // closed by the unsubscribe function
}

func newFakeIngest() *fakeIngest {
	return &fakeIngest{
		progress:     ingest.Progress{State: ingest.StateBackfill, FilesTotal: 10, FilesDone: 3},
		ch:           make(chan ingest.Event, 4),
		subscribed:   make(chan struct{}, 1),
		unsubscribed: make(chan struct{}),
	}
}

func (f *fakeIngest) Progress() ingest.Progress {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.progress
}

func (f *fakeIngest) Subscribe() (<-chan ingest.Event, func()) {
	f.subscribed <- struct{}{}
	var once sync.Once
	return f.ch, func() { once.Do(func() { close(f.unsubscribed) }) }
}

var fixedNow = time.UnixMilli(1_763_500_000_000)

func testDeps(st *fakeStore) Deps {
	return Deps{
		Store:   st,
		Prices:  &pricing.Table{},
		Version: "1.2.3",
		DBPath:  "/tmp/tokendot.db",
		Token:   testToken,
		Now:     func() time.Time { return fixedNow },
		Logger:  discardLogger(),
	}
}

// request builds an authenticated request addressed to the local server.
func request(method, target string, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, target, body)
	r.Host = "127.0.0.1:4567"
	r.Header.Set("Authorization", "Bearer "+testToken)
	return r
}

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func get(h http.Handler, target string) *httptest.ResponseRecorder {
	return serve(h, request(http.MethodGet, target, nil))
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	return v
}

// wantError checks status, error code and that the message mentions each of
// the given words.
func wantError(t *testing.T, w *httptest.ResponseRecorder, status int, code string, words ...string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d; body %s", w.Code, status, w.Body)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	b := decode[errorBody](t, w)
	if b.Error.Code != code {
		t.Errorf("code = %q, want %q", b.Error.Code, code)
	}
	for _, word := range words {
		if !strings.Contains(b.Error.Message, word) {
			t.Errorf("message %q does not mention %q", b.Error.Message, word)
		}
	}
}
