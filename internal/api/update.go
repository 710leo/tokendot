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

func (s *server) updateNotes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	on, _, err := s.Store.Setting(ctx, updateCheckSetting)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	version := r.URL.Query().Get("version")
	switch {
	case on == "false":
		writeJSON(w, http.StatusOK, update.Notes{Version: version, State: update.StateDisabled})
	case s.UpdateNotes == nil:
		writeJSON(w, http.StatusOK, update.Notes{Version: version, State: update.NotesUnavailable})
	default:
		writeJSON(w, http.StatusOK, s.UpdateNotes(ctx, version))
	}
}
