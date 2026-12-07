// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/ddl"
	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/sqlgen"
)

// extensionTarget checks access to the extensions of a database. Reading
// needs a role in the database; changing needs the Developer role on the
// whole database, because an extension puts objects into schemas and its
// scripts run with the rights of the connection's account.
func (a *API) extensionTarget(r *http.Request, rc *Req, database string) (*target, driver.ExtensionReader, error) {
	c, err := a.visibleConnection(r, rc)
	if err != nil {
		return nil, nil, err
	}
	d, ok := driver.Get(driver.Engine(c.Engine))
	if !ok {
		return nil, nil, errNotFound
	}
	if database == "" || len(database) > 128 {
		return nil, nil, invalid("database", "database is required")
	}
	rc.Target = "connection:" + c.Name + " database:" + database
	if !rc.Principal.CanSeeDatabase(c.ID, database) {
		return nil, nil, errNotFound
	}
	er, ok := d.(driver.ExtensionReader)
	if !ok {
		return nil, nil, errorf(http.StatusUnprocessableEntity, "not_supported", "extensions exist on PostgreSQL only")
	}
	return &target{conn: c, drv: d, database: database}, er, nil
}

func canChangeExtensions(rc *Req, connID, database string) bool {
	return rc.Principal.DataLevel(connID, database, "") >= authz.Structure
}

func (a *API) getExtensions(w http.ResponseWriter, r *http.Request, rc *Req) error {
	t, er, err := a.extensionTarget(r, rc, r.URL.Query().Get("database"))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	db, _, err := a.openDB(ctx, rc, t.conn, t.database)
	if err != nil {
		return dbError(rc, err)
	}
	list, err := er.Extensions(ctx, db)
	if err != nil {
		return dbError(rc, err)
	}
	// The schema of an installed extension is only named to users who may
	// see it.
	for i := range list {
		if list[i].Schema != "" && !rc.Principal.CanSeeSchema(t.conn.ID, t.database, list[i].Schema) {
			list[i].Schema = ""
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"writable":   canChangeExtensions(rc, t.conn.ID, t.database),
		"extensions": list,
	})
	return nil
}

type extensionRequest struct {
	Database string `json:"database"`
	ddl.ExtensionChange
	// Confirm must repeat the extension's name on a production connection.
	Confirm     string `json:"confirm"`
	Fingerprint string `json:"fingerprint"`
}

// planExtension checks the change against the server's catalog and builds
// its statement; the caller closes the plan.
func (a *API) planExtension(ctx context.Context, r *http.Request, rc *Req, in *extensionRequest) (p *ddlPlan, err error) {
	t, er, err := a.extensionTarget(r, rc, in.Database)
	if err != nil {
		return nil, err
	}
	if len(in.Name) > 128 || len(in.Schema) > 128 || len(in.Version) > 128 {
		return nil, invalid("name", "name, schema and version are at most 128 bytes")
	}
	rc.Target += " extension:" + in.Name
	if !canChangeExtensions(rc, t.conn.ID, t.database) {
		return nil, errForbidden
	}
	db, _, err := a.openDB(ctx, rc, t.conn, t.database)
	if err != nil {
		return nil, dbError(rc, err)
	}
	p = &ddlPlan{t: t, db: db, table: in.Name}
	if p.conn, err = db.Conn(ctx); err != nil {
		return nil, dbError(rc, err)
	}
	// The named result is nil on an error return, so close the plan
	// through its own variable.
	plan := p
	defer func() {
		if err != nil {
			plan.close()
		}
	}()
	list, err := er.Extensions(ctx, p.conn)
	if err != nil {
		return nil, dbError(rc, err)
	}
	i := slices.IndexFunc(list, func(x driver.Extension) bool { return x.Name == in.Name })
	if i < 0 {
		return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "unknown_extension", Field: "name",
			Message: "the server does not offer this extension"}
	}
	x := list[i]
	change := in.ExtensionChange
	switch change.Action {
	case ddl.InstallExtension:
		if x.Installed != "" {
			return nil, errorf(http.StatusConflict, "extension_installed", "the extension is installed already")
		}
		if change.Version != "" && !slices.Contains(x.Versions, change.Version) {
			return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "unknown_version", Field: "version",
				Message: "the server does not offer this version"}
		}
		if change.Schema != "" {
			// The role on the whole database covers every schema in it.
			name, found, err := t.drv.ResolveSchema(ctx, db, t.database, change.Schema)
			if err != nil {
				return nil, dbError(rc, err)
			}
			if !found {
				return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "unknown_schema", Field: "schema",
					Message: "the schema does not exist"}
			}
			change.Schema = name.Schema
		}
	case ddl.UpdateExtension:
		if x.Installed == "" {
			return nil, errorf(http.StatusConflict, "extension_not_installed", "the extension is not installed")
		}
		if !slices.Contains(x.Updates, change.Version) {
			return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "unknown_version", Field: "version",
				Message: "the installed version cannot be updated to this version"}
		}
		change.Schema, change.Cascade = "", false
	case ddl.RemoveExtension:
		if x.Installed == "" {
			return nil, errorf(http.StatusConflict, "extension_not_installed", "the extension is not installed")
		}
		change.Schema, change.Version, change.Cascade = "", "", false
	}
	change.Name = x.Name
	if p.res, err = ddl.WriteExtension(t.drv, change); err != nil {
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

func (a *API) postExtensionPreview(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in extensionRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	p, err := a.planExtension(ctx, r, rc, &in)
	if err != nil {
		return err
	}
	defer p.close()
	writeJSON(w, http.StatusOK, map[string]any{
		"statements":       p.res.Statements,
		"fingerprint":      sqlgen.Fingerprint(p.res.Statements),
		"confirm_required": p.confirm,
		"transactional":    true,
	})
	return nil
}

func (a *API) postExtensionApply(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in extensionRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout+ddlTimeout+15*time.Second)
	defer cancel()
	p, err := a.planExtension(ctx, r, rc, &in)
	if err != nil {
		return err
	}
	defer p.close()
	if in.Fingerprint != sqlgen.Fingerprint(p.res.Statements) {
		return errorf(http.StatusConflict, "preview_outdated", "the statements differ from the preview; show the preview again")
	}
	if p.confirm && in.Confirm != p.table {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "confirm_object", Field: "confirm",
			Message: "type the extension's name to change it on a production connection"}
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
