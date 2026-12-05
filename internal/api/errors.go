// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Error is returned by handlers. The code is stable and translated by the
// interface; the message is an English fallback for logs and API clients.
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func errorf(status int, code, format string, args ...any) *Error {
	return &Error{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

func invalid(field, format string, args ...any) *Error {
	return &Error{Status: http.StatusUnprocessableEntity, Code: "validation_failed", Field: field, Message: fmt.Sprintf(format, args...)}
}

// Common errors.
var (
	errUnauthorized   = errorf(http.StatusUnauthorized, "unauthorized", "sign in first")
	errForbidden      = errorf(http.StatusForbidden, "forbidden", "you do not have permission for this action")
	errNotFound       = errorf(http.StatusNotFound, "not_found", "not found")
	errCSRF           = errorf(http.StatusForbidden, "csrf_failed", "the request did not come from this site")
	errReauth         = errorf(http.StatusForbidden, "reauth_required", "confirm with your passkey or a TOTP code first")
	errMFARequired    = errorf(http.StatusForbidden, "mfa_required", "confirm the sign-in with your second factor first")
	errMFASetup       = errorf(http.StatusForbidden, "mfa_setup_required", "set up a passkey or TOTP first")
	errInvalidCreds   = errorf(http.StatusUnauthorized, "invalid_credentials", "user name or password is wrong")
	errInternal       = errorf(http.StatusInternalServerError, "internal", "internal error")
	errMethodNotFound = errorf(http.StatusNotFound, "not_found", "no such endpoint")
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeError(w http.ResponseWriter, e *Error) {
	writeJSON(w, e.Status, map[string]*Error{"error": e})
}

const maxBody = 1 << 20

// decode reads a JSON body into v and rejects unknown fields.
func decode(r *http.Request, v any) error {
	ct := r.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "application/json") {
		return errorf(http.StatusUnsupportedMediaType, "bad_request", "expected Content-Type application/json")
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errorf(http.StatusBadRequest, "invalid_json", "request body is not valid: %v", err)
	}
	if dec.More() {
		return errorf(http.StatusBadRequest, "invalid_json", "request body has trailing data")
	}
	return nil
}

func asAPIError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return nil
}
