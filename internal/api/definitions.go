// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/sqlexec"
	"github.com/Musiker15/tuplekit/internal/sqlgen"
)

// The definition editor creates and changes views, functions, procedures,
// triggers and events with a CREATE statement the user writes. Like free SQL
// in the editor, the statement can name any schema, so it needs the
// Developer role on the whole database (ADR 0007).

// editableKinds can be written in the definition editor; events exist on
// MariaDB only.
func editableKind(d driver.Driver, kind string) bool {
	switch kind {
	case driver.KindView, driver.KindFunction, driver.KindProcedure, driver.KindTrigger:
		return true
	case driver.KindEvent:
		return d.Engine() == driver.MariaDB
	}
	return false
}

// canEditDefinitions tells whether the user may run the definition editor
// on a database.
func canEditDefinitions(rc *Req, connID, database string) bool {
	return rc.Principal.DataLevel(connID, database, "") >= authz.Structure
}

type definitionRequest struct {
	Database string `json:"database"`
	Schema   string `json:"schema"`
	Kind     string `json:"kind"`
	SQL      string `json:"sql"`
	// Replaces names the object the statement changes; empty for a new one.
	Replaces *struct {
		Name      string `json:"name"`
		Signature string `json:"signature"`
	} `json:"replaces"`
	// Confirm must repeat the name of the replaced object on a production
	// connection.
	Confirm     string `json:"confirm"`
	Fingerprint string `json:"fingerprint"`
}

type definitionPlan struct {
	t        *target
	db       *sql.DB
	sql      string
	replaces *driver.SchemaObject // the replaced object, as the server stores it
	confirm  bool
	// scope is what else decides where the statement runs; the fingerprint
	// covers it, so a preview cannot be applied to another schema or object.
	scope []any
}

func (p *definitionPlan) statements() []sqlgen.Statement {
	return []sqlgen.Statement{{SQL: p.sql, Params: []any{}}}
}

func (p *definitionPlan) fingerprint() string {
	return sqlgen.Fingerprint(append(p.statements(), sqlgen.Statement{SQL: "", Params: p.scope}))
}

// trimStatement drops the semicolon and blank space at the end: the server
// gets exactly one statement without a terminator.
func trimStatement(s string) string {
	return strings.TrimRight(s, " \t\r\n;")
}

