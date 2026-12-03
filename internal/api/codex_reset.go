package api

import (
	"net/http"

	"github.com/710leo/tokendot/internal/codexreset"
)

const codexResetForecastSetting = "codex_reset_forecast"

func (s *server) codexResetForecast(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tz, err := tzParam(q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	lang, err := enumParam(q, "lang", []string{"zh", "en"}, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, ok, err := s.Store.Setting(r.Context(), codexResetForecastSetting)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if ok && v == "false" {
		writeJSON(w, http.StatusOK, codexreset.Disabled())
		return
	}
	if s.CodexResetForecast == nil {
		writeJSON(w, http.StatusOK, codexreset.Unavailable())
		return
	}
	writeJSON(w, http.StatusOK, s.CodexResetForecast(r.Context(), tz, lang))
}
