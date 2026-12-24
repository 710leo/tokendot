// Package api serves TokenDot's JSON API, the server-sent event stream and the
// built web interface over local HTTP.
package api

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/710leo/tokendot/internal/adapter/claudecode"
	"github.com/710leo/tokendot/internal/adapter/kimicode"
	"github.com/710leo/tokendot/internal/agentkit"
	"github.com/710leo/tokendot/internal/codexreset"
	"github.com/710leo/tokendot/internal/evals"
	"github.com/710leo/tokendot/internal/geminireset"
	"github.com/710leo/tokendot/internal/ingest"
	"github.com/710leo/tokendot/internal/pricing"
	"github.com/710leo/tokendot/internal/store"
	"github.com/710leo/tokendot/internal/update"
)

// Ingest is what the API needs from the ingest service.
type Ingest interface {
	Progress() ingest.Progress
	// Subscribe returns a channel of events and a function that ends the
	// subscription. The service may close the channel when it stops.
	Subscribe() (<-chan ingest.Event, func())
}

// Deps are the handler's collaborators and settings.
type Deps struct {
	Store store.API
	// Ingest may be nil: status then reports an idle zero Progress and
	// /events sends that progress once, then only keep-alives.
	Ingest Ingest
	// Prices may be nil: GET /pricing then returns an empty list and pricing
	// writes return 503.
	Prices  *pricing.Table
	Version string
	DBPath  string
	// Token is the access token. Required.
	Token string
	// CLIToken is the command line's own token. It opens only the endpoints
	// marked for the command line, so that a coding agent cannot take the
	// decisions that are the user's. Empty turns command line access off.
	CLIToken string
	// Static is the built web interface. Nil serves a short placeholder page.
	Static fs.FS
	// RefreshPrices downloads a new built-in price list and installs it. Nil
	// makes POST /pricing/refresh return 501.
	RefreshPrices func(ctx context.Context) error
	// RefreshAgyLimits fetches quota through the local Antigravity CLI.
	RefreshAgyLimits func(ctx context.Context) error
	// RefreshKimiLimits fetches quota from Kimi Code's usage endpoint, url,
	// using local credentials. It runs only while the kimi_quota_query
	// setting is "true", and for an address other than Kimi's own only once
	// the user confirmed that address.
	RefreshKimiLimits func(ctx context.Context, url string) error
	// KimiQuotaSource reports what a Kimi Code quota query reads and where it
	// sends the token. Nil makes GET /limits/kimi-code/source return 501.
	KimiQuotaSource func() kimicode.QuotaSource
	// CodexResetForecast returns the cached Codex global reset forecast from codex-reset.com.
	CodexResetForecast func(ctx context.Context, tz, lang string) codexreset.Forecast
	// GeminiResetStatus returns the cached public Antigravity reset notices from NextReset.
	GeminiResetStatus func(ctx context.Context) geminireset.Status
	// UpdateStatus tells whether a newer release exists, asking GitHub when a
	// check is due. It runs only while the update_check setting is on; nil
	// makes GET /update report "unknown".
	UpdateStatus func(ctx context.Context) update.Status
	UpdateNotes  func(ctx context.Context, version string) update.Notes
	// Findings is the detection engine. Nil makes the findings endpoints
	// return 501.
	Findings Findings
	// Insight is the model analysis engine. Nil makes the insight and report
	// endpoints return 501 and leaves /events with ingest events only.
	Insight Insight
	// Evals keeps and runs the eval sets. Nil makes its endpoints return 501.
	Evals *evals.Engine
	// Changes lists when instruction files and default models changed. Nil
	// makes GET /changes return 501.
	Changes Changes
	// Kit installs the command line and the Skill for coding agents. Nil
	// makes its endpoints return 501.
	Kit *agentkit.Kit
	// Statusline reports on the Claude Code status line snapshot. Nil leaves
	// it out of GET /status.
	Statusline func(ctx context.Context) claudecode.StatuslineState
	Now        func() time.Time // default time.Now
	Logger     *slog.Logger     // default slog.Default()

	// keepAlive is the interval of SSE comment lines; tests shorten it.
	keepAlive time.Duration
}

