// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/ddl"
	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/sqlgen"
)

// ddlTimeout limits each statement of the table designer; building an index
// on a large table takes a while.
const ddlTimeout = 300 * time.Second

func ddlError(err error) error {
	var e *ddl.Error
	if errors.As(err, &e) {
		return &Error{Status: http.StatusUnprocessableEntity, Code: e.Code, Field: e.Field, Message: e.Msg}
	}
	return err
}

// structureTarget checks access to a schema (PostgreSQL) or database
// (MariaDB) and opens a pool for it.
func (a *API) structureTarget(ctx context.Context, r *http.Request, rc *Req, database, schema string, need authz.Level) (*target, *sql.DB, error) {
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
	if !d.HasSchemas() {
		schema = ""
	} else if schema == "" || len(schema) > 128 {
		return nil, nil, invalid("schema", "schema is required")
	}
	rc.Target = "connection:" + c.Name + " database:" + database
	if schema != "" {
		rc.Target += " schema:" + schema
	}
	if !rc.Principal.CanSeeSchema(c.ID, database, schema) {
		return nil, nil, errNotFound
	}
	if rc.Principal.DataLevel(c.ID, database, schema) < need {
		return nil, nil, errForbidden
	}
	db, _, err := a.openDB(ctx, rc, c, database)
	if err != nil {
		return nil, nil, dbError(rc, err)
	}
	return &target{conn: c, drv: d, database: database, schema: schema}, db, nil
}

// resolveStructure looks up a table and reads its structure.
func resolveStructure(ctx context.Context, rc *Req, t *target, db *sql.DB, table string) (driver.TableName, driver.Structure, error) {
	if table == "" || len(table) > 128 {
		return driver.TableName{}, driver.Structure{}, invalid("table", "table is required")
	}
	rc.Target += " table:" + table
	name, found, err := t.drv.ResolveTable(ctx, db, t.database, t.schema, table)
	if err != nil {
		return name, driver.Structure{}, dbError(rc, err)
	}
	if !found {
		return name, driver.Structure{}, errNotFound
	}
	s, err := t.drv.Structure(ctx, db, name)
	if err != nil {
		return name, s, dbError(rc, err)
	}
	return name, s, nil
}

func (a *API) getStructure(w http.ResponseWriter, r *http.Request, rc *Req) error {
	q := r.URL.Query()
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	t, db, err := a.structureTarget(ctx, r, rc, q.Get("database"), q.Get("schema"), authz.Read)
	if err != nil {
		return err
	}
	_, s, err := resolveStructure(ctx, rc, t, db, q.Get("table"))
	if err != nil {
		return err
	}
	engines, err := t.drv.StorageEngines(ctx, db)
	if err != nil {
		return dbError(rc, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"structure":     s,
		"writable":      rc.Principal.DataLevel(t.conn.ID, t.database, t.schema) >= authz.Structure,
		"transactional": !t.drv.DDLCommits(),
		"engines":       engines,
	})
	return nil
}

type ddlRequest struct {
	Database string     `json:"database"`
	Schema   string     `json:"schema"`
	Table    string     `json:"table"`
	Change   ddl.Change `json:"change"`
	// Confirm must repeat the table name to drop a table or column on a
	// production connection.
	Confirm     string `json:"confirm"`
	Fingerprint string `json:"fingerprint"`
}

type ddlPlan struct {
	t  *target
	db *sql.DB
	// conn quoted the values of the change and runs it; it carries session
	// settings and never returns to the pool (close).
	conn    *sql.Conn
	res     ddl.Result
	table   string // the table the change starts from (or creates)
	confirm bool
}

func (p *ddlPlan) close() {
	if p.conn != nil {
		_ = p.conn.Raw(func(any) error { return sqldriver.ErrBadConn })
		_ = p.conn.Close()
	}
}

