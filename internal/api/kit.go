package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/710leo/tokendot/internal/agentkit"
)

// kitRoutes install and remove the command line and the Skill. Only the
// interface uses them: they change the user's own folders.
func (s *server) kitRoutes() []route {
	return []route{
		{"GET /api/v1/cli", false, s.kit((*agentkit.Kit).Status)},
		{"POST /api/v1/cli/install", false, s.kit((*agentkit.Kit).Install)},
		{"POST /api/v1/cli/uninstall", false, s.kit((*agentkit.Kit).Uninstall)},
	}
}

func (s *server) kit(do func(*agentkit.Kit, context.Context) (agentkit.Status, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		st, err := do(s.Kit, r.Context())
		switch {
		case errors.Is(err, agentkit.ErrForeign):
			writeError(w, http.StatusConflict, codeForeignFile, err.Error())
		case err != nil:
			s.fail(w, r, err)
		default:
			writeJSON(w, http.StatusOK, st)
		}
	}
}
