package api

import (
	"net/http"

	"github.com/710leo/tokendot/internal/geminireset"
)

const geminiResetSetting = "gemini_reset_reminder"

func (s *server) geminiResetStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v, _, err := s.Store.Setting(ctx, geminiResetSetting)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if v == "false" {
		writeJSON(w, http.StatusOK, geminireset.Disabled())
		return
	}
	if s.GeminiResetStatus == nil {
		writeJSON(w, http.StatusOK, geminireset.Unavailable())
		return
	}
	writeJSON(w, http.StatusOK, s.GeminiResetStatus(ctx))
}
