package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/710leo/tokendot/internal/adapter/kimicode"
)

// Done is called when the follower enters the select on the shared read.
type quotaWaitContext struct {
	context.Context
	waiting chan struct{}
}

func (c quotaWaitContext) Done() <-chan struct{} {
	close(c.waiting)
	return c.Context.Done()
}

func TestAgyRefreshSharesPendingRead(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	failed := errors.New("agy quota temporarily unavailable")
	s := server{Deps: Deps{RefreshAgyLimits: func(context.Context) error {
		if calls.Add(1) == 1 {
			close(started)
			<-release
			return failed
		}
		return nil
	}}}
	first := make(chan error, 1)
	go func() { first <- s.readAgyLimits(t.Context()) }()
	<-started

	waiting := make(chan struct{})
	second := make(chan error, 1)
	go func() { second <- s.readAgyLimits(quotaWaitContext{Context: t.Context(), waiting: waiting}) }()
	select {
	case <-waiting:
	case err := <-second:
		t.Fatalf("overlapping refresh returned before the shared read: %v", err)
	}
	close(release)
	if a, b := <-first, <-second; a != failed || b != failed || calls.Load() != 1 {
		t.Fatalf("overlapping calls: leader %v, follower %v, CLI calls %d", a, b, calls.Load())
	}
	if err := s.readAgyLimits(t.Context()); err != nil || calls.Load() != 2 {
		t.Fatalf("next opening did not start a new read: err %v, CLI calls %d", err, calls.Load())
	}
}

func TestKimiRefreshSharesPendingRead(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	s := server{Deps: Deps{RefreshKimiLimits: func(context.Context) error {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return nil
	}}}
	first := make(chan error, 1)
	go func() { first <- s.readKimiLimits(t.Context()) }()
	<-started

	waiting := make(chan struct{})
	second := make(chan error, 1)
	go func() { second <- s.readKimiLimits(quotaWaitContext{Context: t.Context(), waiting: waiting}) }()
	select {
	case <-waiting:
	case err := <-second:
		t.Fatalf("overlapping refresh returned before the shared read: %v", err)
	}
	close(release)
	if a, b := <-first, <-second; a != nil || b != nil || calls.Load() != 1 {
		t.Fatalf("overlapping calls: leader %v, follower %v, calls %d", a, b, calls.Load())
	}
}

// The query reads Kimi Code's login token, so it stays off until the setting
// is "true"; the tray's refresh on every open must not reach it before then.
func TestKimiRefreshRunsOnlyWhenTurnedOn(t *testing.T) {
	deps := testDeps(newFakeStore())
	var calls atomic.Int32
	deps.RefreshKimiLimits = func(context.Context) error {
		calls.Add(1)
		return nil
	}
	h := New(deps)
	const path = "/api/v1/limits/kimi-code/refresh"
	wantError(t, post(h, path, ""), http.StatusConflict, codeNotEnabled, "Settings")
	for _, v := range []string{"true", "false"} {
		if w := serve(h, request(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"kimi_quota_query":"`+v+`"}`))); w.Code != http.StatusOK {
			t.Fatalf("saving %s: %d %s", v, w.Code, w.Body)
		}
		w := post(h, path, "")
		if v == "true" && w.Code != http.StatusOK {
			t.Fatalf("turned on: %d %s", w.Code, w.Body)
		}
		if v == "false" {
			wantError(t, w, http.StatusConflict, codeNotEnabled)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("queries = %d, want 1 (only while turned on)", calls.Load())
	}
	wantError(t, serve(h, request(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"kimi_quota_query":"yes"}`))), http.StatusBadRequest, codeBadRequest, "kimi_quota_query")
}

func TestKimiQuotaSource(t *testing.T) {
	deps := testDeps(newFakeStore())
	h := New(deps)
	const path = "/api/v1/limits/kimi-code/source"
	wantError(t, get(h, path), http.StatusNotImplemented, codeNotImplemented)

	want := kimicode.QuotaSource{Credentials: "/k/credentials/kimi-code.json", Config: "/k/config.toml", URL: "https://kimi.example/coding/v1/usages", Snapshot: "/k/statusline-quota.json"}
	deps.KimiQuotaSource = func() kimicode.QuotaSource { return want }
	if got := decode[kimicode.QuotaSource](t, get(New(deps), path)); got != want {
		t.Fatalf("source = %+v, want %+v", got, want)
	}
}
