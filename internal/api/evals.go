package api

import (
	"errors"
	"net/http"

	"github.com/710leo/tokendot/internal/evals"
	"github.com/710leo/tokendot/internal/insight"
)

// eventEvals is the SSE event name for evals.Run progress.
const eventEvals = "evals"

// evalRoutes are the endpoints of the evals engine. Those with cli are also
// open to the command line, which a coding agent uses; the others are the
// user's own decisions and only the interface may make them.
func (s *server) evalRoutes() []route {
	return []route{
		{"GET /api/v1/evals/status", true, s.evalStatus},
		{"GET /api/v1/evals/sessions", true, s.evalSessions},
		// Session IDs contain ':' and '/', so the wildcard takes the whole rest.
		{"GET /api/v1/evals/sessions/{id...}", true, s.evalSession},
		{"GET /api/v1/evals/history", true, s.evalHistory},
		{"GET /api/v1/evals/compare", true, s.evalCompare},
		{"GET /api/v1/evals/candidates", true, s.evalCandidates},
		{"GET /api/v1/evals/picks", true, s.evalPicks},
		{"PUT /api/v1/evals/picks/{id...}", false, s.evalPick(true)},
		{"DELETE /api/v1/evals/picks/{id...}", false, s.evalPick(false)},
		{"POST /api/v1/evals/consent", false, s.evalConsent},
		{"DELETE /api/v1/evals/data", false, s.deleteEvalData},
		{"GET /api/v1/evals/sets", true, s.evalSets},
		{"POST /api/v1/evals/sets", true, s.createEvalSet},
		{"GET /api/v1/evals/sets/{set}", true, s.evalSet},
		{"DELETE /api/v1/evals/sets/{set}", false, s.deleteEvalSet},
		{"POST /api/v1/evals/sets/{set}/validate", true, s.validateEvalSet},
		{"POST /api/v1/evals/sets/{set}/tasks", true, s.addEvalTasks},
		{"GET /api/v1/evals/sets/{set}/tasks/{task}", true, s.evalTask},
		{"DELETE /api/v1/evals/sets/{set}/tasks/{task}", true, s.removeEvalTask},
		{"POST /api/v1/evals/sets/{set}/tasks/{task}/review", false, s.reviewEvalTask},
		{"POST /api/v1/evals/estimate", true, s.estimateEvalRun},
		{"GET /api/v1/evals/runs", true, s.evalRuns},
		{"POST /api/v1/evals/runs", true, s.startEvalRun},
		{"GET /api/v1/evals/runs/{run}", true, s.evalRun},
		{"GET /api/v1/evals/runs/{run}/tasks/{task}", true, s.evalRunTask},
		{"POST /api/v1/evals/runs/{run}/cancel", true, s.endEvalRun((*evals.Engine).Cancel)},
		{"POST /api/v1/evals/runs/{run}/pause", true, s.endEvalRun((*evals.Engine).Pause)},
		{"POST /api/v1/evals/runs/{run}/continue", true, s.continueEvalRun},
		{"GET /api/v1/evals/runs/{run}/blind", false, s.evalBlind},
		{"POST /api/v1/evals/runs/{run}/votes", false, s.evalVote},
	}
}

// evalsReply writes v, or the response for err. Every message of the engine's
// own errors is meant for the user.
func evalsReply(s *server, w http.ResponseWriter, r *http.Request, v any, err error) {
	var budget *evals.BudgetError
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, v)
	case errors.As(err, &budget):
		writeJSON(w, http.StatusConflict, errorBody{errorDetail{Code: codeBudgetRequired, Message: err.Error(), Estimate: &budget.Estimate}})
	case errors.Is(err, evals.ErrBadRequest):
		writeError(w, http.StatusBadRequest, codeBadRequest, err.Error())
	case errors.Is(err, evals.ErrNotFound):
		writeError(w, http.StatusNotFound, codeNotFound, err.Error())
	case errors.Is(err, evals.ErrBusy):
		writeError(w, http.StatusConflict, codeBusy, err.Error())
	case errors.Is(err, evals.ErrNotEnabled):
		writeError(w, http.StatusConflict, codeNotEnabled, err.Error())
	case errors.Is(err, evals.ErrInvalid):
		writeError(w, http.StatusConflict, codeValidationFailed, err.Error())
	case errors.Is(err, evals.ErrFinal):
		writeError(w, http.StatusConflict, codeStale, err.Error())
	default:
		s.fail(w, r, err)
	}
}

