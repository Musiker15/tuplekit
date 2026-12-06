// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/sqlgen"
)

// queryTimeout limits each statement of the data table.
const queryTimeout = 30 * time.Second

type tableRef struct {
	Database string `json:"database"`
	Schema   string `json:"schema"`
	Table    string `json:"table"`
}

// loadTable checks the user's access to the table and reads its columns.
// It returns the target, an open pool and the table description.
func (a *API) loadTable(ctx context.Context, r *http.Request, rc *Req, ref tableRef, need authz.Level) (*target, *sql.DB, sqlgen.Table, error) {
	c, err := a.visibleConnection(r, rc)
	if err != nil {
		return nil, nil, sqlgen.Table{}, err
	}
	d, ok := driver.Get(driver.Engine(c.Engine))
	if !ok {
		return nil, nil, sqlgen.Table{}, errNotFound
	}
	if ref.Database == "" || len(ref.Database) > 128 {
		return nil, nil, sqlgen.Table{}, invalid("database", "database is required")
	}
	if !d.HasSchemas() {
		ref.Schema = ""
	} else if ref.Schema == "" || len(ref.Schema) > 128 {
		return nil, nil, sqlgen.Table{}, invalid("schema", "schema is required")
	}
	if ref.Table == "" || len(ref.Table) > 128 {
		return nil, nil, sqlgen.Table{}, invalid("table", "table is required")
	}
	t := &target{conn: c, drv: d, database: ref.Database, schema: ref.Schema}
	rc.Target = "connection:" + c.Name + " database:" + ref.Database
	if ref.Schema != "" {
		rc.Target += " schema:" + ref.Schema
	}
	rc.Target += " table:" + ref.Table
	level := rc.Principal.DataLevel(c.ID, ref.Database, ref.Schema)
	if level < authz.Read {
		return nil, nil, sqlgen.Table{}, errNotFound
	}
	if level < need {
		return nil, nil, sqlgen.Table{}, errForbidden
	}
	db, _, err := a.openDB(ctx, rc, c, ref.Database)
	if err != nil {
		return nil, nil, sqlgen.Table{}, dbError(rc, err)
	}
	// Statements are built from the names the server returns, so nothing
	// from the request reaches the SQL text, not even quoted.
	name, found, err := d.ResolveTable(ctx, db, ref.Database, ref.Schema, ref.Table)
	if err != nil {
		return nil, nil, sqlgen.Table{}, dbError(rc, err)
	}
	if !found {
		return nil, nil, sqlgen.Table{}, errNotFound
	}
	cols, err := d.Columns(ctx, db, name.Database, name.Schema, name.Name)
	if err != nil {
		return nil, nil, sqlgen.Table{}, dbError(rc, err)
	}
	if len(cols) == 0 {
		return nil, nil, sqlgen.Table{}, errNotFound
	}
	return t, db, sqlgen.Table{Database: name.Database, Schema: name.Schema, Name: name.Name, Columns: cols}, nil
}

// genError turns a statement builder error into a 422 answer.
func genError(err error) error {
	var e *sqlgen.Error
	if errors.As(err, &e) {
		return &Error{Status: http.StatusUnprocessableEntity, Code: e.Code, Field: e.Column, Message: e.Msg}
	}
	return err
}

func (a *API) getColumns(w http.ResponseWriter, r *http.Request, rc *Req) error {
	q := r.URL.Query()
	ref := tableRef{Database: q.Get("database"), Schema: q.Get("schema"), Table: q.Get("table")}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	t, _, tb, err := a.loadTable(ctx, r, rc, ref, authz.Read)
	if err != nil {
		return err
	}
	level := rc.Principal.DataLevel(t.conn.ID, t.database, t.schema)
	writable := tb.Editable() && level >= authz.Write
	writeJSON(w, http.StatusOK, map[string]any{"columns": tb.Columns, "editable": tb.Editable(), "writable": writable})
	return nil
}