// planDDL checks access and builds the statements of a designer change.
func (a *API) planDDL(ctx context.Context, r *http.Request, rc *Req, in *ddlRequest) (*ddlPlan, error) {
	t, db, err := a.structureTarget(ctx, r, rc, in.Database, in.Schema, authz.Structure)
	if err != nil {
		return nil, err
	}
	p := &ddlPlan{t: t, db: db}
	var name driver.TableName
	var current *driver.Structure
	if in.Change.Create != nil {
		var found bool
		name, found, err = t.drv.ResolveSchema(ctx, db, t.database, t.schema)
		if err != nil {
			return nil, dbError(rc, err)
		}
		if !found {
			return nil, errNotFound
		}
		rc.Target += " table:" + in.Change.Create.Name
		p.table = in.Change.Create.Name
	} else {
		var s driver.Structure
		if name, s, err = resolveStructure(ctx, rc, t, db, in.Table); err != nil {
			return nil, err
		}
		current, p.table = &s, name.Name
		if err := a.resolveReferences(ctx, rc, t, db, name, in.Change.Actions); err != nil {
			return nil, err
		}
	}
	if err := resolveEngines(ctx, rc, t, db, &in.Change); err != nil {
		return nil, err
	}
	if p.res, err = ddl.Build(t.drv, name, current, in.Change); err != nil {
		return nil, ddlError(err)
	}
	// The server quotes new names, comments, default values and type names.
	if p.conn, err = db.Conn(ctx); err != nil {
		return nil, dbError(rc, err)
	}
	values, err := t.drv.QuoteValues(ctx, p.conn, p.res.Pending)
	if errors.Is(err, driver.ErrUnknownType) {
		p.close()
		return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "invalid_type", Field: "type", Message: err.Error()}
	}
	if err != nil {
		p.close()
		return nil, dbError(rc, err)
	}
	if p.res, err = ddl.Fill(p.res, values); err != nil {
		p.close()
		return nil, err
	}
	rc.Statement = joinStatements(p.res.Statements)
	p.confirm = p.res.Destructive && t.conn.Environment == data.EnvProduction
	return p, nil
}

