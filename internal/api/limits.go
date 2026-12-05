package api

import (
	"context"
	"net/http"
	"sync"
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
// agent's credentials (ui-design.md §5, decision 15).
const kimiQuotaSetting = "kimi_quota_query"

func (s *server) refreshKimiLimits(w http.ResponseWriter, r *http.Request) {
	if s.RefreshKimiLimits == nil {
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
	if err := s.readKimiLimits(r.Context()); err != nil {
		s.Logger.Warn("refresh Kimi Code quota", "err", err)
		writeError(w, http.StatusServiceUnavailable, codeUnavailable, "could not read Kimi Code quota")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *server) readKimiLimits(ctx context.Context) error {
	return s.kimiLimits.run(ctx, s.RefreshKimiLimits)
}

func (s *server) kimiQuotaSource(w http.ResponseWriter, r *http.Request) {
	if s.KimiQuotaSource == nil {
		writeError(w, http.StatusNotImplemented, codeNotImplemented, "Kimi Code quota source is not available")
		return
	}
	writeJSON(w, http.StatusOK, s.KimiQuotaSource())
}
