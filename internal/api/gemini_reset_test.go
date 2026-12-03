package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/geminireset"
)

func TestGeminiResetStatusEndpoint(t *testing.T) {
	deps := testDeps(newFakeStore())
	calls := 0
	deps.GeminiResetStatus = func(context.Context) geminireset.Status {
		calls++
		return geminireset.Status{State: geminireset.StateAvailable, Source: geminireset.SourceURL}
	}
	h := New(deps)
	const path = "/api/v1/gemini/reset-status"
	if got := decode[geminireset.Status](t, get(h, path)); got.State != geminireset.StateAvailable || calls != 1 {
		t.Fatalf("default status = %+v, calls = %d", got, calls)
	}

	w := serve(h, request(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"gemini_reset_reminder":"false"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("saving setting: %d %s", w.Code, w.Body)
	}
	if got := decode[geminireset.Status](t, get(h, path)); got.State != geminireset.StateDisabled || calls != 1 {
		t.Fatalf("disabled status = %+v, calls = %d", got, calls)
	}
}
