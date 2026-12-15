package api

import (
	"net/http"

	"github.com/710leo/tokendot/internal/adapter/claudecode"
	"github.com/710leo/tokendot/internal/ingest"
	"github.com/710leo/tokendot/internal/store"
)

// status is the body of GET /status; web/src/lib/api-types.ts calls it Status.
type status struct {
	Version    string                      `json:"version"`
	DBPath     string                      `json:"db_path"`
	Ingest     ingest.Progress             `json:"ingest"`
	Overview   store.Overview              `json:"overview"`
	Statusline *claudecode.StatuslineState `json:"claude_statusline,omitempty"`
}

func (s *server) progress() ingest.Progress {
	if s.Ingest == nil {
		return ingest.Progress{State: ingest.StateIdle}
	}
	return s.Ingest.Progress()
}

func (s *server) status(w http.ResponseWriter, r *http.Request) {
	ov, err := s.Store.Overview(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ov.Agents = nonNil(ov.Agents)
	out := status{
		Version:  s.Version,
		DBPath:   s.DBPath,
		Ingest:   s.progress(),
		Overview: ov,
	}
	if s.Statusline != nil {
		sl := s.Statusline(r.Context())
		out.Statusline = &sl
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) today(w http.ResponseWriter, r *http.Request) {
	tz, err := tzParam(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	t, err := s.Store.Today(r.Context(), store.TodayQuery{Now: s.Now().UnixMilli(), TZ: tz})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	t.ByModel = nonNil(t.ByModel)
	t.RateLimits = nonNil(t.RateLimits)
	writeJSON(w, http.StatusOK, t)
}

func (s *server) summary(w http.ResponseWriter, r *http.Request) {
	f, err := parseFilter(r.URL.Query(), true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sum, err := s.Store.Summary(r.Context(), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *server) series(w http.ResponseWriter, r *http.Request) {
	q, err := parseSeriesQuery(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.Store.Series(r.Context(), q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res.Buckets = nonNil(res.Buckets)
	res.Series = nonNil(res.Series)
	writeJSON(w, http.StatusOK, res)
}

func (s *server) table(w http.ResponseWriter, r *http.Request) {
	q, err := parseTableQuery(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, err := s.Store.Table(r.Context(), q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, nonNil(rows))
}

func (s *server) statsHeads(w http.ResponseWriter, r *http.Request) {
	f, err := parseFilter(r.URL.Query(), true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.Store.Heads(r.Context(), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *server) statsCache(w http.ResponseWriter, r *http.Request) {
	q, err := parseStatsQuery(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.Store.CacheStats(r.Context(), q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res.Buckets = nonNil(res.Buckets)
	res.HitRate = nonNil(res.HitRate)
	res.Miss = nonNil(res.Miss)
	for i := range res.Miss {
		res.Miss[i].Values = nonNil(res.Miss[i].Values)
	}
	res.Sessions = nonNil(res.Sessions)
	writeJSON(w, http.StatusOK, res)
}

func (s *server) statsContext(w http.ResponseWriter, r *http.Request) {
	q, err := parseStatsQuery(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.Store.ContextStats(r.Context(), q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res.Buckets = nonNil(res.Buckets)
	res.P50 = nonNil(res.P50)
	res.P90 = nonNil(res.P90)
	res.Bands = nonNil(res.Bands)
	res.Start = nonNil(res.Start)
	writeJSON(w, http.StatusOK, res)
}

func (s *server) statsUpload(w http.ResponseWriter, r *http.Request) {
	q, err := parseStatsQuery(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.Store.UploadStats(r.Context(), q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *server) statsModels(w http.ResponseWriter, r *http.Request) {
	f, err := parseFilter(r.URL.Query(), true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, err := s.Store.ModelStats(r.Context(), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, nonNil(rows))
}

func (s *server) statsTools(w http.ResponseWriter, r *http.Request) {
	f, err := parseFilter(r.URL.Query(), true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, err := s.Store.ToolStats(r.Context(), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, nonNil(rows))
}

func (s *server) statsTurns(w http.ResponseWriter, r *http.Request) {
	q, err := parseStatsQuery(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.Store.TurnStats(r.Context(), q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res.Buckets = nonNil(res.Buckets)
	res.Turns = nonNil(res.Turns)
	res.Timed = nonNil(res.Timed)
	res.P50 = nonNil(res.P50)
	res.P90 = nonNil(res.P90)
	res.Interrupted = nonNil(res.Interrupted)
	res.InterruptRate = nonNil(res.InterruptRate)
	res.Time = nonNil(res.Time)
	for i := range res.Time {
		res.Time[i].Values = nonNil(res.Time[i].Values)
	}
	res.ByModel = nonNil(res.ByModel)
	for i := range res.ByModel {
		res.ByModel[i].Timed = nonNil(res.ByModel[i].Timed)
		res.ByModel[i].P50 = nonNil(res.ByModel[i].P50)
		res.ByModel[i].P90 = nonNil(res.ByModel[i].P90)
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *server) statsErrors(w http.ResponseWriter, r *http.Request) {
	q, err := parseStatsQuery(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.Store.ErrorStats(r.Context(), q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res.Buckets = nonNil(res.Buckets)
	res.Series = nonNil(res.Series)
	for i := range res.Series {
		res.Series[i].Values = nonNil(res.Series[i].Values)
	}
	res.APIErrorRate = nonNil(res.APIErrorRate)
	res.ToolFailureRate = nonNil(res.ToolFailureRate)
	writeJSON(w, http.StatusOK, res)
}

func (s *server) statsLimits(w http.ResponseWriter, r *http.Request) {
	q, err := parseStatsQuery(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.Store.LimitStats(r.Context(), q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res.Buckets = nonNil(res.Buckets)
	res.Series = nonNil(res.Series)
	writeJSON(w, http.StatusOK, res)
}

func (s *server) statsLimitYield(w http.ResponseWriter, r *http.Request) {
	f, err := parseFilter(r.URL.Query(), true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.Store.LimitYield(r.Context(), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res.Windows = nonNil(res.Windows)
	writeJSON(w, http.StatusOK, res)
}

func (s *server) spans(w http.ResponseWriter, r *http.Request) {
	q, err := parseSpanQuery(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.Store.Spans(r.Context(), q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res.Spans = nonNil(res.Spans)
	writeJSON(w, http.StatusOK, res)
}

func (s *server) spanSeries(w http.ResponseWriter, r *http.Request) {
	q, err := parseSpanSeriesQuery(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.Store.SpanSeries(r.Context(), q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res.Buckets = nonNil(res.Buckets)
	res.Series = nonNil(res.Series)
	writeJSON(w, http.StatusOK, res)
}

// turnSpans lists the spans of one turn. The turn is a query parameter
// because turn IDs come from the agents and may hold any character.
func (s *server) turnSpans(w http.ResponseWriter, r *http.Request) {
	turn := r.URL.Query().Get("turn")
	if turn == "" {
		s.fail(w, r, badRequest("turn is required"))
		return
	}
	spans, err := s.Store.TurnSpans(r.Context(), turn)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, nonNil(spans))
}

func (s *server) sessions(w http.ResponseWriter, r *http.Request) {
	q, err := parseSessionQuery(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page, err := s.Store.Sessions(r.Context(), q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page.Items = nonNil(page.Items)
	writeJSON(w, http.StatusOK, page)
}

func (s *server) session(w http.ResponseWriter, r *http.Request) {
	// PathValue is already unescaped, so both "cc:a/b" and "cc%3Aa%2Fb" arrive
	// as "cc:a/b".
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusNotFound, codeNotFound, "session id is missing")
		return
	}
	d, err := s.Store.Session(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d.Models = nonNil(d.Models)
	d.Turns = nonNil(d.Turns)
	d.Tools = nonNil(d.Tools)
	d.Events = nonNil(d.Events)
	d.Reported = nonNil(d.Reported)
	writeJSON(w, http.StatusOK, d)
}

func (s *server) projects(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Store.Projects(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, nonNil(ps))
}

func (s *server) models(w http.ResponseWriter, r *http.Request) {
	ms, err := s.Store.Models(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, nonNil(ms))
}

func (s *server) reconcile(w http.ResponseWriter, r *http.Request) {
	f, err := parseFilter(r.URL.Query(), false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, err := s.Store.Reconcile(r.Context(), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, nonNil(rows))
}
