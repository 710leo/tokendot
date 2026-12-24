package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/710leo/tokendot/internal/changes"
	"github.com/710leo/tokendot/internal/detect"
	"github.com/710leo/tokendot/internal/evals"
	"github.com/710leo/tokendot/internal/store"
)

// Changes is what the API needs of the record of what the user changed.
type Changes interface {
	List(ctx context.Context, q changes.Query) (changes.List, error)
}

const (
	defaultDays = 30
	maxRows     = 1000
)

// queryRoutes answer the general questions of a coding agent: what was used,
// where it went to waste and what changed. They read, except for adopt, which
// notes that the user agreed to act on a finding.
func (s *server) queryRoutes() []route {
	return []route{
		{"GET /api/v1/usage/by", true, s.usageBy},
		{"GET /api/v1/findings/scan", true, s.scanFindings},
		{"POST /api/v1/findings/{id}/adopt", true, s.adoptFinding},
		{"GET /api/v1/changes", true, s.listChanges},
	}
}

// periodFilter is projectFilter with the last days when no period is given.
func (s *server) periodFilter(r *http.Request) (store.Filter, error) {
	f, err := s.projectFilter(r)
	if err != nil {
		return f, err
	}
	days, has, err := intParam(r.URL.Query(), "days")
	if err != nil {
		return f, err
	}
	if !has {
		days = defaultDays
	}
	if days < 1 || days > 3650 {
		return f, badRequest("days must be between 1 and 3650")
	}
	if f.To == 0 {
		f.To = s.Now().UnixMilli() + 1
	}
	if f.From == 0 {
		f.From = max(f.To-1-days*24*time.Hour.Milliseconds(), 1)
	}
	if f.From >= f.To {
		return f, badRequest("from must be less than to")
	}
	return f, nil
}

func (s *server) usageBy(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, err := s.periodFilter(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	uq := store.UsageQuery{Filter: f, By: []string{store.GroupProject, store.GroupModel}}
	if by := q.Get("by"); by != "" {
		uq.By = strings.Split(by, ",")
		for i := range uq.By {
			uq.By[i] = strings.TrimSpace(uq.By[i])
		}
	}
	if uq.Bucket, err = enumParam(q, "bucket", []string{store.BucketHour, store.BucketDay, store.BucketWeek}, false); err != nil {
		s.fail(w, r, err)
		return
	}
	if uq.TZ, err = tzParam(q); err != nil {
		s.fail(w, r, err)
		return
	}
	limit, _, err := intParam(q, "limit")
	if err == nil && (limit < 0 || limit > maxRows) {
		err = badRequest("limit must be between 0 and %d", maxRows)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	uq.Limit = int(limit)
	res, err := s.Store.Usage(r.Context(), uq)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *server) scanFindings(w http.ResponseWriter, r *http.Request) {
	if s.Findings == nil {
		writeError(w, http.StatusNotImplemented, codeNotImplemented, "findings are not available")
		return
	}
	f, err := s.periodFilter(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tz, err := tzParam(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.Findings.Scan(r.Context(), detect.ScanQuery{Query: detect.Query{Now: s.Now().UnixMilli(), TZ: tz}, From: f.From, To: f.To,
		Agent: f.Agent, ProjectID: f.ProjectID})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	res.Signals, res.Clear = nonNil(slices.Clone(res.Signals)), nonNil(res.Clear)
	for i := range res.Signals {
		x := &res.Signals[i]
		x.Params, x.Labels = nonNilMap(x.Params), nonNilMap(x.Labels)
		x.Projects, x.Evidence, x.Weeks = nonNil(x.Projects), nonNil(x.Evidence), nonNil(x.Weeks)
	}
	writeJSON(w, http.StatusOK, res)
}

// adoptFinding is the one step of a finding an agent may take, once the user
// agreed to it: it starts the recheck. Everything else about a finding is
// decided in the interface.
func (s *server) adoptFinding(w http.ResponseWriter, r *http.Request) {
	if s.Findings == nil {
		writeError(w, http.StatusNotImplemented, codeNotImplemented, "findings are not available")
		return
	}
	tz, err := tzParam(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	id := r.PathValue("id")
	res, err := s.Findings.Adopt(r.Context(), id, detect.Query{Now: s.Now().UnixMilli(), TZ: tz})
	if errors.Is(err, detect.ErrDecided) {
		writeError(w, http.StatusConflict, codeDecided, err.Error())
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, f := range normalizeResult(res).Findings {
		if f.ID == id {
			writeJSON(w, http.StatusOK, f)
			return
		}
	}
	s.fail(w, r, errors.New("the adopted finding is not on the page"))
}

func (s *server) listChanges(w http.ResponseWriter, r *http.Request) {
	if s.Changes == nil {
		writeError(w, http.StatusNotImplemented, codeNotImplemented, "changes are not available")
		return
	}
	f, err := s.periodFilter(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list, err := s.Changes.List(r.Context(), changes.Query{From: f.From, To: f.To, Project: f.ProjectID, Agent: f.Agent})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// comparison is a before and after with what else changed meanwhile, which may
// be the real reason of a difference.
type comparison struct {
	evals.BeforeAfter
	Changes []changes.Change `json:"changes"`
	// ProjectChanges counts the changes of single projects' instruction
	// files. They are listed only when one project is asked for.
	ProjectChanges int `json:"project_changes"`
}

func (s *server) evalCompare(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.parseTaskQuery(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	at, has, err := intParam(r.URL.Query(), "at")
	if err == nil && !has {
		err = badRequest("at is required: the time of the change, in unix ms")
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	c, err := s.Evals.Compare(r.Context(), tasks, at)
	if err != nil {
		evalsReply(s, w, r, nil, err)
		return
	}
	out := comparison{BeforeAfter: c, Changes: []changes.Change{}}
	if s.Changes != nil {
		list, err := s.Changes.List(r.Context(), changes.Query{From: c.From, To: c.To, Project: tasks.Project, Agent: tasks.Agent})
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, x := range list.Items {
			if x.ProjectID != 0 && tasks.Project == 0 {
				out.ProjectChanges++
			} else {
				out.Changes = append(out.Changes, x)
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}
