package api

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/710leo/tokendot/internal/changes"
	"github.com/710leo/tokendot/internal/detect"
	"github.com/710leo/tokendot/internal/evals"
	"github.com/710leo/tokendot/internal/store"
)

type fakeChanges struct {
	got  changes.Query
	list changes.List
}

func (f *fakeChanges) List(_ context.Context, q changes.Query) (changes.List, error) {
	f.got = q
	return f.list, nil
}

func queryServer(t *testing.T) (http.Handler, *fakeStore, *fakeFindings, *fakeChanges) {
	t.Helper()
	st, ff, ch := newFakeStore(), &fakeFindings{}, &fakeChanges{}
	st.projects = []store.Project{{ID: 3, Name: "Shop", Root: "/w/shop"}, {ID: 4, Name: "site", Root: "/w/site"}, {ID: 5, Name: "site", Root: "/old/site"}}
	d := testDeps(st)
	d.Findings, d.Changes = ff, ch
	return New(d), st, ff, ch
}

func TestUsageBy(t *testing.T) {
	h, st, _, _ := queryServer(t)
	now := fixedNow.UnixMilli()
	const day = 24 * 60 * 60 * 1000
	for target, want := range map[string]store.UsageQuery{
		"/api/v1/usage/by": {Filter: store.Filter{From: now - 30*day, To: now + 1}, By: []string{"project", "model"}},
		"/api/v1/usage/by?days=7&project=shop&by=agent,%20effort&bucket=week&tz=Asia/Shanghai&limit=5": {
			Filter: store.Filter{From: now - 7*day, To: now + 1, ProjectID: 3}, By: []string{"agent", "effort"}, Bucket: "week", TZ: "Asia/Shanghai", Limit: 5},
		"/api/v1/usage/by?from=5&to=9&project=/old/site&agent=codex&model=gpt&origin=human": {
			Filter: store.Filter{From: 5, To: 9, ProjectID: 5, Agent: "codex", Model: "gpt", Origin: "human"}, By: []string{"project", "model"}},
		"/api/v1/usage/by?project=4&days=1": {Filter: store.Filter{From: now - day, To: now + 1, ProjectID: 4}, By: []string{"project", "model"}},
	} {
		if w := get(h, target); w.Code != http.StatusOK || !reflect.DeepEqual(st.gotUsage, want) {
			t.Errorf("%s: %d %+v, want %+v", target, w.Code, st.gotUsage, want)
		}
	}
	for query, word := range map[string]string{
		"days=0": "days", "days=x": "days", "days=9999": "days", "limit=-1": "limit", "limit=5000": "limit", "bucket=year": "bucket", "tz=Mars": "tz",
		"from=9&to=5": "from", "project=nope": "nope", "project=SITE": "5 (/old/site)", "agent=cat": "agent",
	} {
		wantError(t, get(h, "/api/v1/usage/by?"+query), http.StatusBadRequest, codeBadRequest, word)
	}
}

func TestScanAndAdopt(t *testing.T) {
	h, _, ff, _ := queryServer(t)
	ff.scan = detect.Scan{Sessions: 2, Signals: []detect.Signal{{ID: detect.CacheRebuild}}}
	w := get(h, "/api/v1/findings/scan?from=5&to=9&project=shop&agent=codex&tz=UTC")
	want := detect.ScanQuery{Query: detect.Query{Now: fixedNow.UnixMilli(), TZ: "UTC"}, From: 5, To: 9, Agent: "codex", ProjectID: 3}
	if w.Code != http.StatusOK || ff.gotScan != want {
		t.Errorf("%d, query %+v", w.Code, ff.gotScan)
	}
	if body := w.Body.String(); strings.Contains(body, "null,\"evidence\"") || !strings.Contains(body, `"evidence":[]`) || !strings.Contains(body, `"clear":[]`) {
		t.Errorf("empty lists must be lists: %s", body)
	}

	ff.result = detect.Result{Findings: []detect.Finding{{ID: detect.LongSessions}, {ID: detect.CacheRebuild, State: detect.StateAdopted, AdoptedAt: 7}}}
	w = serve(h, request(http.MethodPost, "/api/v1/findings/cache_rebuild/adopt?tz=UTC", nil))
	if got := decode[detect.Finding](t, w); w.Code != http.StatusOK || got.ID != detect.CacheRebuild || got.AdoptedAt != 7 || ff.gotID != detect.CacheRebuild {
		t.Errorf("adopt: %d %+v", w.Code, got)
	}
	ff.err = fmt.Errorf("%w: already ignored", detect.ErrDecided)
	wantError(t, serve(h, request(http.MethodPost, "/api/v1/findings/cache_rebuild/adopt", nil)), http.StatusConflict, codeDecided, "ignored")

	none := New(testDeps(newFakeStore()))
	for _, path := range []string{"/api/v1/findings/scan", "/api/v1/changes"} {
		wantError(t, get(none, path), http.StatusNotImplemented, codeNotImplemented)
	}
}

func TestChangesAndCompare(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st, ch := newFakeStore(), &fakeChanges{}
	st.projects = []store.Project{{ID: 3, Name: "shop", Root: "/w/shop"}}
	d := testDeps(st)
	d.Changes = ch
	d.Evals = evals.New(ctx, evals.Options{Store: db, DataDir: dir, Now: d.Now, Logger: d.Logger})
	h := New(d)
	ch.list = changes.List{From: 1, To: 2, Items: []changes.Change{{At: 1, Kind: "model", To: "m"}, {At: 1, Kind: "instructions", ProjectID: 3, Project: "shop"}}}

	if w := get(h, "/api/v1/changes?from=5&to=9&project=shop"); w.Code != http.StatusOK || ch.got != (changes.Query{From: 5, To: 9, Project: 3}) || len(decode[changes.List](t, w).Items) != 2 {
		t.Errorf("changes: %d %+v", w.Code, ch.got)
	}

	at := fixedNow.Add(-48 * time.Hour).UnixMilli()
	target := fmt.Sprintf("/api/v1/evals/compare?at=%d&days=7", at)
	// Over all projects, what changed in a single one is only counted.
	c := decode[comparison](t, get(h, target))
	if c.At != at || c.From != at-7*24*3600*1000 || c.To != fixedNow.UnixMilli()+1 || c.Enough || len(c.Metrics) != 3 || len(c.Changes) != 1 || c.ProjectChanges != 1 {
		t.Errorf("compare = %+v", c)
	}
	if ch.got.From != c.From || ch.got.To != c.To {
		t.Errorf("changes of another period: %+v", ch.got)
	}
	if c = decode[comparison](t, get(h, target+"&project=shop")); len(c.Changes) != 2 || c.ProjectChanges != 0 {
		t.Errorf("of one project: %+v", c)
	}
	wantError(t, get(h, "/api/v1/evals/compare"), http.StatusBadRequest, codeBadRequest, "at")
	wantError(t, get(h, fmt.Sprintf("/api/v1/evals/compare?at=%d", fixedNow.Add(time.Hour).UnixMilli())), http.StatusBadRequest, codeBadRequest, "past")
	wantError(t, get(h, "/api/v1/evals/sessions?sort=color"), http.StatusBadRequest, codeBadRequest, "color")
	wantError(t, get(h, "/api/v1/evals/sessions/x?text=all"), http.StatusBadRequest, codeBadRequest, "text")
	wantError(t, get(h, "/api/v1/evals/history?size=huge"), http.StatusBadRequest, codeBadRequest, "size")
}
