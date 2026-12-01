package api

import (
	"context"
	"net/http"
)

type agyLimitRead struct {
	done chan struct{}
	err  error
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

// An open or a manual refresh can share the reading already in progress.
func (s *server) readAgyLimits(ctx context.Context) (err error) {
	s.agyLimitsMu.Lock()
	if active := s.agyLimits; active != nil {
		s.agyLimitsMu.Unlock()
		select {
		case <-active.done:
			return active.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	active := &agyLimitRead{done: make(chan struct{})}
	s.agyLimits = active
	s.agyLimitsMu.Unlock()
	defer func() {
		s.agyLimitsMu.Lock()
		active.err = err
		s.agyLimits = nil
		close(active.done)
		s.agyLimitsMu.Unlock()
	}()
	return s.RefreshAgyLimits(ctx)
}