// sameObject tells whether the name in a statement is the replaced object.
// The qualifier, if any, must be its schema (PostgreSQL) or database
// (MariaDB). MariaDB compares routine and event names without case, like
// the server; trigger and view names are compared exactly. A PostgreSQL
// trigger must also be on the same table.
func sameObject(t *target, def sqlexec.Definition, o driver.SchemaObject) bool {
	place := t.schema
	if t.drv.Engine() == driver.MariaDB {
		place = t.database
	}
	if def.Name == "" || (def.Schema != "" && def.Schema != place) {
		return false
	}
	if t.drv.Engine() == driver.MariaDB {
		if o.Kind == driver.KindView || o.Kind == driver.KindTrigger {
			return def.Name == o.Name
		}
		// Only ASCII is folded: MariaDB's collation folds other letters
		// differently than Go, so those names must match exactly.
		return def.Name == o.Name || (isASCII(def.Name) && isASCII(o.Name) && strings.EqualFold(def.Name, o.Name))
	}
	if o.Kind == driver.KindTrigger && (def.Table != o.Table || (def.TableSchema != "" && def.TableSchema != t.schema)) {
		return false
	}
	return def.Name == o.Name
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// planDefinition checks access and the statement.
func (a *API) planDefinition(ctx context.Context, r *http.Request, rc *Req, in *definitionRequest) (*definitionPlan, error) {
	if len(in.SQL) > maxSQLBytes {
		return nil, invalid("sql", "the statement is longer than 256 KiB")
	}
	t, level, err := a.editorTarget(r, rc, in.Database, in.Schema)
	if err != nil {
		return nil, err
	}
	if t.drv.HasSchemas() && t.schema == "" {
		return nil, invalid("schema", "schema is required")
	}
	if !editableKind(t.drv, in.Kind) {
		return nil, invalid("kind", "this kind of object cannot be written here")
	}
	if level < authz.Structure {
		return nil, errForbidden
	}
	stmt := trimStatement(in.SQL)
	rc.Statement = stmt
	if strings.TrimSpace(stmt) == "" {
		return nil, invalid("sql", "enter a statement")
	}
	def := sqlexec.ParseDefinition(stmt, syntaxOf(t.drv))
	if def.Kind != in.Kind {
		rc.Target += " " + in.Kind
		return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "definition_kind", Field: "sql",
			Message: "the statement must start with CREATE and create a " + in.Kind}
	}
	if def.Unclear {
		rc.Target += " " + in.Kind
		return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "definition_unclear", Field: "sql",
			Message: "write the name plainly: without Unicode escapes, executable comments or backslashes before it"}
	}
	db, _, err := a.openDB(ctx, rc, t.conn, t.database)
	if err != nil {
		return nil, dbError(rc, err)
	}
	// PostgreSQL skips a missing schema in the search path; a new object
	// would land in public instead.
	if t.drv.HasSchemas() {
		schemas, err := t.drv.Schemas(ctx, db)
		if err != nil {
			return nil, dbError(rc, err)
		}
		found := false
		for _, sc := range schemas {
			found = found || sc.Name == t.schema
		}
		if !found {
			return nil, errNotFound
		}
	}
	p := &definitionPlan{t: t, db: db, sql: stmt, scope: []any{t.database, t.schema, in.Kind}}
	if in.Replaces == nil {
		rc.Target += " " + in.Kind + ":" + def.Name
		// A new object replaces nothing; OR REPLACE would overwrite an
		// object without the confirmation it needs on production.
		if def.Replace {
			return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "definition_replaces", Field: "sql",
				Message: "a new object is created without OR REPLACE"}
		}
		return p, nil
	}
	o := objectRef{Database: in.Database, Schema: t.schema, Kind: in.Kind, Name: in.Replaces.Name, Signature: in.Replaces.Signature}
	if err := o.check(); err != nil {
		return nil, err
	}
	old, err := resolveObject(ctx, rc, t, db, o)
	if err != nil {
		return nil, err
	}
	// The statement must name the object that was opened; otherwise the
	// confirmation and the audit log would name another object than the
	// one OR REPLACE overwrites.
	if !sameObject(t, def, old.Object) {
		return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "definition_other_object", Field: "sql",
			Message: "the statement must name the object being changed; create other objects as new ones"}
	}
	p.replaces = &old.Object
	p.scope = append(p.scope, old.Object.Name, old.Object.Signature, old.Object.Table)
	p.confirm = t.conn.Environment == data.EnvProduction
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
	writeJSON(w, http.StatusOK, map[string]any{
		"statements":       p.statements(),
		"fingerprint":      p.fingerprint(),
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
	if in.Fingerprint != p.fingerprint() {
		return errorf(http.StatusConflict, "preview_outdated", "the statements differ from the preview; show the preview again")
	}
	if p.confirm && in.Confirm != p.replaces.Name {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "confirm_object", Field: "confirm",
			Message: "type the object name to change it on a production connection"}
	}
	conn, err := p.db.Conn(ctx)
	if err != nil {
		return dbError(rc, err)
	}
	// The search path and timeout stay with the connection; it never goes
	// back to the pool.
	defer func() {
		_ = conn.Raw(func(any) error { return sqldriver.ErrBadConn })
		_ = conn.Close()
	}()
	if err := p.t.drv.UseDatabase(ctx, conn, p.t.database); errors.Is(err, driver.ErrUnknownDatabase) {
		return errNotFound
	} else if err != nil {
		return dbError(rc, err)
	}
	// Names without a schema land in the schema the editor shows.
	if err := p.t.drv.SearchPath(ctx, conn, p.t.schema); err != nil {
		return dbError(rc, err)
	}
	if err := p.t.drv.SessionTimeout(ctx, conn, ddlTimeout); err != nil {
		return dbError(rc, err)
	}
	if err := p.t.drv.ExecOne(ctx, conn, in.Kind, p.sql, p.replaces); errors.Is(err, driver.ErrReplacesOther) {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "definition_other_object", Field: "sql",
			Message: "the statement would change another existing object; nothing was changed"}
	} else if err != nil {
		return dbError(rc, err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
