package api

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/710leo/tokendot/internal/evals"
	"github.com/710leo/tokendot/internal/model"
	"github.com/710leo/tokendot/internal/store"
)

// Validation here is only what is cheap and gives a clearer message than the
// store would; anything deeper is the store's job (it answers ErrBadQuery).

const (
	defaultLimit = 50
	maxLimit     = 200
)

var (
	agents   = []string{model.AgentClaudeCode, model.AgentCodex, model.AgentAgy, model.AgentKimiCode, model.AgentOpenCode, model.AgentDsh}
	origins  = []string{string(model.OriginHuman), string(model.OriginAutomation), string(model.OriginSubagent), string(model.OriginTokenDot)}
	measures = []string{
		store.MeasureCost, store.MeasureTokens, store.MeasureRequests, store.MeasureErrors,
		store.MeasureAPIErrors, store.MeasureToolFailures, store.MeasureTurnP50, store.MeasureTTFTP50,
	}
	groups = []string{
		store.GroupModel, store.GroupAgent, store.GroupProject, store.GroupOrigin, store.GroupKind,
		store.GroupTokenType, store.GroupEffort,
	}
	buckets    = []string{store.Bucket5Min, store.Bucket15Min, store.BucketHour, store.BucketDay, store.BucketWeek}
	spanLevels = []string{store.SpanByType, store.SpanByName}
	spanStats  = []string{store.StatP50, store.StatP90, store.StatP99}
	tokenTypes = []string{store.TokenInput, store.TokenOutput, store.TokenCacheRead, store.TokenCacheWrite}
)

// parseFilter reads the common filter parameters. With requireRange, from and
// to must both be present; otherwise an absent bound stays 0, which the store
// reads as unbounded.
func parseFilter(q url.Values, requireRange bool) (store.Filter, error) {
	var f store.Filter
	from, hasFrom, err := intParam(q, "from")
	if err != nil {
		return f, err
	}
	to, hasTo, err := intParam(q, "to")
	if err != nil {
		return f, err
	}
	if requireRange && !hasFrom {
		return f, badRequest("from is required")
	}
	if requireRange && !hasTo {
		return f, badRequest("to is required")
	}
	if hasFrom && from < 0 {
		return f, badRequest("from must not be negative")
	}
	if hasTo && to < 0 {
		return f, badRequest("to must not be negative")
	}
	if hasFrom && hasTo && from >= to {
		return f, badRequest("from must be less than to")
	}
	f.From, f.To = from, to

	if f.Agent, err = enumParam(q, "agent", agents, false); err != nil {
		return f, err
	}
	if f.Origin, err = enumParam(q, "origin", origins, false); err != nil {
		return f, err
	}
	f.Model = q.Get("model")
	id, _, err := intParam(q, "project_id")
	if err != nil {
		return f, err
	}
	if id < 0 {
		return f, badRequest("project_id must not be negative")
	}
	f.ProjectID = id
	return f, nil
}

func parseSeriesQuery(q url.Values) (store.SeriesQuery, error) {
	var sq store.SeriesQuery
	var err error
	if sq.Filter, err = parseFilter(q, true); err != nil {
		return sq, err
	}
	if sq.Measure, err = enumParam(q, "measure", measures, true); err != nil {
		return sq, err
	}
	if sq.Group, err = enumParam(q, "group", groups, true); err != nil {
		return sq, err
	}
	if sq.Bucket, err = enumParam(q, "bucket", buckets, true); err != nil {
		return sq, err
	}
	if sq.TokenType, err = enumParam(q, "token_type", tokenTypes, false); err != nil {
		return sq, err
	}
	if sq.TZ, err = tzParam(q); err != nil {
		return sq, err
	}
	return sq, nil
}

func parseTableQuery(q url.Values) (store.TableQuery, error) {
	var tq store.TableQuery
	var err error
	if tq.Filter, err = parseFilter(q, true); err != nil {
		return tq, err
	}
	if tq.Group, err = enumParam(q, "group", groups, true); err != nil {
		return tq, err
	}
	return tq, nil
}

// parseStatsQuery reads the parameters of the statistics blocks with a chart:
// the filter with its range, the bucket and the time zone.
func parseStatsQuery(q url.Values) (store.StatsQuery, error) {
	var sq store.StatsQuery
	var err error
	if sq.Filter, err = parseFilter(q, true); err != nil {
		return sq, err
	}
	if sq.Bucket, err = enumParam(q, "bucket", buckets, true); err != nil {
		return sq, err
	}
	if sq.TZ, err = tzParam(q); err != nil {
		return sq, err
	}
	return sq, nil
}

