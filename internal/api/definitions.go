// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/ddl"
	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/sqlgen"
)

// The definition editor creates and changes PostgreSQL functions,
// procedures and triggers through forms; the server builds the statement.
// The body of a function is code that can reach any schema, so the editor
// needs the Developer role on the whole database (ADR 0007). Views and
// MariaDB's objects are changed in the SQL editor.

// formKind tells whether the forms can write objects of kind.
func formKind(d driver.Driver, kind string) bool {
	if _, ok := d.(driver.DefinitionFormReader); !ok || d.Engine() != driver.Postgres {
		return false
	}
	return kind == driver.KindFunction || kind == driver.KindProcedure || kind == driver.KindTrigger
}

// canEditDefinitions tells whether the user may run the definition editor
// or the SQL editor's structure changes on a database.
func canEditDefinitions(rc *Req, d driver.Driver, connID, database string) bool {
	return editorLevel(rc.Principal, d, connID, database) >= authz.Structure
}

type definitionRequest struct {
	Database string `json:"database"`
	Schema   string `json:"schema"`
	Kind     string `json:"kind"`
	// Replaces names the object the form changes; empty for a new one.
	Replaces *struct {
		Name      string `json:"name"`
		Signature string `json:"signature"`
	} `json:"replaces"`
	Routine *ddl.Routine `json:"routine"`
	Trigger *ddl.Trigger `json:"trigger"`
	// Confirm must repeat the name of the replaced object on a production
	// connection.
	Confirm     string `json:"confirm"`
	Fingerprint string `json:"fingerprint"`
}

// formTarget checks access for the forms and opens the database.
func (a *API) formTarget(ctx context.Context, r *http.Request, rc *Req, database, schema string) (*target, driver.DefinitionFormReader, *sql.DB, error) {
	t, level, err := a.editorTarget(r, rc, database, schema)
	if err != nil {
		return nil, nil, nil, err
	}
	fr, ok := t.drv.(driver.DefinitionFormReader)
	if !ok || t.drv.Engine() != driver.Postgres {
		return nil, nil, nil, invalid("kind", "the forms write PostgreSQL functions, procedures and triggers only")
	}
	if t.schema == "" {
		return nil, nil, nil, invalid("schema", "schema is required")
	}
	if level < authz.Structure {
		return nil, nil, nil, errForbidden
	}
	db, _, err := a.openDB(ctx, rc, t.conn, t.database)
	if err != nil {
		return nil, nil, nil, dbError(rc, err)
	}
	schemas, err := t.drv.Schemas(ctx, db)
	if err != nil {
		return nil, nil, nil, dbError(rc, err)
	}
	for _, sc := range schemas {
		if sc.Name == t.schema {
			return t, fr, db, nil
		}
	}
	return nil, nil, nil, errNotFound
}

func (a *API) getDefinitionOptions(w http.ResponseWriter, r *http.Request, rc *Req) error {
	q := r.URL.Query()
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	t, fr, db, err := a.formTarget(ctx, r, rc, q.Get("database"), q.Get("schema"))
	if err != nil {
		return err
	}
	languages, err := fr.Languages(ctx, db)
	if err != nil {
		return dbError(rc, err)
	}
	functions, err := fr.TriggerFunctions(ctx, db)
	if err != nil {
		return dbError(rc, err)
	}
	tables, err := t.drv.TableColumns(ctx, db, t.database, t.schema)
	if err != nil {
		return dbError(rc, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"languages": languages, "trigger_functions": functions, "tables": tables,
	})
	return nil
}

