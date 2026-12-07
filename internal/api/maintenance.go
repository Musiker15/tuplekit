// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/ddl"
	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/sqlexec"
	"github.com/Musiker15/tuplekit/internal/sqlgen"
)

// maintenanceTimeout limits one maintenance run; VACUUM FULL or OPTIMIZE
// of a large table can take long. It stays below the hour the shipped
// proxy configurations allow, so the server's own answer arrives first.
const maintenanceTimeout = 55 * time.Minute

// maintenanceLockTimeout is how long maintenance waits for a lock. A
// statement waiting for an exclusive lock makes every later reader and
// writer of the table wait behind it.
var maintenanceLockTimeout = 10 * time.Second

// maintenanceKinds lists the operations each kind of relation allows.
var maintenanceKinds = map[string]func(op string) bool{
	driver.RelTable:            func(string) bool { return true },
	driver.RelPartitioned:      func(string) bool { return true },
	driver.RelMaterializedView: func(string) bool { return true },
	driver.RelForeignTable:     func(op string) bool { return op == ddl.Analyze },
}

type maintenanceRequest struct {
	Database  string `json:"database"`
	Schema    string `json:"schema"`
	Table     string `json:"table"`
	Operation string `json:"operation"`
	// Confirm must repeat the table name for operations that lock or
	// rewrite the table on a production connection.
	Confirm     string `json:"confirm"`
	Fingerprint string `json:"fingerprint"`
	// QueryID lets the user stop the run, as in the SQL editor.
	QueryID string `json:"query_id"`
}

