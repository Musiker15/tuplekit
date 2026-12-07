// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/ddl"
	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/sqlgen"
)

// securityReader returns the engine's reader of row-level security and
// client authentication, which only PostgreSQL has.
func securityReader(d driver.Driver) (driver.SecurityReader, error) {
	sr, ok := d.(driver.SecurityReader)
	if !ok {
		return nil, errorf(http.StatusUnprocessableEntity, "not_supported", "row-level security and pg_hba.conf exist on PostgreSQL only")
	}
	return sr, nil
}

// getRowSecurity shows whether row-level security is on for a table and
// lists its policies. Reading needs a role in the table's schema, as its
// structure does; the policies' conditions are part of the structure.
func (a *API) getRowSecurity(w http.ResponseWriter, r *http.Request, rc *Req) error {
	q := r.URL.Query()
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	t, db, err := a.structureTarget(ctx, r, rc, q.Get("database"), q.Get("schema"), authz.Read)
	if err != nil {
		return err
	}
	sr, err := securityReader(t.drv)
	if err != nil {
		return err
	}
	table := q.Get("table")
	if table == "" || len(table) > 128 {
		return invalid("table", "table is required")
	}
	rc.Target += " table:" + table
	name, found, err := t.drv.ResolveTable(ctx, db, t.database, t.schema, table)
	if err != nil {
		return dbError(rc, err)
	}
	if !found {
		return errNotFound
	}
	rs, found, err := sr.RowSecurity(ctx, db, name.Schema, name.Name)
	if err != nil {
		return dbError(rc, err)
	}
	if !found {
		// Views and the like have no row-level security.
		return errNotFound
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":  rs.Enabled,
		"forced":   rs.Forced,
		"policies": rs.Policies,
		"writable": rc.Principal.DataLevel(t.conn.ID, t.database, t.schema) >= authz.Structure,
	})
	return nil
}

type rowSecurityRequest struct {
	Database string `json:"database"`
	Schema   string `json:"schema"`
	Table    string `json:"table"`
	Action   string `json:"action"`
	Policy   string `json:"policy"`
	// Confirm must repeat the table's name on a production connection.
	Confirm     string `json:"confirm"`
	Fingerprint string `json:"fingerprint"`
}

// planRowSecurity checks a change against the table's row-level security
// and builds its statement; the caller closes the plan. Changing needs the
// Developer role on the schema, as other structure changes do.
func (a *API) planRowSecurity(ctx context.Context, r *http.Request, rc *Req, in *rowSecurityRequest) (_ *ddlPlan, err error) {
	t, db, err := a.structureTarget(ctx, r, rc, in.Database, in.Schema, authz.Structure)
	if err != nil {
		return nil, err
	}
	sr, err := securityReader(t.drv)
	if err != nil {
		return nil, err
	}
	if in.Table == "" || len(in.Table) > 128 || len(in.Policy) > 128 {
		return nil, invalid("table", "table and policy are at most 128 bytes")
	}
	switch in.Action {
	case ddl.EnableRowSecurity, ddl.DisableRowSecurity, ddl.ForceRowSecurity, ddl.NoForceRowSecurity, ddl.DropPolicy:
	default:
		return nil, invalid("action", "unknown action")
	}
	rc.Target += " table:" + in.Table + " action:" + in.Action
	if in.Policy != "" {
		rc.Target += " policy:" + in.Policy
	}
	name, found, err := t.drv.ResolveTable(ctx, db, t.database, t.schema, in.Table)
	if err != nil {
		return nil, dbError(rc, err)
	}
	if !found {
		return nil, errNotFound
	}
	p := &ddlPlan{t: t, db: db, table: name.Name}
	if p.conn, err = db.Conn(ctx); err != nil {
		return nil, dbError(rc, err)
	}
	defer func() {
		if err != nil {
			p.close()
		}
	}()
	rs, found, err := sr.RowSecurity(ctx, p.conn, name.Schema, name.Name)
	if err != nil {
		return nil, dbError(rc, err)
	}
	if !found {
		return nil, errNotFound
	}
	change := ddl.RowSecurityChange{Action: in.Action, Schema: name.Schema, Table: name.Name}
	if in.Action == ddl.DropPolicy {
		i := slices.IndexFunc(rs.Policies, func(x driver.Policy) bool { return x.Name == in.Policy })
		if i < 0 {
			return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "unknown_policy", Field: "policy",
				Message: "the table has no policy of this name"}
		}
		change.Policy = rs.Policies[i].Name
	}
	if p.res, err = ddl.WriteRowSecurity(t.drv, change); err != nil {
		return nil, ddlError(err)
	}
	values, err := t.drv.QuoteValues(ctx, p.conn, p.res.Pending)
	if err != nil {
		return nil, dbError(rc, err)
	}
	if p.res, err = ddl.Fill(p.res, values); err != nil {
		return nil, err
	}
	rc.Statement = joinStatements(p.res.Statements)
	p.confirm = t.conn.Environment == data.EnvProduction
	return p, nil
}

func (a *API) postRowSecurityPreview(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in rowSecurityRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	p, err := a.planRowSecurity(ctx, r, rc, &in)
	if err != nil {
		return err
	}
	defer p.close()
	writeJSON(w, http.StatusOK, map[string]any{
		"statements":       p.res.Statements,
		"fingerprint":      sqlgen.Fingerprint(p.res.Statements),
		"confirm_required": p.confirm,
		"destructive":      p.res.Destructive,
		"transactional":    true,
	})
	return nil
}

func (a *API) postRowSecurityApply(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in rowSecurityRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout+ddlTimeout+15*time.Second)
	defer cancel()
	p, err := a.planRowSecurity(ctx, r, rc, &in)
	if err != nil {
		return err
	}
	defer p.close()
	if in.Fingerprint != sqlgen.Fingerprint(p.res.Statements) {
		return errorf(http.StatusConflict, "preview_outdated", "the statements differ from the preview; show the preview again")
	}
	if p.confirm && in.Confirm != p.table {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "confirm_object", Field: "confirm",
			Message: "type the table's name to change it on a production connection"}
	}
	if err := p.t.drv.SessionTimeout(ctx, p.conn, ddlTimeout); err != nil {
		return dbError(rc, err)
	}
	if _, err := runDDL(ctx, p.conn, p.t.drv.DDLCommits(), p.res.Statements); err != nil {
		return dbError(rc, err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// getHBARules lists the rules of pg_hba.conf, which decide who may connect
// to the server from where and how. Reading them needs the role the
// server's settings need.
func (a *API) getHBARules(w http.ResponseWriter, r *http.Request, rc *Req) error {
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	t, _, db, err := a.configTarget(ctx, r, rc, authz.Read)
	if err != nil {
		return err
	}
	sr, err := securityReader(t.drv)
	if err != nil {
		return err
	}
	rules, err := sr.HBARules(ctx, db)
	if errors.Is(err, driver.ErrNoHBAAccess) {
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "rules": []driver.HBARule{}})
		return nil
	}
	if err != nil {
		return dbError(rc, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": true, "rules": rules})
	return nil
}