// planDefinition checks access and builds the statements of a form; the
// caller closes the plan. The catalog text a change keeps, the quoted
// values and the statement itself all go through one connection with the
// account's own search path, so the server reads the statement the way it
// wrote its parts.
func (a *API) planDefinition(ctx context.Context, r *http.Request, rc *Req, in *definitionRequest) (plan *ddlPlan, err error) {
	t, fr, db, err := a.formTarget(ctx, r, rc, in.Database, in.Schema)
	if err != nil {
		return nil, err
	}
	if !formKind(t.drv, in.Kind) {
		return nil, invalid("kind", "this kind of object cannot be written in the form")
	}
	p := &ddlPlan{t: t, db: db}
	if p.conn, err = db.Conn(ctx); err != nil {
		return nil, dbError(rc, err)
	}
	defer func() {
		if err != nil {
			p.close()
		}
	}()
	var replaces *driver.SchemaObject
	if in.Replaces != nil {
		o := objectRef{Database: in.Database, Schema: t.schema, Kind: in.Kind, Name: in.Replaces.Name, Signature: in.Replaces.Signature}
		if err := o.check(); err != nil {
			return nil, err
		}
		def, err := resolveObject(ctx, rc, t, db, o)
		if err != nil {
			return nil, err
		}
		replaces = &def.Object
	}
	switch in.Kind {
	case driver.KindFunction, driver.KindProcedure:
		if in.Routine == nil {
			return nil, invalid("routine", "routine is required")
		}
		if replaces == nil {
			rc.Target += " " + in.Kind + ":" + in.Routine.Name
		}
		var src *driver.RoutineSource
		if replaces != nil {
			s, found, err := fr.RoutineSource(ctx, p.conn, t.schema, in.Kind, replaces.Name, replaces.Signature)
			if err != nil {
				return nil, dbError(rc, err)
			}
			if !found {
				return nil, errNotFound
			}
			src = &s
		}
		languages, err := fr.Languages(ctx, db)
		if err != nil {
			return nil, dbError(rc, err)
		}
		if p.res, err = ddl.WriteRoutine(t.drv, t.schema, in.Kind, *in.Routine, replaces, src, languages); err != nil {
			return nil, ddlError(err)
		}
	default:
		if in.Trigger == nil {
			return nil, invalid("trigger", "trigger is required")
		}
		table := in.Trigger.Table
		var src *driver.TriggerSource
		if replaces != nil {
			s, found, err := fr.TriggerSource(ctx, p.conn, t.schema, replaces.Table, replaces.Name)
			if err != nil {
				return nil, dbError(rc, err)
			}
			if !found {
				return nil, errNotFound
			}
			src, table = &s, s.Table
		} else {
			rc.Target += " " + in.Kind + ":" + in.Trigger.Name + " table:" + table
		}
		if table == "" || len(table) > 128 {
			return nil, invalid("table", "table is required")
		}
		name, found, err := t.drv.ResolveTable(ctx, db, t.database, t.schema, table)
		if err != nil {
			return nil, dbError(rc, err)
		}
		if !found {
			return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "unknown_table", Field: "table", Message: "the table does not exist"}
		}
		columns, err := t.drv.Columns(ctx, db, name.Database, name.Schema, name.Name)
		if err != nil {
			return nil, dbError(rc, err)
		}
		functions, err := fr.TriggerFunctions(ctx, db)
		if err != nil {
			return nil, dbError(rc, err)
		}
		// The server's function, found by the names in the request. A change
		// may keep the function the trigger has, as the catalog names it.
		var fn *driver.QualifiedName
		for i, f := range functions {
			if f == in.Trigger.Function {
				fn = &functions[i]
				break
			}
		}
		if fn == nil && src != nil && src.Function == in.Trigger.Function {
			fn = &src.Function
		}
		if fn == nil {
			return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "unknown_function", Field: "function",
				Message: "choose a function that returns trigger and takes no arguments"}
		}
		if p.res, err = ddl.WriteTrigger(t.drv, *in.Trigger, name, columns, *fn, replaces, src); err != nil {
			return nil, ddlError(err)
		}
	}
	values, err := t.drv.QuoteValues(ctx, p.conn, p.res.Pending)
	if errors.Is(err, driver.ErrUnknownType) {
		return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "invalid_type", Field: "type", Message: err.Error()}
	}
	if err != nil {
		return nil, dbError(rc, err)
	}
	if p.res, err = ddl.Fill(p.res, values); err != nil {
		return nil, err
	}
	rc.Statement = joinStatements(p.res.Statements)
	if replaces != nil {
		p.table = replaces.Name
		p.confirm = t.conn.Environment == data.EnvProduction
	}
	return p, nil
}

func (a *API) postDefinitionPreview(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in definitionRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	p, err := a.planDefinition(ctx, r, rc, &in)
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

func (a *API) postDefinitionApply(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in definitionRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout+ddlTimeout+15*time.Second)
	defer cancel()
	p, err := a.planDefinition(ctx, r, rc, &in)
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
	if err := runPrepared(ctx, p.conn, p.res.Statements); err != nil {
		return dbError(rc, err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// runPrepared runs the statements in one transaction, each as a prepared
// statement: the server takes exactly one statement from each text, even if
// a value read from the catalog held more.
func runPrepared(ctx context.Context, conn *sql.Conn, stmts []sqlgen.Statement) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, st := range stmts {
		if err := execPrepared(ctx, tx, st.SQL); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func execPrepared(ctx context.Context, tx *sql.Tx, query string) error {
	ps, err := tx.PrepareContext(ctx, query)
	if err != nil {
		return err
	}
	defer func() { _ = ps.Close() }()
	_, err = ps.ExecContext(ctx)
	return err
}