func parseSpanQuery(q url.Values) (store.SpanQuery, error) {
	var sq store.SpanQuery
	var err error
	if sq.Filter, err = parseFilter(q, true); err != nil {
		return sq, err
	}
	if sq.By, err = enumParam(q, "by", spanLevels, true); err != nil {
		return sq, err
	}
	return sq, nil
}

func parseSpanSeriesQuery(q url.Values) (store.SpanSeriesQuery, error) {
	var sq store.SpanSeriesQuery
	var err error
	if sq.Filter, err = parseFilter(q, true); err != nil {
		return sq, err
	}
	if sq.By, err = enumParam(q, "by", spanLevels, true); err != nil {
		return sq, err
	}
	if sq.Stat, err = enumParam(q, "stat", spanStats, true); err != nil {
		return sq, err
	}
	if sq.Bucket, err = enumParam(q, "bucket", buckets, true); err != nil {
		return sq, err
	}
	if sq.TZ, err = tzParam(q); err != nil {
		return sq, err
	}
	return sq, nil
}

func parseSessionQuery(q url.Values) (store.SessionQuery, error) {
	var sq store.SessionQuery
	var err error
	if sq.Filter, err = parseFilter(q, true); err != nil {
		return sq, err
	}
	limit, has, err := intParam(q, "limit")
	if err != nil {
		return sq, err
	}
	switch {
	case !has:
		limit = defaultLimit
	case limit < 1 || limit > maxLimit:
		return sq, badRequest("limit must be between 1 and %d", maxLimit)
	}
	sq.Limit = int(limit)
	sq.Cursor = q.Get("cursor")
	switch q.Get("active") {
	case "", "0":
	case "1":
		sq.Active = true
	default:
		return sq, badRequest("active must be 0 or 1")
	}
	return sq, nil
}

// parseTaskQuery reads which of the user's tasks are meant.
func (s *server) parseTaskQuery(r *http.Request) (evals.Query, error) {
	var out evals.Query
	q := r.URL.Query()
	days, _, err := intParam(q, "days")
	if err != nil {
		return out, err
	}
	f, err := s.projectFilter(r)
	if err != nil {
		return out, err
	}
	return evals.Query{From: f.From, To: f.To, Days: int(days), Project: f.ProjectID, Agent: f.Agent, Model: f.Model,
		Language: q.Get("language"), Size: q.Get("size")}, nil
}

// projectFilter is parseFilter that also takes the project by its name or
// path in the parameter project, which is what a person or an agent knows.
func (s *server) projectFilter(r *http.Request) (store.Filter, error) {
	q := r.URL.Query()
	f, err := parseFilter(q, false)
	name := strings.TrimSpace(q.Get("project"))
	if err != nil || name == "" || f.ProjectID != 0 {
		return f, err
	}
	list, err := s.Store.Projects(r.Context())
	if err != nil {
		return f, err
	}
	var found []store.Project
	for _, p := range list {
		if p.Root == name || strconv.FormatInt(p.ID, 10) == name {
			found = []store.Project{p}
			break
		}
		if strings.EqualFold(p.Name, name) {
			found = append(found, p)
		}
	}
	switch len(found) {
	case 0:
		return f, badRequest("no project is called %q", name)
	case 1:
		f.ProjectID = found[0].ID
		return f, nil
	}
	var names []string
	for _, p := range found {
		names = append(names, fmt.Sprintf("%d (%s)", p.ID, p.Root))
	}
	return f, badRequest("%d projects are called %q; use the number of one: %s", len(found), name, strings.Join(names, ", "))
}

// intParam reads an integer parameter. An empty value counts as absent.
func intParam(q url.Values, name string) (v int64, present bool, err error) {
	s := q.Get(name)
	if s == "" {
		return 0, false, nil
	}
	v, err = strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, true, badRequest("%s must be an integer", name)
	}
	return v, true, nil
}

func enumParam(q url.Values, name string, allowed []string, required bool) (string, error) {
	return enumValue(name, q.Get(name), allowed, required)
}

// enumValue checks that v, named name in messages, is one of allowed.
func enumValue(name, v string, allowed []string, required bool) (string, error) {
	if v == "" {
		if required {
			return "", badRequest("%s is required (one of %s)", name, strings.Join(allowed, ", "))
		}
		return "", nil
	}
	if !slices.Contains(allowed, v) {
		return "", badRequest("%s must be one of %s", name, strings.Join(allowed, ", "))
	}
	return v, nil
}

// tzParam checks that tz names a zone this process can load. The store loads
// it again; checking here turns a typo into a 400 that names the parameter.
func tzParam(q url.Values) (string, error) {
	tz := q.Get("tz")
	return tz, checkTZ(tz)
}

// checkTZ accepts an empty zone (UTC) or one this process can load.
func checkTZ(tz string) error {
	if tz == "" {
		return nil
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return badRequest("tz must be an IANA time zone name")
	}
	return nil
}
