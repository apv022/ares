package node

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/apv022/ares/internal/record"
	"github.com/apv022/sol/sdk/go/sol"
)

// statusFor maps Ares's error codes (Sol's, plus its own) to HTTP statuses.
func statusFor(code string) int {
	switch code {
	case "bad_request":
		return 400
	case "unauthorized":
		return 401
	case "forbidden":
		return 403
	case "not_found":
		return 404
	case "method_not_allowed":
		return 405
	case "conflict", "stale", "discovery_off":
		return 409
	case "gone":
		return 410
	case "too_large":
		return 413
	case "rate_limited":
		return 429
	case "bad_media":
		return 502
	case "unavailable", "origin_offline":
		return 503
	case "not_implemented":
		return 501
	}
	return 500
}

// asError turns any error into a coded one.
func asError(err error) *sol.Error {
	var e *sol.Error
	if errors.As(err, &e) {
		return e
	}
	switch {
	case errors.Is(err, ErrStale):
		return sol.Errorf("stale", err.Error())
	case errors.Is(err, record.ErrConflict):
		return sol.Errorf("conflict", err.Error())
	case errors.Is(err, record.ErrBadSignature), errors.Is(err, record.ErrInvalid):
		return sol.Errorf("bad_request", err.Error())
	}
	return sol.Errorf("internal", err.Error())
}

func writeErr(w http.ResponseWriter, err error) {
	e := asError(err)
	writeJSONStatus(w, statusFor(e.Code), map[string]any{"error": e})
}

func writeJSON(w http.ResponseWriter, v any) { writeJSONStatus(w, http.StatusOK, v) }

func writeJSONStatus(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
}