// IsBadQuery, IsBadRequest, IsNotFound, IsNotEnabled and IsBusy classify
// errors from the store and the engines so that they become 400, 400, 404,
// 409 not_enabled and 409 busy instead of 500.
// They live here rather than as direct references to the sentinel errors so
// this package does not depend on when those are added. The caller wires them
// up once at startup, before serving:
//
//	api.IsBadQuery = func(err error) bool { return errors.Is(err, store.ErrBadQuery) }
//	api.IsBadRequest = func(err error) bool { return errors.Is(err, detect.ErrBadRequest) }
//	api.IsNotFound = func(err error) bool { return errors.Is(err, store.ErrNotFound) }
//	api.IsNotEnabled = func(err error) bool { return errors.Is(err, insight.ErrNotEnabled) }
//	api.IsBusy = func(err error) bool { return errors.Is(err, insight.ErrBusy) }
//
// IsNotFound should match the not-found errors of every engine it serves
// (store, detect, insight), for example by combining several errors.Is calls.
//
// The error's message is shown to the client for these classes, so the
// errors should be wrapped with text meant for users.
var (
	IsBadQuery   = func(error) bool { return false }
	IsBadRequest = func(error) bool { return false }
	IsNotFound   = func(error) bool { return false }
	IsNotEnabled = func(error) bool { return false }
	IsBusy       = func(error) bool { return false }
)

// maxBody limits request bodies; the largest legitimate body is a settings
// object of a few hundred bytes.
const maxBody = 64 << 10

const defaultKeepAlive = 20 * time.Second

type server struct {
	Deps
	// priceMu serializes pricing writes. Reprice rewrites every request's cost
	// and can take seconds; two at once would only fight over the write
	// connection, and interleaved override reloads could install a stale set.
	priceMu sync.Mutex
	// The main window and tray can both ask for quota during an active refresh.
	agyLimits  limitRefresher
	kimiLimits limitRefresher
}

// route is an endpoint with who may use it.
type route struct {
	pattern string
	cli     bool // open to the command line's token too
	handler http.HandlerFunc
}