type rowsQuery struct {
	tableRef
	Filters []sqlgen.Filter `json:"filters"`
	Sorts   []sqlgen.Sort   `json:"sorts"`
	Limit   int             `json:"limit"`
	Offset  int             `json:"offset"`
}

type rowsResult struct {
	Columns   []driver.Column  `json:"columns"`
	Rows      [][]*string      `json:"rows"`
	Truncated [][2]int         `json:"truncated"`
	HasMore   bool             `json:"has_more"`
	Statement sqlgen.Statement `json:"statement"`
	Editable  bool             `json:"editable"`
	Writable  bool             `json:"writable"`
	// Insertable: the user may add rows, for example by importing a file.
	Insertable bool `json:"insertable"`
}

func (a *API) postRowsQuery(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in rowsQuery
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Limit <= 0 {
		in.Limit = 100
	}
	if in.Limit > 1000 || in.Offset < 0 || in.Offset > 1_000_000_000 || len(in.Filters) > 50 || len(in.Sorts) > 20 {
		return invalid("limit", "limit must be 1 to 1000, offset 0 or more, at most 50 filters and 20 sort columns")
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout+5*time.Second)
	defer cancel()
	t, db, tb, err := a.loadTable(ctx, r, rc, in.tableRef, authz.Read)
	if err != nil {
		return err
	}
	// One row more than asked tells whether another page exists.
	st, err := sqlgen.Select(t.drv, tb, in.Filters, in.Sorts, in.Limit+1, in.Offset)
	if err != nil {
		return genError(err)
	}
	rc.Statement, rc.Params = st.SQL, st.Params
	// Reading always runs in a read-only transaction, so the server itself
	// refuses writes, whatever the role.
	tx, err := t.drv.ReadOnlyTx(ctx, db)
	if err != nil {
		return dbError(rc, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := t.drv.StatementTimeout(ctx, tx, queryTimeout); err != nil {
		return dbError(rc, err)
	}
	rows, err := tx.QueryContext(ctx, st.SQL, st.Params...)
	if err != nil {
		return dbError(rc, err)
	}
	defer rows.Close()
	res := rowsResult{Columns: tb.Columns, Rows: [][]*string{}, Truncated: [][2]int{}, Editable: tb.Editable()}
	res.Insertable = rc.Principal.DataLevel(t.conn.ID, t.database, t.schema) >= authz.Write
	res.Writable = res.Editable && res.Insertable
	n := len(tb.Columns)
	for rows.Next() {
		if len(res.Rows) == in.Limit {
			res.HasMore = true
			break
		}
		vals := make([]sql.NullString, n)
		ptrs := make([]any, n)
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return dbError(rc, err)
		}
		row := make([]*string, n)
		for i, v := range vals {
			if !v.Valid {
				continue
			}
			s := v.String
			if utf8.RuneCountInString(s) > sqlgen.MaxCellChars {
				s = string([]rune(s)[:sqlgen.MaxCellChars])
				res.Truncated = append(res.Truncated, [2]int{len(res.Rows), i})
			}
			row[i] = &s
		}
		res.Rows = append(res.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return dbError(rc, err)
	}
	// The statement shown is the one that ran, with the extra row in LIMIT.
	res.Statement = st
	rc.note("rows", len(res.Rows))
	writeJSON(w, http.StatusOK, res)
	return nil
}

// Row change kinds.
const (
	changeInsert = "insert"
	changeUpdate = "update"
	changeDelete = "delete"
)

type rowChange struct {
	Kind   string                  `json:"kind"`
	Key    map[string]string       `json:"key"`
	Values map[string]sqlgen.Value `json:"values"`
}

type rowsChange struct {
	tableRef
	Changes []rowChange `json:"changes"`
	// Confirm must repeat the table name when rows of a production connection are deleted.
	Confirm string `json:"confirm"`
	// Fingerprint of the preview the user saw; required to apply.
	Fingerprint string `json:"fingerprint"`
}

func buildChanges(d driver.Dialect, tb sqlgen.Table, changes []rowChange) ([]sqlgen.Statement, error) {
	if len(changes) == 0 || len(changes) > 500 {
		return nil, invalid("changes", "send 1 to 500 changes")
	}
	out := make([]sqlgen.Statement, 0, len(changes))
	for _, c := range changes {
		var st sqlgen.Statement
		var err error
		switch c.Kind {
		case changeInsert:
			st, err = sqlgen.Insert(d, tb, c.Values)
		case changeUpdate:
			st, err = sqlgen.Update(d, tb, c.Key, c.Values)
		case changeDelete:
			st, err = sqlgen.Delete(d, tb, c.Key)
		default:
			return nil, invalid("changes", "kind must be insert, update or delete")
		}
		if err != nil {
			return nil, genError(err)
		}
		out = append(out, st)
	}
	return out, nil
}

func hasDelete(changes []rowChange) bool {
	for _, c := range changes {
		if c.Kind == changeDelete {
			return true
		}
	}
	return false
}

// prepareChange checks access and builds the statements for a change request.
func (a *API) prepareChange(ctx context.Context, r *http.Request, rc *Req, in rowsChange) (*target, *sql.DB, []sqlgen.Statement, error) {
	t, db, tb, err := a.loadTable(ctx, r, rc, in.tableRef, authz.Write)
	if err != nil {
		return nil, nil, nil, err
	}
	if !tb.Editable() {
		return nil, nil, nil, errorf(http.StatusUnprocessableEntity, "no_primary_key", "rows of a table without a primary key cannot be changed")
	}
	stmts, err := buildChanges(t.drv, tb, in.Changes)
	if err != nil {
		return nil, nil, nil, err
	}
	return t, db, stmts, nil
}

func (a *API) postRowsPreview(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in rowsChange
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	t, _, stmts, err := a.prepareChange(ctx, r, rc, in)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"statements": stmts, "fingerprint": sqlgen.Fingerprint(stmts),
		"confirm_required": hasDelete(in.Changes) && t.conn.Environment == data.EnvProduction,
	})
	return nil
}