// resolveEngines replaces the storage engines of a change with the
// server's names, after checking that the server offers them.
func resolveEngines(ctx context.Context, rc *Req, t *target, db *sql.DB, ch *ddl.Change) error {
	var wanted []*string
	if ch.Create != nil && ch.Create.Engine != "" {
		wanted = append(wanted, &ch.Create.Engine)
	}
	for i := range ch.Actions {
		if ch.Actions[i].Kind == ddl.SetEngine && ch.Actions[i].Engine != "" {
			wanted = append(wanted, &ch.Actions[i].Engine)
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	engines, err := t.drv.StorageEngines(ctx, db)
	if err != nil {
		return dbError(rc, err)
	}
	for _, w := range wanted {
		found := false
		for _, e := range engines {
			if strings.EqualFold(e.Name, *w) {
				*w, found = e.Name, true
				break
			}
		}
		if !found {
			return &Error{Status: http.StatusUnprocessableEntity, Code: "invalid_engine", Field: "engine",
				Message: fmt.Sprintf("the server offers no storage engine %q", *w)}
		}
	}
	return nil
}

// resolveReferences replaces the referenced table and columns of new
// foreign keys with the server's names, after checking that the user may
// see them.
func (a *API) resolveReferences(ctx context.Context, rc *Req, t *target, db *sql.DB, self driver.TableName, actions []ddl.Action) error {
	for i := range actions {
		fk := actions[i].ForeignKey
		if actions[i].Kind != ddl.AddForeignKey || fk == nil {
			continue
		}
		refDB, refSchema := t.database, fk.RefSchema
		if refSchema == "" {
			refSchema = self.Schema
		}
		if !t.drv.HasSchemas() {
			// On MariaDB the referenced "schema" is a database.
			refDB, refSchema = refSchema, ""
			if refDB == "" {
				refDB = self.Database
			}
		}
		if !rc.Principal.CanSeeSchema(t.conn.ID, refDB, refSchema) {
			return &Error{Status: http.StatusUnprocessableEntity, Code: "unknown_ref_table", Field: "ref_table", Message: "the referenced table does not exist"}
		}
		// A foreign key holds back deletes and updates in the referenced
		// table, so the user must be allowed to change its rows.
		if rc.Principal.DataLevel(t.conn.ID, refDB, refSchema) < authz.Write {
			return &Error{Status: http.StatusForbidden, Code: "ref_table_read_only", Field: "ref_table",
				Message: "a foreign key needs the Editor role or higher on the referenced table's schema (MariaDB: database)"}
		}
		ref, found, err := t.drv.ResolveTable(ctx, db, refDB, refSchema, fk.RefTable)
		if err != nil {
			return dbError(rc, err)
		}
		if !found {
			return &Error{Status: http.StatusUnprocessableEntity, Code: "unknown_ref_table", Field: "ref_table", Message: "the referenced table does not exist"}
		}
		s, err := t.drv.Structure(ctx, db, ref)
		if err != nil {
			return dbError(rc, err)
		}
		cols := make([]string, len(fk.RefColumns))
		for k, want := range fk.RefColumns {
			for _, c := range s.Columns {
				if c.Name == want {
					cols[k] = c.Name
				}
			}
			if cols[k] == "" {
				return &Error{Status: http.StatusUnprocessableEntity, Code: "unknown_column", Field: "ref_columns",
					Message: fmt.Sprintf("column %q does not exist in the referenced table", want)}
			}
		}
		fk.RefSchema, fk.RefTable, fk.RefColumns = ref.Schema, ref.Name, cols
		if !t.drv.HasSchemas() {
			fk.RefSchema = ref.Database
		}
	}
	return nil
}

func (a *API) postDDLPreview(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in ddlRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	p, err := a.planDDL(ctx, r, rc, &in)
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

func (a *API) postDDLApply(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in ddlRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout+ddlTimeout+15*time.Second)
	defer cancel()
	p, err := a.planDDL(ctx, r, rc, &in)
	if err != nil {
		return err
	}
	defer p.close()
	if in.Fingerprint != sqlgen.Fingerprint(p.res.Statements) {
		return errorf(http.StatusConflict, "preview_outdated", "the statements differ from the preview; show the preview again")
	}
	if p.confirm && in.Confirm != p.table {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "confirm_name", Field: "confirm",
			Message: "type the table name to drop a table or column on a production connection"}
	}
	conn := p.conn
	if err := p.t.drv.SessionTimeout(ctx, conn, ddlTimeout); err != nil {
		return dbError(rc, err)
	}
	applied, err := runDDL(ctx, conn, p.t.drv.DDLCommits(), p.res.Statements)
	rc.note("applied", applied)
	if err != nil {
		if applied > 0 {
			rc.Result = "error"
			return &Error{Status: http.StatusBadGateway, Code: "ddl_partly_applied", Message: fmt.Sprintf(
				"statement %d of %d failed, the ones before it are saved: %s", applied+1, len(p.res.Statements), truncate(err.Error(), 900))}
		}
		return dbError(rc, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"applied": applied, "table": p.res.Table})
	return nil
}

// runDDL runs the statements in one transaction where the engine can roll
// structure changes back, and one by one otherwise. It returns how many
// statements are saved.
func runDDL(ctx context.Context, conn *sql.Conn, commitsAtOnce bool, stmts []sqlgen.Statement) (int, error) {
	if commitsAtOnce {
		for i, st := range stmts {
			if _, err := conn.ExecContext(ctx, st.SQL); err != nil {
				return i, err
			}
		}
		return len(stmts), nil
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	for _, st := range stmts {
		if _, err := tx.ExecContext(ctx, st.SQL); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(stmts), nil
}
