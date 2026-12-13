package api

import (
	"context"
	"net/http"
	"sync"

	"github.com/710leo/tokendot/internal/adapter/kimicode"
)

type limitRead struct {
	done chan struct{}
	err  error
}

// limitRefresher coalesces concurrent quota refreshes for one agent so a tray
// open and a manual button click share a single request.
type limitRefresher struct {
	mu     sync.Mutex
	active *limitRead
}

func (l *limitRefresher) run(ctx context.Context, fn func(context.Context) error) (err error) {
	l.mu.Lock()
	if active := l.active; active != nil {
		l.mu.Unlock()
		select {
		case <-active.done:
			return active.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	active := &limitRead{done: make(chan struct{})}
	l.active = active
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		active.err = err
		l.active = nil
		close(active.done)
		l.mu.Unlock()
	}()
	return fn(ctx)
}

func (s *server) refreshAgyLimits(w http.ResponseWriter, r *http.Request) {
	if s.RefreshAgyLimits == nil {
		writeError(w, http.StatusNotImplemented, codeNotImplemented, "refreshing Antigravity quota is not available")
		return
	}
	if err := s.readAgyLimits(r.Context()); err != nil {
		s.Logger.Warn("refresh Antigravity CLI quota", "err", err)
		writeError(w, http.StatusServiceUnavailable, codeUnavailable, "could not read Gemini quota from Antigravity CLI")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *server) readAgyLimits(ctx context.Context) error {
	return s.agyLimits.run(ctx, s.RefreshAgyLimits)
}

// kimiQuotaSetting turns on Kimi Code quota queries. Off unless "true": the
// query reads Kimi Code's login token, the one place TokenDot reads an
// agent's credentials.
const kimiQuotaSetting = "kimi_quota_query"

// kimiConfirmedURLSetting holds the one address other than Kimi's own that
// the user agreed to send the Kimi Code login token to. Only
// POST /limits/kimi-code/confirm writes it.
const kimiConfirmedURLSetting = "kimi_quota_confirmed_url"

func (s *server) refreshKimiLimits(w http.ResponseWriter, r *http.Request) {
	if s.RefreshKimiLimits == nil || s.KimiQuotaSource == nil {
		writeError(w, http.StatusNotImplemented, codeNotImplemented, "refreshing Kimi Code quota is not available")
		return
	}
	// The tray asks on every open; while the query is off it gets this answer
	// and nothing reads the credentials.
	v, _, err := s.Store.Setting(r.Context(), kimiQuotaSetting)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if v != "true" {
		writeError(w, http.StatusConflict, codeNotEnabled, "Kimi Code quota queries are off; turn them on in Settings")
		return
	}
	src, err := s.kimiSource(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	switch {
	case !src.HTTPS:
		writeError(w, http.StatusConflict, codeInsecureURL, "Kimi Code's base_url is not an HTTPS address, so the login token is not sent")
		return
	case !src.Default && !src.Confirmed:
		writeError(w, http.StatusConflict, codeUnconfirmedURL, "Kimi Code's base_url is not Kimi's own address; confirm it under Settings → Kimi Code limits")
		return
	}
	if err := s.readKimiLimits(r.Context(), src.URL); err != nil {
		s.Logger.Warn("refresh Kimi Code quota", "err", err)
		writeError(w, http.StatusServiceUnavailable, codeUnavailable, "could not read Kimi Code quota")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *server) readKimiLimits(ctx context.Context, url string) error {
	return s.kimiLimits.run(ctx, func(ctx context.Context) error { return s.RefreshKimiLimits(ctx, url) })
}

// kimiSourceBody is GET /limits/kimi-code/source: what a query reads and
// where it sends the token, and whether the user confirmed that address.
type kimiSourceBody struct {
	kimicode.QuotaSource
	// Confirmed is true when the user agreed to send the token to URL. Only
	// an address other than Kimi's own needs it.
	Confirmed bool `json:"confirmed"`
}

func (s *server) kimiSource(ctx context.Context) (kimiSourceBody, error) {
	src := s.KimiQuotaSource()
	v, ok, err := s.Store.Setting(ctx, kimiConfirmedURLSetting)
	return kimiSourceBody{QuotaSource: src, Confirmed: ok && v == src.URL}, err
}

func (s *server) kimiQuotaSource(w http.ResponseWriter, r *http.Request) {
	if s.KimiQuotaSource == nil {
		writeError(w, http.StatusNotImplemented, codeNotImplemented, "Kimi Code quota source is not available")
		return
	}
	src, err := s.kimiSource(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, src)
}

// confirmKimiURL records that the user agreed to send the Kimi Code login
// token to url, which must be the address a query would use now and HTTPS.
// It responds like GET /limits/kimi-code/source.
func (s *server) confirmKimiURL(w http.ResponseWriter, r *http.Request) {
	if s.KimiQuotaSource == nil {
		writeError(w, http.StatusNotImplemented, codeNotImplemented, "Kimi Code quota source is not available")
		return
	}
	var b struct {
		URL string `json:"url"`
	}
	if err := decodeBody(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	src := s.KimiQuotaSource()
	switch {
	case b.URL != src.URL:
		writeError(w, http.StatusConflict, codeStale, "Kimi Code's base_url changed; look at the address again")
		return
	case !src.HTTPS:
		writeError(w, http.StatusConflict, codeInsecureURL, "only an HTTPS address can be confirmed")
		return
	}
	if err := s.Store.SetSetting(r.Context(), kimiConfirmedURLSetting, src.URL); err != nil {
		s.fail(w, r, err)
		return
	}
	s.kimiQuotaSource(w, r)
}
