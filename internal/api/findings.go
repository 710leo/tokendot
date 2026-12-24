package api

import (
	"context"
	"net/http"
	"slices"
	"unicode/utf8"

	"github.com/710leo/tokendot/internal/detect"
)

// Findings is what the API needs from the detection engine.
type Findings interface {
	Findings(ctx context.Context, q detect.Query) (detect.Result, error)
	SetState(ctx context.Context, id, state, reason string, q detect.Query) (detect.Result, error)
	// Scan looks for the same signs in any period and project.
	Scan(ctx context.Context, q detect.ScanQuery) (detect.Scan, error)
	// Adopt is SetState with "adopted" that never replaces a decision.
	Adopt(ctx context.Context, id string, q detect.Query) (detect.Result, error)
	// Habits serves GET /stats/habits: the statistics page's habit block is
	// computed by the detectors, so the two pages agree.
	Habits(ctx context.Context, q detect.HabitQuery) (detect.Habits, error)
}

// maxReasonLen is the longest reason accepted, in characters.
const maxReasonLen = 500

// findingStates are the states a user can set. The others (improved,
// not_improved) are derived by the engine and cannot be chosen.
var findingStates = []string{detect.StateAdopted, detect.StateIgnored, detect.StateNew}

func (s *server) findings(w http.ResponseWriter, r *http.Request) {
	if s.Findings == nil {
		writeError(w, http.StatusNotImplemented, codeNotImplemented, "findings are not available")
		return
	}
	tz, err := tzParam(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.Findings.Findings(r.Context(), detect.Query{Now: s.Now().UnixMilli(), TZ: tz})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, normalizeResult(res))
}

// statsHabits takes the statistics page's filter, of which only the period,
// the agent and the project apply: the four metrics are defined per session
// or per human turn, so the model and origin filters are ignored.
func (s *server) statsHabits(w http.ResponseWriter, r *http.Request) {
	if s.Findings == nil {
		writeError(w, http.StatusNotImplemented, codeNotImplemented, "findings are not available")
		return
	}
	q := r.URL.Query()
	f, err := parseFilter(q, true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tz, err := tzParam(q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.Findings.Habits(r.Context(), detect.HabitQuery{From: f.From, To: f.To, TZ: tz, Agent: f.Agent, ProjectID: f.ProjectID})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res.Windows = nonNil(res.Windows)
	writeJSON(w, http.StatusOK, res)
}

type findingStateBody struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
}

func (s *server) setFindingState(w http.ResponseWriter, r *http.Request) {
	if s.Findings == nil {
		writeError(w, http.StatusNotImplemented, codeNotImplemented, "findings are not available")
		return
	}
	id := r.PathValue("id")
	if id == "" {
		s.fail(w, r, badRequest("finding id is required"))
		return
	}
	tz, err := tzParam(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var b findingStateBody
	if err := decodeBody(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := enumValue("state", b.State, findingStates, true); err != nil {
		s.fail(w, r, err)
		return
	}
	if utf8.RuneCountInString(b.Reason) > maxReasonLen {
		s.fail(w, r, badRequest("reason must be at most %d characters", maxReasonLen))
		return
	}
	res, err := s.Findings.SetState(r.Context(), id, b.State, b.Reason, detect.Query{Now: s.Now().UnixMilli(), TZ: tz})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, normalizeResult(res))
}

// normalizeResult replaces nil slices and maps so the frontend sees [] and {}
// instead of null.
func normalizeResult(res detect.Result) detect.Result {
	// Clone before filling in, so a result the engine keeps (a cache, say) is
	// never written to by concurrent requests.
	res.Findings = nonNil(slices.Clone(res.Findings))
	res.Good = nonNil(slices.Clone(res.Good))
	for i := range res.Findings {
		f := &res.Findings[i]
		f.Evidence = nonNil(f.Evidence)
		f.Params = nonNilMap(f.Params)
		f.Labels = nonNilMap(f.Labels)
		f.Metric.Values = nonNil(f.Metric.Values)
	}
	for i := range res.Good {
		res.Good[i].Params = nonNilMap(res.Good[i].Params)
	}
	return res
}

func nonNilMap[K comparable, V any](m map[K]V) map[K]V {
	if m == nil {
		return map[K]V{}
	}
	return m
}
