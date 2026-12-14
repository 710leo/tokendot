package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/update"
)

func TestUpdateEndpoint(t *testing.T) {
	const path = "/api/v1/update"
	deps := testDeps(newFakeStore())
	if got := decode[update.Status](t, get(New(deps), path)); got != update.Unknown("1.2.3") {
		t.Fatalf("without a checker: %+v", got)
	}

	calls := 0
	want := update.Status{State: update.StateAvailable, Current: "1.2.3", Latest: "1.2.4", URL: update.ReleasesURL + "tag/v1.2.4", CheckedAt: 1}
	deps.UpdateStatus = func(context.Context) update.Status {
		calls++
		return want
	}
	h := New(deps)
	if got := decode[update.Status](t, get(h, path)); got != want || calls != 1 {
		t.Fatalf("default: %+v, calls = %d", got, calls)
	}

	if w := serve(h, request(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"update_check":"yes"}`))); w.Code != http.StatusBadRequest {
		t.Fatalf("bad value: %d %s", w.Code, w.Body)
	}
	if w := serve(h, request(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"update_check":"false"}`))); w.Code != http.StatusOK {
		t.Fatalf("turning it off: %d %s", w.Code, w.Body)
	}
	if got := decode[update.Status](t, get(h, path)); got != update.Disabled("1.2.3") || calls != 1 {
		t.Fatalf("off: %+v, calls = %d", got, calls)
	}
	if w := serve(h, request(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"update_check":"true"}`))); w.Code != http.StatusOK {
		t.Fatalf("turning it on: %d %s", w.Code, w.Body)
	}
	if got := decode[update.Status](t, get(h, path)); got != want || calls != 2 {
		t.Fatalf("on again: %+v, calls = %d", got, calls)
	}

	// Downloading without being asked is off until the setting says "true".
	if w := serve(h, request(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"update_download":"yes"}`))); w.Code != http.StatusBadRequest {
		t.Fatalf("bad download value: %d %s", w.Code, w.Body)
	}
	if w := serve(h, request(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"update_download":"true"}`))); w.Code != http.StatusOK {
		t.Fatalf("turning downloads on: %d %s", w.Code, w.Body)
	}
	auto := want
	auto.AutoDownload = true
	if got := decode[update.Status](t, get(h, path)); got != auto {
		t.Fatalf("downloads on: %+v", got)
	}
}
