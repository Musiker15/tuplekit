// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"time"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/ddl"
	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/sqlgen"
)

// Functions, procedures, triggers, sequences, types, domains and events:
// listed and shown for everyone who can see the schema, dropped with the
// Developer role like a table in the designer.

var objectKinds = map[string]bool{
	driver.KindFunction: true, driver.KindProcedure: true, driver.KindTrigger: true, driver.KindSequence: true,
	driver.KindType: true, driver.KindDomain: true, driver.KindEvent: true, driver.KindView: true,
	driver.KindMaterializedView: true,
}

func (a *API) getSchemaObjects(w http.ResponseWriter, r *http.Request, rc *Req) error {
	t, err := a.resolveTarget(r, rc, true)
	if err != nil {
		return err
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 128 {
		return invalid("q", "search text is too long")
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	db, d, err := a.openDB(ctx, rc, t.conn, t.database)
	if err != nil {
		return dbError(rc, err)
	}
	list, err := d.SchemaObjects(ctx, db, t.database, t.schema, q)
	if err != nil {
		return dbError(rc, err)
	}
	writeJSON(w, http.StatusOK, list)
	return nil
}

type objectRef struct {
	Database  string `json:"database"`
	Schema    string `json:"schema"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Signature string `json:"signature"`
}

func (o objectRef) check() error {
	if !objectKinds[o.Kind] {
		return invalid("kind", "unknown kind of object")
	}
	if o.Name == "" || len(o.Name) > 128 {
		return invalid("name", "name is required")
	}
	if len(o.Signature) > 4000 {
		return invalid("signature", "signature is too long")
	}
	return nil
}

// resolveObject looks up an object as the server stores it.
func resolveObject(ctx context.Context, rc *Req, t *target, db *sql.DB, o objectRef) (driver.ObjectDefinition, error) {
	rc.Target += " " + o.Kind + ":" + o.Name
	if o.Signature != "" {
		// Overloads and same-named PostgreSQL triggers stay apart in the log.
		rc.Target += " (" + o.Signature + ")"
	}
	def, found, err := t.drv.ObjectDefinition(ctx, db, t.database, t.schema, o.Kind, o.Name, o.Signature)
	if err != nil {
		return def, dbError(rc, err)
	}
	if !found {
		return def, errNotFound
	}
	return def, nil
}

func (a *API) getSchemaObject(w http.ResponseWriter, r *http.Request, rc *Req) error {
	q := r.URL.Query()
	o := objectRef{Database: q.Get("database"), Schema: q.Get("schema"), Kind: q.Get("kind"), Name: q.Get("name"), Signature: q.Get("signature")}
	if err := o.check(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	t, db, err := a.structureTarget(ctx, r, rc, o.Database, o.Schema, authz.Read)
	if err != nil {
		return err
	}
	def, err := resolveObject(ctx, rc, t, db, o)
	if err != nil {
		return err
	}
	// The definition editor and the SQL editor need the role on the whole
	// database, on MariaDB on the whole connection.
	sqlEditable := canEditDefinitions(rc, t.drv, t.conn.ID, t.database)
	var source any
	formOK := false // the form can change it
	if fr, ok := t.drv.(driver.DefinitionFormReader); ok && formKind(t.drv, o.Kind) {
		var found bool
		if o.Kind == driver.KindTrigger {
			var s driver.TriggerSource
			s, found, err = fr.TriggerSource(ctx, db, t.schema, def.Object.Table, def.Object.Name)
			source, formOK = s, s.Unsupported == ""
		} else {
			var s driver.RoutineSource
			s, found, err = fr.RoutineSource(ctx, db, t.schema, o.Kind, def.Object.Name, def.Object.Signature)
			source, formOK = s, s.Unsupported == ""
		}
		if err != nil {
			return dbError(rc, err)
		}
		if !found {
			source, formOK = nil, false
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"definition":   def,
		"writable":     rc.Principal.DataLevel(t.conn.ID, t.database, t.schema) >= authz.Structure,
		"editable":     sqlEditable && formOK,
		"sql_editable": sqlEditable,
		"source":       source,
	})
	return nil
}

type dropObjectRequest struct {
	objectRef
	// Confirm must repeat the object name on a production connection.
	Confirm     string `json:"confirm"`
	Fingerprint string `json:"fingerprint"`
}

// planDropObject checks access and builds the DROP statement; the caller
// closes the plan.
func (a *API) planDropObject(ctx context.Context, r *http.Request, rc *Req, in *dropObjectRequest) (*ddlPlan, error) {
	if err := in.check(); err != nil {
		return nil, err
	}
	t, db, err := a.structureTarget(ctx, r, rc, in.Database, in.Schema, authz.Structure)
	if err != nil {
		return nil, err
	}
	def, err := resolveObject(ctx, rc, t, db, in.objectRef)
	if err != nil {
		return nil, err
	}
	p := &ddlPlan{t: t, db: db, table: def.Object.Name}
	if p.res, err = ddl.DropObject(t.drv, t.database, def.Object); err != nil {
		return nil, ddlError(err)
	}
	if p.conn, err = db.Conn(ctx); err != nil {
		return nil, dbError(rc, err)
	}
	values, err := t.drv.QuoteValues(ctx, p.conn, p.res.Pending)
	if err != nil {
		p.close()
		return nil, dbError(rc, err)
	}
	if p.res, err = ddl.Fill(p.res, values); err != nil {
		p.close()
		return nil, err
	}
	rc.Statement = joinStatements(p.res.Statements)
	p.confirm = t.conn.Environment == data.EnvProduction
	return p, nil
}

func (a *API) postDropObjectPreview(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in dropObjectRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	p, err := a.planDropObject(ctx, r, rc, &in)
	if err != nil {
		return err
	}
	defer p.close()
	writeJSON(w, http.StatusOK, map[string]any{
		"statements":       p.res.Statements,
		"fingerprint":      sqlgen.Fingerprint(p.res.Statements),
		"confirm_required": p.confirm,
		"transactional":    !p.t.drv.DDLCommits(),
	})
	return nil
}

func (a *API) postDropObjectApply(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in dropObjectRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout+ddlTimeout+15*time.Second)
	defer cancel()
	p, err := a.planDropObject(ctx, r, rc, &in)
	if err != nil {
		return err
	}
	defer p.close()
	if in.Fingerprint != sqlgen.Fingerprint(p.res.Statements) {
		return errorf(http.StatusConflict, "preview_outdated", "the statements differ from the preview; show the preview again")
	}
	if p.confirm && in.Confirm != p.table {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "confirm_object", Field: "confirm",
			Message: "type the object name to drop it on a production connection"}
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

// objectActionRequest restarts a sequence, switches a MariaDB event on or
// off, or refreshes a PostgreSQL materialized view.
type objectActionRequest struct {
	objectRef
	Action string `json:"action"`
	// Value is the new start of a sequence.
	Value string `json:"value"`
	// Confirm must repeat the object name on a production connection.
	Confirm     string `json:"confirm"`
	Fingerprint string `json:"fingerprint"`
}

// planObjectAction checks access and builds the statement like
// planDropObject; the caller closes the plan.
func (a *API) planObjectAction(ctx context.Context, r *http.Request, rc *Req, in *objectActionRequest) (*ddlPlan, error) {
	if err := in.check(); err != nil {
		return nil, err
	}
	if len(in.Value) > 32 {
		return nil, invalid("value", "value is too long")
	}
	t, db, err := a.structureTarget(ctx, r, rc, in.Database, in.Schema, authz.Structure)
	if err != nil {
		return nil, err
	}
	def, err := resolveObject(ctx, rc, t, db, in.objectRef)
	if err != nil {
		return nil, err
	}
	p := &ddlPlan{t: t, db: db, table: def.Object.Name}
	if p.res, err = ddl.ObjectAction(t.drv, t.database, def, in.Action, in.Value); err != nil {
		return nil, ddlError(err)
	}
	if p.conn, err = db.Conn(ctx); err != nil {
		return nil, dbError(rc, err)
	}
	values, err := t.drv.QuoteValues(ctx, p.conn, p.res.Pending)
	if err != nil {
		p.close()
		return nil, dbError(rc, err)
	}
	if p.res, err = ddl.Fill(p.res, values); err != nil {
		p.close()
		return nil, err
	}
	rc.Statement = joinStatements(p.res.Statements)
	p.confirm = t.conn.Environment == data.EnvProduction
	return p, nil
}

func (a *API) postObjectActionPreview(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in objectActionRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	p, err := a.planObjectAction(ctx, r, rc, &in)
	if err != nil {
		return err
	}
	defer p.close()
	writeJSON(w, http.StatusOK, map[string]any{
		"statements":       p.res.Statements,
		"fingerprint":      sqlgen.Fingerprint(p.res.Statements),
		"confirm_required": p.confirm,
	})
	return nil
}

func (a *API) postObjectActionApply(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in objectActionRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout+ddlTimeout+15*time.Second)
	defer cancel()
	p, err := a.planObjectAction(ctx, r, rc, &in)
	if err != nil {
		return err
	}
	defer p.close()
	if in.Fingerprint != sqlgen.Fingerprint(p.res.Statements) {
		return errorf(http.StatusConflict, "preview_outdated", "the statements differ from the preview; show the preview again")
	}
	if p.confirm && in.Confirm != p.table {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "confirm_object", Field: "confirm",
			Message: "type the object name to change it on a production connection"}
	}
	if err := p.t.drv.SessionTimeout(ctx, p.conn, ddlTimeout); err != nil {
		return dbError(rc, err)
	}
	// One statement, so it needs no transaction of its own.
	if _, err := runDDL(ctx, p.conn, true, p.res.Statements); err != nil {
		return dbError(rc, err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
