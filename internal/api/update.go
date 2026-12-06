package api

import (
	"net/http"

	"github.com/710leo/tokendot/internal/update"
)

const updateCheckSetting = "update_check"

func (s *server) updateStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v, _, err := s.Store.Setting(ctx, updateCheckSetting)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if v == "false" {
		writeJSON(w, http.StatusOK, update.Disabled(s.Version))
		return
	}
	if s.UpdateStatus == nil {
		writeJSON(w, http.StatusOK, update.Unknown(s.Version))
		return
	}
	writeJSON(w, http.StatusOK, s.UpdateStatus(ctx))
}