func (s *server) evalStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.Evals.Status(r.Context())
	evalsReply(s, w, r, st, err)
}

func (s *server) evalSessions(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.parseTaskQuery(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	limit, _, err := intParam(r.URL.Query(), "limit")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list, err := s.Evals.Sessions(r.Context(), tasks, r.URL.Query().Get("sort"), int(limit))
	evalsReply(s, w, r, list, err)
}

func (s *server) evalSession(w http.ResponseWriter, r *http.Request) {
	text, err := enumParam(r.URL.Query(), "text", []string{"brief", "full"}, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.Evals.Session(r.Context(), r.PathValue("id"), text == "full")
	evalsReply(s, w, r, d, err)
}

func (s *server) evalHistory(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.parseTaskQuery(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	h, err := s.Evals.History(r.Context(), tasks, r.URL.Query().Get("by"))
	evalsReply(s, w, r, h, err)
}

func (s *server) evalCandidates(w http.ResponseWriter, r *http.Request) {
	days, _, err := intParam(r.URL.Query(), "days")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list, err := s.Evals.Candidates(r.Context(), int(days))
	evalsReply(s, w, r, list, err)
}

func (s *server) evalPicks(w http.ResponseWriter, r *http.Request) {
	list, err := s.Evals.Picks(r.Context())
	evalsReply(s, w, r, list, err)
}

func (s *server) evalPick(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := s.Evals.Pick(r.Context(), r.PathValue("id"), on); err != nil {
			s.fail(w, r, err)
			return
		}
		s.evalPicks(w, r)
	}
}

// evalConsent records which command lines the user agreed to run tasks with.
// An empty list turns re-running off. It responds with the status.
func (s *server) evalConsent(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Recipients []string `json:"recipients"`
	}
	if err := decodeBody(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.Evals.Confirm(r.Context(), b.Recipients); err != nil {
		evalsReply(s, w, r, nil, err)
		return
	}
	s.evalStatus(w, r)
}

func (s *server) deleteEvalData(w http.ResponseWriter, r *http.Request) {
	if err := s.Evals.DeleteData(r.Context()); err != nil {
		evalsReply(s, w, r, nil, err)
		return
	}
	s.evalStatus(w, r)
}

func (s *server) evalSets(w http.ResponseWriter, r *http.Request) {
	list, err := s.Evals.Sets(r.Context())
	evalsReply(s, w, r, nonNil(list), err)
}

func (s *server) createEvalSet(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		CreatedBy   string   `json:"created_by"`
		Sessions    []string `json:"sessions"`
	}
	if err := decodeBody(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	set, err := s.Evals.CreateSet(r.Context(), b.Name, b.Description, b.CreatedBy, b.Sessions)
	evalsReply(s, w, r, set, err)
}

func (s *server) evalSet(w http.ResponseWriter, r *http.Request) {
	set, err := s.Evals.Set(r.Context(), r.PathValue("set"))
	evalsReply(s, w, r, set, err)
}

func (s *server) deleteEvalSet(w http.ResponseWriter, r *http.Request) {
	err := s.Evals.DeleteSet(r.Context(), r.PathValue("set"))
	evalsReply(s, w, r, map[string]bool{"deleted": true}, err)
}

func (s *server) addEvalTasks(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Sessions []string `json:"sessions"`
	}
	if err := decodeBody(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	set, err := s.Evals.AddTasks(r.Context(), r.PathValue("set"), b.Sessions)
	evalsReply(s, w, r, set, err)
}

// validateEvalSet checks a set, or one task of it. It answers when the prepare
// and test commands are through, which can take minutes.
func (s *server) validateEvalSet(w http.ResponseWriter, r *http.Request) {
	set, err := s.Evals.Validate(r.Context(), r.PathValue("set"), r.URL.Query().Get("task"))
	evalsReply(s, w, r, set, err)
}

func (s *server) evalTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.Evals.TaskText(r.Context(), r.PathValue("set"), r.PathValue("task"))
	evalsReply(s, w, r, t, err)
}

func (s *server) removeEvalTask(w http.ResponseWriter, r *http.Request) {
	set, err := s.Evals.RemoveTask(r.Context(), r.PathValue("set"), r.PathValue("task"))
	evalsReply(s, w, r, set, err)
}

func (s *server) reviewEvalTask(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Review string `json:"review"`
		Reason string `json:"reason"`
	}
	if err := decodeBody(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	set, err := s.Evals.Review(r.Context(), r.PathValue("set"), r.PathValue("task"), b.Review, b.Reason)
	evalsReply(s, w, r, set, err)
}

// startRequest reads the body that estimate and start share. The language is
// the interface's when the caller names none.
func (s *server) startRequest(r *http.Request) (evals.StartRequest, error) {
	var b evals.StartRequest
	if err := decodeBody(r, &b); err != nil {
		return b, err
	}
	if b.Language == "" {
		v, _, err := s.Store.Setting(r.Context(), "language")
		if err != nil {
			return b, err
		}
		b.Language = v
	}
	_, err := enumValue("language", b.Language, insight.Languages, false)
	return b, err
}

func (s *server) estimateEvalRun(w http.ResponseWriter, r *http.Request) {
	b, err := s.startRequest(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	est, err := s.Evals.Estimate(r.Context(), b)
	evalsReply(s, w, r, est, err)
}

func (s *server) startEvalRun(w http.ResponseWriter, r *http.Request) {
	b, err := s.startRequest(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	run, err := s.Evals.Start(r.Context(), b)
	evalsReply(s, w, r, run, err)
}

func (s *server) evalRuns(w http.ResponseWriter, r *http.Request) {
	list, err := s.Evals.Runs(r.Context(), r.URL.Query().Get("set"))
	evalsReply(s, w, r, nonNil(list), err)
}

// evalRun serves a run with its results so far. The engine resolves "latest".
func (s *server) evalRun(w http.ResponseWriter, r *http.Request) {
	res, err := s.Evals.Results(r.Context(), r.PathValue("run"))
	evalsReply(s, w, r, res, err)
}

func (s *server) evalRunTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.Evals.TaskResult(r.Context(), r.PathValue("run"), r.PathValue("task"))
	evalsReply(s, w, r, t, err)
}

func (s *server) endEvalRun(end func(*evals.Engine, string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := end(s.Evals, r.PathValue("run")); err != nil {
			evalsReply(s, w, r, nil, err)
			return
		}
		s.evalRun(w, r)
	}
}

func (s *server) continueEvalRun(w http.ResponseWriter, r *http.Request) {
	var b struct {
		MaxCostUSD float64 `json:"max_cost_usd"`
	}
	if err := decodeBody(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	run, err := s.Evals.Continue(r.Context(), r.PathValue("run"), b.MaxCostUSD)
	evalsReply(s, w, r, run, err)
}

// evalBlind serves the next comparison to vote on. skip names comparisons, as
// "<task>:<candidate>", that the user left for later.
func (s *server) evalBlind(w http.ResponseWriter, r *http.Request) {
	b, err := s.Evals.Blind(r.Context(), r.PathValue("run"), r.URL.Query()["skip"])
	evalsReply(s, w, r, b, err)
}

func (s *server) evalVote(w http.ResponseWriter, r *http.Request) {
	var b struct {
		TaskID    string `json:"task_id"`
		Candidate int    `json:"candidate"`
		Choice    string `json:"choice"`
	}
	if err := decodeBody(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	rev, err := s.Evals.Vote(r.Context(), r.PathValue("run"), b.TaskID, b.Candidate, b.Choice)
	evalsReply(s, w, r, rev, err)
}