// planMaintenance checks access and builds the statement; the caller
// closes the plan. Maintenance needs the Developer role on the schema
// (MariaDB: database), like the table designer.
func (a *API) planMaintenance(ctx context.Context, r *http.Request, rc *Req, in *maintenanceRequest) (_ *ddlPlan, err error) {
	t, db, err := a.structureTarget(ctx, r, rc, in.Database, in.Schema, authz.Structure)
	if err != nil {
		return nil, err
	}
	// The request is checked before it goes into the audit log.
	if !slices.Contains(ddl.MaintenanceOps(t.drv.Engine()), in.Operation) {
		return nil, invalid("operation", "unknown operation for this engine")
	}
	if in.Table == "" || len(in.Table) > 128 {
		return nil, invalid("table", "table is required")
	}
	rc.Target += " table:" + in.Table + " operation:" + in.Operation
	m, ok := t.drv.(driver.Maintainer)
	if !ok {
		return nil, errNotFound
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
	info, err := m.MaintenanceInfo(ctx, p.conn, name)
	if err != nil {
		return nil, dbError(rc, err)
	}
	// Views and the like have nothing to maintain; PostgreSQL would only
	// skip them with a warning that nobody sees.
	if allows := maintenanceKinds[info.Kind]; allows == nil || !allows(in.Operation) {
		return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "maintenance_not_supported", Field: "operation",
			Message: "this operation does not apply to a " + info.Kind}
	}
	if !info.Allowed {
		return nil, &Error{Status: http.StatusForbidden, Code: "maintenance_not_permitted",
			Message: "the database account may not maintain this table"}
	}
	// VACUUM, ANALYZE and REINDEX of a partitioned table reach every
	// partition, which may lie in schemas the user has no role on.
	for _, s := range info.Schemas {
		if rc.Principal.DataLevel(t.conn.ID, t.database, s) < authz.Structure {
			return nil, &Error{Status: http.StatusForbidden, Code: "maintenance_out_of_scope",
				Message: "partitions of this table lie in schemas your role does not cover"}
		}
	}
	if p.res, err = ddl.Maintain(t.drv, name, in.Operation); err != nil {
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
	p.confirm = t.conn.Environment == data.EnvProduction && ddl.HeavyMaintenance(in.Operation)
	return p, nil
}

func (a *API) postMaintenancePreview(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in maintenanceRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	p, err := a.planMaintenance(ctx, r, rc, &in)
	if err != nil {
		return err
	}
	defer p.close()
	writeJSON(w, http.StatusOK, map[string]any{
		"statements":       p.res.Statements,
		"fingerprint":      sqlgen.Fingerprint(p.res.Statements),
		"confirm_required": p.confirm,
		"heavy":            ddl.HeavyMaintenance(in.Operation),
	})
	return nil
}

// maintenanceMessage is a row MariaDB's table maintenance returns.
type maintenanceMessage struct {
	Table string `json:"table"`
	Type  string `json:"type"`
	Text  string `json:"text"`
}

func (a *API) postMaintenanceApply(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in maintenanceRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.QueryID != "" && !queryIDPattern.MatchString(in.QueryID) {
		return invalid("query_id", "query id must be 1 to 64 letters, digits, - or _")
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout+maintenanceTimeout+15*time.Second)
	defer cancel()
	p, err := a.planMaintenance(ctx, r, rc, &in)
	if err != nil {
		return err
	}
	defer p.close()
	if in.Fingerprint != sqlgen.Fingerprint(p.res.Statements) {
		return errorf(http.StatusConflict, "preview_outdated", "the statements differ from the preview; show the preview again")
	}
	if p.confirm && in.Confirm != p.table {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "confirm_name", Field: "confirm",
			Message: "type the table name to run this on a production connection"}
	}
	if err := p.t.drv.SessionTimeout(ctx, p.conn, maintenanceTimeout); err != nil {
		return dbError(rc, err)
	}
	m := p.t.drv.(driver.Maintainer) // checked by planMaintenance
	if err := m.LockTimeout(ctx, p.conn, maintenanceLockTimeout); err != nil {
		return dbError(rc, err)
	}
	qctx, qcancel := context.WithCancel(ctx)
	defer qcancel()
	var cancelled atomic.Bool
	if in.QueryID != "" {
		run := &sqlexec.Running{UserID: rc.User.ID, Cancel: func() { cancelled.Store(true); qcancel() }}
		if sid, err := p.t.drv.SessionID(ctx, p.conn); err == nil {
			run.Kill = func(kctx context.Context) error { return p.t.drv.CancelSession(kctx, p.db, sid) }
		}
		if !a.running.Add(in.QueryID, run) {
			return &Error{Status: http.StatusConflict, Code: "query_id_in_use", Field: "query_id",
				Message: "a statement with this id is still running"}
		}
		defer a.running.Remove(rc.User.ID, in.QueryID)
	}
	start := time.Now()
	// VACUUM and REINDEX CONCURRENTLY cannot run in a transaction, and
	// MariaDB answers with rows, so the statement runs on its own.
	messages, err := runMaintenance(qctx, p.conn, p.res.Statements[0].SQL)
	elapsed := time.Since(start)
	rc.note("duration_ms", elapsed.Milliseconds())
	if err != nil {
		if cancelled.Load() {
			rc.Result = "cancelled"
			return errorf(http.StatusConflict, "query_cancelled", "the statement was stopped")
		}
		if m.IsLockTimeout(err) {
			rc.Result = "error"
			return errorf(http.StatusConflict, "table_busy", "another session holds a lock on the table; try again later")
		}
		return dbError(rc, err)
	}
	// MariaDB answers problems as rows, for example CHECK TABLE finding
	// a damaged table.
	failed := false
	for _, msg := range messages {
		if strings.EqualFold(msg.Type, "error") {
			failed = true
		}
	}
	if failed {
		rc.Result = "error"
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": messages, "duration_ms": elapsed.Milliseconds(), "failed": failed})
	return nil
}

// runMaintenance runs one statement and collects the rows MariaDB returns
// (Table, Op, Msg_type, Msg_text).
func runMaintenance(ctx context.Context, conn *sql.Conn, stmt string) ([]maintenanceMessage, error) {
	rows, err := conn.QueryContext(ctx, stmt)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []maintenanceMessage{}
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		vals := make([]sql.NullString, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		if len(vals) >= 4 {
			out = append(out, maintenanceMessage{Table: vals[0].String, Type: vals[2].String, Text: vals[3].String})
		}
	}
	return out, rows.Err()
}