func joinStatements(stmts []sqlgen.Statement) string {
	parts := make([]string, len(stmts))
	for i, s := range stmts {
		parts[i] = s.SQL
	}
	return strings.Join(parts, ";\n")
}

func allParams(stmts []sqlgen.Statement) []any {
	var out []any
	for _, s := range stmts {
		out = append(out, s.Params...)
	}
	return out
}

func (a *API) postRowsApply(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in rowsChange
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout+5*time.Second)
	defer cancel()
	t, db, stmts, err := a.prepareChange(ctx, r, rc, in)
	if err != nil {
		return err
	}
	rc.Statement, rc.Params = joinStatements(stmts), allParams(stmts)
	if in.Fingerprint != sqlgen.Fingerprint(stmts) {
		return errorf(http.StatusConflict, "preview_outdated", "the statements differ from the preview; show the preview again")
	}
	if hasDelete(in.Changes) && t.conn.Environment == data.EnvProduction && in.Confirm != in.Table {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "confirm_name", Field: "confirm",
			Message: "type the table name to delete rows on a production connection"}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return dbError(rc, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := t.drv.StatementTimeout(ctx, tx, queryTimeout); err != nil {
		return dbError(rc, err)
	}
	total := int64(0)
	for i, st := range stmts {
		res, err := tx.ExecContext(ctx, st.SQL, st.Params...)
		if err != nil {
			return dbError(rc, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return dbError(rc, err)
		}
		// Each change addresses one row by its full primary key. Anything else
		// means the row is gone or was changed meanwhile.
		if n != 1 {
			rc.note("failed_change", i)
			return &Error{Status: http.StatusConflict, Code: "row_changed",
				Message: "a row was changed or deleted by someone else; nothing was saved"}
		}
		total += n
	}
	if err := tx.Commit(); err != nil {
		return dbError(rc, err)
	}
	rc.note("rows", total)
	writeJSON(w, http.StatusOK, map[string]any{"affected": total})
	return nil
}
