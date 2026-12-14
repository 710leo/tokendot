package api

import (
	"net/http"

	"github.com/710leo/tokendot/internal/update"
)

const (
	updateCheckSetting = "update_check"
	// updateDownloadSetting lets the desktop shell download a newer release
	// without being asked. Off unless "true".
	updateDownloadSetting = "update_download"
)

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
	auto, _, err := s.Store.Setting(ctx, updateDownloadSetting)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	st := s.UpdateStatus(ctx)
	st.AutoDownload = auto == "true"
	writeJSON(w, http.StatusOK, st)
}
