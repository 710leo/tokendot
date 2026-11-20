package api

import (
	"context"
	"net/http"
	"slices"

	"github.com/710leo/tokendot/internal/insight"
	"github.com/710leo/tokendot/internal/store"
)

// Insight is what the API needs from the model analysis engine.
type Insight interface {
	Status(ctx context.Context, tz string) (insight.Status, error)
	Preview(ctx context.Context, tz string) (insight.Preview, error)
	Start(ctx context.Context, tz, language string) (insight.Run, error)
	Cancel()
	Reports(ctx context.Context) ([]store.ReportMeta, error)
	Report(ctx context.Context, id string) (insight.Report, error)
	// Subscribe returns a channel of run progress and a function that ends
	// the subscription. The engine may close the channel when it stops.
	Subscribe() (<-chan insight.Run, func())
}

// eventInsight is the SSE event name for insight.Run progress.
const eventInsight = "insight"

// reportLanguages are the languages the model can write a report in.
var reportLanguages = []string{"zh", "en"}

// insightOff answers when no engine is configured. It reports true when it
// wrote the response.
func (s *server) insightOff(w http.ResponseWriter) bool {
	if s.Insight != nil {
		return false
	}
	writeError(w, http.StatusNotImplemented, codeNotImplemented, "model analysis is not available")
	return true
}

func (s *server) insightStatus(w http.ResponseWriter, r *http.Request) {
	if s.insightOff(w) {
		return
	}
	tz, err := tzParam(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeInsightStatus(w, r, tz)
}

func (s *server) writeInsightStatus(w http.ResponseWriter, r *http.Request, tz string) {
	st, err := s.Insight.Status(r.Context(), tz)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	st.CLIs = nonNil(st.CLIs)
	writeJSON(w, http.StatusOK, st)
}

func (s *server) insightPreview(w http.ResponseWriter, r *http.Request) {
	if s.insightOff(w) {
		return
	}
	tz, err := tzParam(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p, err := s.Insight.Preview(r.Context(), tz)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// insightCancel cancels the current run, if any, and responds with the status
// afterwards. tz is a query parameter because it shapes the status estimate.
func (s *server) insightCancel(w http.ResponseWriter, r *http.Request) {
	if s.insightOff(w) {
		return
	}
	tz, err := tzParam(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Insight.Cancel()
	s.writeInsightStatus(w, r, tz)
}

type startReportBody struct {
	TZ       string `json:"tz"`
	Language string `json:"language"`
}

func (s *server) startReport(w http.ResponseWriter, r *http.Request) {
	if s.insightOff(w) {
		return
	}
	var b startReportBody
	if err := decodeBody(r, &b); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := enumValue("language", b.Language, reportLanguages, true); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := checkTZ(b.TZ); err != nil {
		s.fail(w, r, err)
		return
	}
	run, err := s.Insight.Start(r.Context(), b.TZ, b.Language)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *server) listReports(w http.ResponseWriter, r *http.Request) {
	if s.insightOff(w) {
		return
	}
	list, err := s.Insight.Reports(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, nonNil(list))
}

// getReport serves one report. The id "latest" is passed through; the engine
// resolves it to the newest report.
func (s *server) getReport(w http.ResponseWriter, r *http.Request) {
	if s.insightOff(w) {
		return
	}
	rep, err := s.Insight.Report(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, normalizeReport(rep))
}

// normalizeReport replaces nil slices and maps so the frontend sees [] and {}
// instead of null. Nested slices are cloned before they are filled in, so a
// report the engine keeps is never written to by concurrent requests.
func normalizeReport(rep insight.Report) insight.Report {
	rep.Highlights = nonNil(rep.Highlights)
	rep.Suggestions = nonNil(rep.Suggestions)
	rep.Outcomes = nonNilMap(rep.Outcomes)
	rep.Autonomy.Metrics = nonNil(rep.Autonomy.Metrics)
	rep.Dimensions = nonNil(slices.Clone(rep.Dimensions))
	for i := range rep.Dimensions {
		d := &rep.Dimensions[i]
		d.Metrics = nonNil(d.Metrics)
		d.Behaviors = nonNil(slices.Clone(d.Behaviors))
		for j := range d.Behaviors {
			d.Behaviors[j].Marks = nonNil(d.Behaviors[j].Marks)
		}
	}
	return rep
}
