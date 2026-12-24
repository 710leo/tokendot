package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/710leo/tokendot/internal/evals"
)

// Error codes of the JSON error body.
const (
	codeUnauthorized     = "unauthorized"
	codeForbidden        = "forbidden"
	codeBadRequest       = "bad_request"
	codeNotFound         = "not_found"
	codeMethodNotAllowed = "method_not_allowed"
	codeNotImplemented   = "not_implemented"
	codeUnavailable      = "unavailable"
	codeInternal         = "internal"
	codeNotEnabled       = "not_enabled"
	codeBusy             = "busy"
	// codeConsentRequired: the user has not confirmed where model analysis
	// sends the summaries, or the recipient or scope changed since.
	codeConsentRequired = "consent_required"
	// codeStale: a confirmation or choice refers to something that changed.
	codeStale = "stale"
	// codeInsecureURL: an address that would receive a login token is not
	// HTTPS, so nothing is sent.
	codeInsecureURL = "insecure_url"
	// codeUnconfirmedURL: an address that would receive a login token is not
	// the service's own, and the user has not confirmed it.
	codeUnconfirmedURL = "unconfirmed_url"
	// codeUserOnly: the command line asked for a decision that is the user's.
	codeUserOnly = "user_only"
	// codeBudgetRequired: a run was asked for without a cost cap. The body
	// carries the estimate.
	codeBudgetRequired = "budget_required"
	// codeValidationFailed: a task of the eval set does not pass validation.
	codeValidationFailed = "validation_failed"
	// codeForeignFile: installing the command line would overwrite a file
	// that TokenDot did not make.
	codeForeignFile = "foreign_file"
	// codeDecided: the user already decided about the finding.
	codeDecided = "already_decided"
)

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Estimate comes with budget_required only.
	Estimate *evals.Estimate `json:"estimate,omitempty"`
}

// apiError is an error whose status and message are safe to send as is.
type apiError struct {
	status int
	code   string
	msg    string
}

func (e *apiError) Error() string { return e.msg }

func badRequest(format string, a ...any) error {
	return &apiError{http.StatusBadRequest, codeBadRequest, fmt.Sprintf(format, a...)}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	// Marshal before writing so an encoding failure can still become a 500.
	b, err := json.Marshal(v)
	if err != nil {
		status = http.StatusInternalServerError
		b, _ = json.Marshal(errorBody{errorDetail{Code: codeInternal, Message: "internal error"}})
	}
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	w.Write(append(b, '\n'))
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, errorBody{errorDetail{Code: code, Message: msg}})
}

// fail writes the response for err. Errors the client caused keep their
// message; anything else is logged and reported only as "internal error".
func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apiError
	switch {
	case errors.As(err, &ae):
		writeError(w, ae.status, ae.code, ae.msg)
	case IsBadQuery(err), IsBadRequest(err):
		writeError(w, http.StatusBadRequest, codeBadRequest, err.Error())
	case IsNotFound(err):
		writeError(w, http.StatusNotFound, codeNotFound, err.Error())
	case IsNotEnabled(err):
		writeError(w, http.StatusConflict, codeNotEnabled, err.Error())
	case IsBusy(err):
		writeError(w, http.StatusConflict, codeBusy, err.Error())
	default:
		if r.Context().Err() != nil {
			// The client went away and the store saw the cancellation; nobody
			// reads this response.
			s.Logger.Debug("request canceled", "method", r.Method, "path", r.URL.Path, "err", err)
		} else {
			s.Logger.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		}
		writeError(w, http.StatusInternalServerError, codeInternal, "internal error")
	}
}

// decodeBody reads exactly one JSON value from the request body into v.
func decodeBody(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	err := dec.Decode(v)
	if err == nil {
		if dec.Decode(&struct{}{}) != io.EOF {
			err = errors.New("trailing data after the JSON value")
		}
	}
	var tooLarge *http.MaxBytesError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &tooLarge):
		return badRequest("request body is larger than %d KB", maxBody>>10)
	case errors.Is(err, io.EOF):
		return badRequest("request body is empty")
	default:
		return badRequest("invalid JSON body: %v", err)
	}
}

// nonNil makes a nil slice encode as [] rather than null, so the frontend
// never has to guard list fields.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
