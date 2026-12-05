// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/Musiker15/tuplekit/internal/audit"
)

func (a *API) getAudit(w http.ResponseWriter, r *http.Request, _ *Req) error {
	q := r.URL.Query()
	f := audit.Filter{UserID: q.Get("user_id"), Action: q.Get("action"), Result: q.Get("result")}
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			return invalid("before", "before must be a positive number")
		}
		f.BeforeSeq = n
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			return invalid("limit", "limit must be between 1 and 500")
		}
		f.Limit = n
	}
	for name, dst := range map[string]*time.Time{"since": &f.Since, "until": &f.Until} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return invalid(name, "%s must be an RFC 3339 time", name)
			}
			*dst = t
		}
	}
	switch f.Result {
	case "", audit.ResultSuccess, audit.ResultDenied, audit.ResultError:
	default:
		return invalid("result", "result must be success, denied or error")
	}
	entries, err := a.audit.List(r.Context(), f)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, entries)
	return nil
}

func (a *API) getAuditVerify(w http.ResponseWriter, r *http.Request, _ *Req) error {
	res, err := a.audit.Verify(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

func (a *API) getAuditExport(w http.ResponseWriter, r *http.Request, _ *Req) error {
	name := "tuplekit-audit-" + a.now().UTC().Format("20060102-150405") + ".jsonl"
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.WriteHeader(http.StatusOK)
	return a.audit.Export(r.Context(), w)
}
