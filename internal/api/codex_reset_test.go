package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/710leo/tokendot/internal/codexreset"
)

func TestCodexResetForecastEndpoint(t *testing.T) {
	st := newFakeStore()
	called := 0
	var gotTZ, gotLang string
	d := testDeps(st)
	d.CodexResetForecast = func(_ context.Context, tz, lang string) codexreset.Forecast {
		called++
		gotTZ, gotLang = tz, lang
		p24, p48 := 12, 23
		return codexreset.Forecast{
			Enabled: true,
			State:   codexreset.StateAnnounced,
			Source:  codexreset.SourceURL,
			Prob24h: &p24,
			Prob48h: &p48,
		}
	}
	h := New(d)

	// Enabled by default when setting is unset.
	w := get(h, "/api/v1/codex/reset-forecast?tz=Asia/Shanghai&lang=zh")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	got := decode[codexreset.Forecast](t, w)
	if !got.Enabled || got.State != codexreset.StateAnnounced || got.Source != codexreset.SourceURL {
		t.Fatalf("unexpected forecast: %+v", got)
	}
	if called != 1 || gotTZ != "Asia/Shanghai" || gotLang != "zh" {
		t.Fatalf("calls=%d tz=%q lang=%q", called, gotTZ, gotLang)
	}

	// Setting codex_reset_forecast=false disables upstream lookups.
	w = serve(h, request(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"codex_reset_forecast":"false"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("PUT settings status %d: %s", w.Code, w.Body)
	}
	w = get(h, "/api/v1/codex/reset-forecast?tz=Asia/Shanghai&lang=zh")
	if w.Code != http.StatusOK {
		t.Fatalf("disabled status %d: %s", w.Code, w.Body)
	}
	got = decode[codexreset.Forecast](t, w)
	if got.Enabled || got.State != codexreset.StateDisabled || called != 1 {
		t.Fatalf("disabled forecast = %+v, calls = %d", got, called)
	}

	// Bad parameters return 400.
	wantError(t, get(h, "/api/v1/codex/reset-forecast?tz=Mars/Phobos"), http.StatusBadRequest, codeBadRequest, "tz")
	wantError(t, get(h, "/api/v1/codex/reset-forecast?lang=fr"), http.StatusBadRequest, codeBadRequest, "lang")
	wantError(t, serve(h, request(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"codex_reset_forecast":"maybe"}`))),
		http.StatusBadRequest, codeBadRequest, "codex_reset_forecast")
}