// New returns the handler for the whole local server: the API under /api/v1,
// the event stream and the static interface, all behind the token check.
//
// GET /api/v1/events streams until the client disconnects, the ingest service
// closes its channel, or the request context ends. http.Server.Shutdown does
// not cancel the contexts of active requests, so the server should set
// BaseContext to a context it cancels when shutting down.
func New(d Deps) http.Handler {
	if d.Token == "" {
		// An empty token would match an empty cookie in constant-time compare.
		panic("api: Deps.Token is required")
	}
	if d.Store == nil {
		panic("api: Deps.Store is required")
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.keepAlive <= 0 {
		d.keepAlive = defaultKeepAlive
	}
	s := &server{Deps: d}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/status", s.status)
	mux.HandleFunc("GET /api/v1/today", s.today)
	mux.HandleFunc("GET /api/v1/usage/summary", s.summary)
	mux.HandleFunc("GET /api/v1/usage/series", s.series)
	mux.HandleFunc("GET /api/v1/usage/table", s.table)
	mux.HandleFunc("GET /api/v1/stats/heads", s.statsHeads)
	mux.HandleFunc("GET /api/v1/stats/cache", s.statsCache)
	mux.HandleFunc("GET /api/v1/stats/context", s.statsContext)
	mux.HandleFunc("GET /api/v1/stats/upload", s.statsUpload)
	mux.HandleFunc("GET /api/v1/stats/models", s.statsModels)
	mux.HandleFunc("GET /api/v1/stats/tools", s.statsTools)
	mux.HandleFunc("GET /api/v1/stats/turns", s.statsTurns)
	mux.HandleFunc("GET /api/v1/stats/errors", s.statsErrors)
	mux.HandleFunc("GET /api/v1/stats/habits", s.statsHabits)
	mux.HandleFunc("GET /api/v1/stats/limits", s.statsLimits)
	mux.HandleFunc("GET /api/v1/stats/limit-yield", s.statsLimitYield)
	mux.HandleFunc("POST /api/v1/limits/agy/refresh", s.refreshAgyLimits)
	mux.HandleFunc("POST /api/v1/limits/kimi-code/refresh", s.refreshKimiLimits)
	mux.HandleFunc("GET /api/v1/limits/kimi-code/source", s.kimiQuotaSource)
	mux.HandleFunc("POST /api/v1/limits/kimi-code/confirm", s.confirmKimiURL)
	mux.HandleFunc("GET /api/v1/codex/reset-forecast", s.codexResetForecast)
	mux.HandleFunc("GET /api/v1/gemini/reset-status", s.geminiResetStatus)
	mux.HandleFunc("GET /api/v1/update", s.updateStatus)
	mux.HandleFunc("GET /api/v1/update/notes", s.updateNotes)
	mux.HandleFunc("GET /api/v1/usage/spans", s.spans)
	mux.HandleFunc("GET /api/v1/usage/spans/series", s.spanSeries)
	mux.HandleFunc("GET /api/v1/spans", s.turnSpans)
	mux.HandleFunc("GET /api/v1/content/turns", s.turnTexts)
	mux.HandleFunc("GET /api/v1/content/span", s.spanText)
	mux.HandleFunc("GET /api/v1/errors", s.errorGroups)
	mux.HandleFunc("GET /api/v1/errors/spans", s.errorSpans)
	mux.HandleFunc("GET /api/v1/sessions", s.sessions)
	// Session IDs contain ':' and '/', so the wildcard takes the whole rest.
	mux.HandleFunc("GET /api/v1/sessions/{id...}", s.session)
	mux.HandleFunc("GET /api/v1/projects", s.projects)
	mux.HandleFunc("GET /api/v1/models", s.models)
	mux.HandleFunc("GET /api/v1/reconcile", s.reconcile)
	mux.HandleFunc("GET /api/v1/pricing", s.listPrices)
	mux.HandleFunc("POST /api/v1/pricing/refresh", s.refreshPricing)
	mux.HandleFunc("PUT /api/v1/pricing/{model...}", s.putPrice)
	mux.HandleFunc("DELETE /api/v1/pricing/{model...}", s.deletePrice)
	mux.HandleFunc("GET /api/v1/settings", s.getSettings)
	mux.HandleFunc("PUT /api/v1/settings", s.putSettings)
	mux.HandleFunc("GET /api/v1/events", s.events)
	mux.HandleFunc("GET /api/v1/findings", s.findings)
	mux.HandleFunc("POST /api/v1/findings/{id}/state", s.setFindingState)
	mux.HandleFunc("GET /api/v1/insight/status", s.insightStatus)
	mux.HandleFunc("GET /api/v1/insight/preview", s.insightPreview)
	mux.HandleFunc("POST /api/v1/insight/cancel", s.insightCancel)
	mux.HandleFunc("POST /api/v1/insight/consent", s.insightConsent)
	mux.HandleFunc("DELETE /api/v1/insight/data", s.deleteInsightData)
	mux.HandleFunc("POST /api/v1/reports", s.startReport)
	mux.HandleFunc("GET /api/v1/reports", s.listReports)
	mux.HandleFunc("GET /api/v1/reports/{id}", s.getReport)
	cli := map[string]bool{}
	engine := func(on bool, list []route) {
		for _, rt := range list {
			h := rt.handler
			if !on {
				h = func(w http.ResponseWriter, r *http.Request) {
					writeError(w, http.StatusNotImplemented, codeNotImplemented, "not available")
				}
			}
			mux.HandleFunc(rt.pattern, h)
			cli[rt.pattern] = rt.cli
		}
	}
	engine(true, s.queryRoutes())
	engine(d.Evals != nil, s.evalRoutes())
	engine(d.Kit != nil, s.kitRoutes())
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, codeNotFound, "no such endpoint")
	})
	// "/" rather than "GET /": the latter would conflict with "/api/" in the
	// mux's precedence rules. The handler checks the method itself.
	mux.HandleFunc("/", s.static)

	var h http.Handler = mux
	h = limitBody(h)
	h = s.auth(h, func(r *http.Request) bool {
		_, pattern := mux.Handler(r)
		return cli[pattern]
	})
	h = localOnly(h)
	h = s.recoverPanics(h)
	return h
}
