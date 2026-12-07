// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Musiker15/tuplekit/internal/auth"
	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/sqlexec"
	"github.com/Musiker15/tuplekit/internal/sqlgen"
	"github.com/Musiker15/tuplekit/internal/store"
)

// Limits of the SQL editor.
const (
	maxSQLBytes        = 256 << 10
	defaultSQLRows     = 1000
	maxSQLRows         = 10000
	defaultSQLTimeout  = 30
	maxSQLTimeout      = 300
	maxSQLResultBytes  = 16 << 20
	maxSavedQueryName  = 100
	defaultHistoryRows = 100
)

var queryIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type sqlRun struct {
	Database         string `json:"database"`
	Schema           string `json:"schema"`
	SQL              string `json:"sql"`
	Limit            int    `json:"limit"`
	TimeoutSeconds   int    `json:"timeout_seconds"`
	DryRun           bool   `json:"dry_run"`
	ConfirmUnbounded bool   `json:"confirm_unbounded"`
	QueryID          string `json:"query_id"`
}

type sqlColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type sqlResult struct {
	Kind       string      `json:"kind"`
	Keyword    string      `json:"keyword"`
	Columns    []sqlColumn `json:"columns"`
	Rows       [][]*string `json:"rows"`
	Truncated  [][2]int    `json:"truncated"`
	HasMore    bool        `json:"has_more"`
	Affected   *int64      `json:"affected"`
	DurationMs int64       `json:"duration_ms"`
	DryRun     bool        `json:"dry_run"`
}

// queryer is a transaction or a pinned connection.
type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func syntaxOf(d driver.Driver) sqlexec.Syntax {
	if d.Engine() == driver.MariaDB {
		return sqlexec.MariaDB
	}
	return sqlexec.Postgres
}

func neededLevel(k sqlexec.Kind) authz.Level {
	switch k {
	case sqlexec.Read:
		return authz.Read
	case sqlexec.Write:
		return authz.Write
	}
	return authz.Structure
}

// editorLevel is the role level that holds for free SQL on a database.
// PostgreSQL keeps databases apart, so the role on the whole database counts:
// free SQL can name any schema of it. MariaDB's databases are namespaces of
// one server that any statement can name, so only a role on the whole
// connection counts there (ADR 0004).
func editorLevel(p authz.Principal, d driver.Driver, connID, database string) authz.Level {
	if !d.HasSchemas() {
		return p.DataLevel(connID, "", "")
	}
	return p.DataLevel(connID, database, "")
}

// serverStatementAllowed refuses statements that act on the whole server
// (settings, roles, databases) unless the user is a Developer on the whole
// connection, as the configuration and account pages require (ADR 0009).
func serverStatementAllowed(rc *Req, t *target, info sqlexec.Info, at string) error {
	if info.Server && rc.Principal.DataLevel(t.conn.ID, "", "") < authz.Structure {
		return &Error{Status: http.StatusForbidden, Code: "server_statement_not_allowed",
			Message: at + "statements for the whole server need the Developer role on the whole connection"}
	}
	return nil
}

// checkEditorStatement refuses a classified statement that the role does
// not allow or that needs a confirmation first.
func checkEditorStatement(rc *Req, t *target, level authz.Level, info sqlexec.Info, in sqlRun) error {
	rc.note("kind", info.Kind.String())
	if info.Statements > 1 {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "multiple_statements", Field: "sql",
			Message: "run one statement at a time"}
	}
	if level < neededLevel(info.Kind) {
		return &Error{Status: http.StatusForbidden, Code: "statement_not_allowed",
			Message: fmt.Sprintf("your role does not allow %s statements on this database", info.Kind)}
	}
	if err := serverStatementAllowed(rc, t, info, ""); err != nil {
		return err
	}
	if info.Unbounded && !in.ConfirmUnbounded {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "confirm_unbounded", Field: "sql",
			Message: info.Keyword + " without WHERE changes every row; confirm to run it"}
	}
	if in.DryRun && info.Kind == sqlexec.Structure && t.drv.DDLCommits() {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "dry_run_unsupported", Field: "dry_run",
			Message: "this server commits structure changes at once, so they cannot be tried out"}
	}
	return nil
}

// execStatement runs one statement of the SQL editor or an SQL file, on
// conn or the transaction q begun on it. The server refuses a second
// statement in the text: PostgreSQL through the extended protocol,
// MariaDB because its connections run without multi-statements.
func execStatement(ctx context.Context, d driver.Driver, conn *sql.Conn, q interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}, stmt string) (int64, error) {
	if e, ok := d.(driver.SingleStatementExecer); ok {
		return e.ExecOne(ctx, conn, stmt)
	}
	r, err := q.ExecContext(ctx, stmt)
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// lexMode reads the settings of a session that change how the server reads
// strings: standard_conforming_strings on PostgreSQL, sql_mode on MariaDB.
// A client character set other than UTF-8 reads bytes beyond ASCII
// differently, so it is refused.
func lexMode(ctx context.Context, q interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, d driver.Driver) (sqlexec.Mode, error) {
	var mode, charset string
	query := "SELECT @@SESSION.sql_mode, @@SESSION.character_set_client"
	if syntaxOf(d) == sqlexec.Postgres {
		query = "SELECT current_setting('standard_conforming_strings'), current_setting('client_encoding')"
	}
	if err := q.QueryRowContext(ctx, query).Scan(&mode, &charset); err != nil {
		return sqlexec.Mode{}, err
	}
	if !strings.HasPrefix(strings.ToLower(strings.ReplaceAll(charset, "-", "")), "utf8") {
		return sqlexec.Mode{}, &Error{Status: http.StatusUnprocessableEntity, Code: "charset_unsupported",
			Message: "the session uses the character set " + charset + "; Tuplekit needs UTF-8"}
	}
	if syntaxOf(d) == sqlexec.Postgres {
		return sqlexec.Mode{BackslashStrings: mode != "on"}, nil
	}
	return sqlexec.ParseSQLMode(mode), nil
}

// editorTarget checks the connection and database of an editor request,
// with the role level from editorLevel.
func (a *API) editorTarget(r *http.Request, rc *Req, database, schema string) (*target, authz.Level, error) {
	c, err := a.visibleConnection(r, rc)
	if err != nil {
		return nil, 0, err
	}
	d, ok := driver.Get(driver.Engine(c.Engine))
	if !ok {
		return nil, 0, errNotFound
	}
	if database == "" || len(database) > 128 {
		return nil, 0, invalid("database", "database is required")
	}
	if !d.HasSchemas() {
		schema = ""
	} else if len(schema) > 128 {
		return nil, 0, invalid("schema", "schema name is too long")
	}
	rc.Target = "connection:" + c.Name + " database:" + database
	if schema != "" {
		rc.Target += " schema:" + schema
	}
	if !rc.Principal.CanSeeDatabase(c.ID, database) {
		return nil, 0, errNotFound
	}
	level := editorLevel(rc.Principal, d, c.ID, database)
	if level < authz.Read {
		if !d.HasSchemas() {
			return nil, 0, &Error{Status: http.StatusForbidden, Code: "editor_needs_connection_role",
				Message: "free SQL on MariaDB needs a role on the whole connection"}
		}
		return nil, 0, &Error{Status: http.StatusForbidden, Code: "editor_needs_database_role",
			Message: "free SQL needs a role on the whole database"}
	}
	return &target{conn: c, drv: d, database: database, schema: schema}, level, nil
}

func (a *API) postSQL(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in sqlRun
	if err := decode(r, &in); err != nil {
		return err
	}
	if len(in.SQL) > maxSQLBytes {
		return invalid("sql", "the statement is longer than 256 KiB")
	}
	if in.Limit == 0 {
		in.Limit = defaultSQLRows
	}
	if in.TimeoutSeconds == 0 {
		in.TimeoutSeconds = defaultSQLTimeout
	}
	if in.Limit < 1 || in.Limit > maxSQLRows {
		return invalid("limit", "limit must be 1 to %d", maxSQLRows)
	}
	if in.TimeoutSeconds < 1 || in.TimeoutSeconds > maxSQLTimeout {
		return invalid("timeout_seconds", "timeout must be 1 to %d seconds", maxSQLTimeout)
	}
	if in.QueryID != "" && !queryIDPattern.MatchString(in.QueryID) {
		return invalid("query_id", "query id must be 1 to 64 letters, digits, - or _")
	}
	t, level, err := a.editorTarget(r, rc, in.Database, in.Schema)
	if err != nil {
		return err
	}
	rc.Statement = in.SQL
	info := sqlexec.Classify(in.SQL, syntaxOf(t.drv))
	if info.Empty {
		return invalid("sql", "enter a statement")
	}
	if err := checkEditorStatement(rc, t, level, info, in); err != nil {
		return err
	}
	if in.DryRun {
		rc.note("dry_run", true)
	}

	timeout := time.Duration(in.TimeoutSeconds) * time.Second
	ctx, cancel := context.WithTimeout(r.Context(), timeout+15*time.Second)
	defer cancel()
	db, _, err := a.openDB(ctx, rc, t.conn, t.database)
	if err != nil {
		return dbError(rc, err)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return dbError(rc, err)
	}
	// The connection may carry session state from the statement (SET, USE,
	// temporary tables, prepared statements). It never goes back to the pool.
	defer func() {
		_ = conn.Raw(func(any) error { return sqldriver.ErrBadConn })
		_ = conn.Close()
	}()
	if err := t.drv.UseDatabase(ctx, conn, t.database); errors.Is(err, driver.ErrUnknownDatabase) {
		return errNotFound
	} else if err != nil {
		return dbError(rc, err)
	}
	if err := t.drv.SearchPath(ctx, conn, t.schema); err != nil {
		return dbError(rc, err)
	}
	if err := t.drv.SessionTimeout(ctx, conn, timeout); err != nil {
		return dbError(rc, err)
	}
	// The session's settings decide how the server reads strings; check the
	// statement again the way this session reads it.
	mode, err := lexMode(ctx, conn, t.drv)
	var refused *Error
	if errors.As(err, &refused) {
		return refused
	} else if err != nil {
		return dbError(rc, err)
	}
	if real := sqlexec.ClassifyIn(in.SQL, syntaxOf(t.drv), mode); real != info {
		info = real
		if err := checkEditorStatement(rc, t, level, info, in); err != nil {
			return err
		}
	}

	qctx, qcancel := context.WithCancel(ctx)
	defer qcancel()
	var cancelled atomic.Bool
	if in.QueryID != "" {
		run := &sqlexec.Running{UserID: rc.User.ID, Cancel: func() { cancelled.Store(true); qcancel() }}
		if sid, err := t.drv.SessionID(ctx, conn); err == nil {
			run.Kill = func(kctx context.Context) error { return t.drv.CancelSession(kctx, db, sid) }
		}
		if !a.running.Add(in.QueryID, run) {
			return &Error{Status: http.StatusConflict, Code: "query_id_in_use", Field: "query_id",
				Message: "a statement with this id is still running"}
		}
	}

	start := time.Now()
	res, runErr := a.runStatement(qctx, conn, t, info, in, qcancel)
	elapsed := time.Since(start)
	if in.QueryID != "" {
		a.running.Remove(rc.User.ID, in.QueryID)
	}
	// A cancel that arrives after the statement finished changes nothing.
	wasCancelled := cancelled.Load() && runErr != nil
	status := "success"
	switch {
	case wasCancelled:
		status = "cancelled"
	case runErr != nil:
		status = "error"
	case in.DryRun:
		status = "dry_run"
	}
	entry := data.HistoryEntry{ConnectionID: t.conn.ID, Database: t.database, Schema: t.schema, SQL: in.SQL,
		Status: status, DurationMs: elapsed.Milliseconds(), ExecutedAt: time.Now()}
	if res != nil {
		entry.RowCount = int64(len(res.Rows))
		if res.Affected != nil {
			entry.RowCount = *res.Affected
		}
	}
	if err := a.data.AddHistory(context.WithoutCancel(ctx), rc.User.ID, entry); err != nil {
		a.log.Error("query history write failed", "error", err)
	}
	rc.note("duration_ms", elapsed.Milliseconds())
	if wasCancelled {
		rc.Result = "cancelled"
		return &Error{Status: http.StatusConflict, Code: "query_cancelled", Message: "the statement was cancelled"}
	}
	if runErr != nil {
		if errors.Is(runErr, context.DeadlineExceeded) {
			return errorf(http.StatusGatewayTimeout, "database_timeout", "the statement did not finish in time")
		}
		return dbError(rc, runErr)
	}
	res.DurationMs = elapsed.Milliseconds()
	if res.Affected != nil {
		rc.note("affected", *res.Affected)
	} else {
		rc.note("rows", len(res.Rows))
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

// runStatement runs one classified statement. Reads run in a read-only
// transaction; a dry run runs in a transaction that is rolled back.
func (a *API) runStatement(ctx context.Context, conn *sql.Conn, t *target, info sqlexec.Info, in sqlRun, stop context.CancelFunc) (*sqlResult, error) {
	res := &sqlResult{Kind: info.Kind.String(), Keyword: info.Keyword, Columns: []sqlColumn{}, Rows: [][]*string{},
		Truncated: [][2]int{}, DryRun: in.DryRun}
	var q queryer = conn
	// Only reads and dry runs may be stopped early: stopping a write that
	// returns rows would roll it back.
	discardable := info.Kind == sqlexec.Read || in.DryRun || info.Discard
	if discardable {
		tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: info.Kind == sqlexec.Read})
		if err != nil {
			return nil, err
		}
		defer func() { _ = tx.Rollback() }()
		q = tx
	}
	// Structure statements go through Query as well: some of them return
	// rows (CHECK TABLE, ANALYZE TABLE on MariaDB).
	if !info.Returns && info.Kind != sqlexec.Structure {
		n, err := execStatement(ctx, t.drv, conn, q, in.SQL)
		if err != nil {
			return nil, err
		}
		res.Affected = &n
		return res, nil
	}
	rows, err := q.QueryContext(ctx, in.SQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	types, err := rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	for _, ct := range types {
		res.Columns = append(res.Columns, sqlColumn{Name: ct.Name(), Type: strings.ToLower(ct.DatabaseTypeName())})
	}
	vals := make([]any, len(types))
	ptrs := make([]any, len(types))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	size := 0
	for rows.Next() {
		if len(res.Rows) == in.Limit || size > maxSQLResultBytes {
			res.HasMore = true
			if discardable {
				stop()
				return res, nil
			}
			continue // let the write finish; its further rows are dropped
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make([]*string, len(vals))
		for i, v := range vals {
			s, ok := formatValue(v, res.Columns[i].Type, t.drv.Engine())
			if !ok {
				continue
			}
			// A plan in JSON is read as a whole, up to the result limit.
			whole := (info.Keyword == "EXPLAIN" || info.Keyword == "ANALYZE") && len(vals) == 1
			switch {
			case whole && len(s) > maxSQLResultBytes:
				s = strings.ToValidUTF8(s[:maxSQLResultBytes], "")
				res.Truncated = append(res.Truncated, [2]int{len(res.Rows), i})
			case !whole && utf8.RuneCountInString(s) > sqlgen.MaxCellChars:
				s = string([]rune(s)[:sqlgen.MaxCellChars])
				res.Truncated = append(res.Truncated, [2]int{len(res.Rows), i})
			}
			size += len(s)
			row[i] = &s
		}
		res.Rows = append(res.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return res, nil
}

// formatValue turns a value from the driver into text; false means NULL.
func formatValue(v any, dbType string, engine driver.Engine) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", false
	case []byte:
		if isBinaryType(dbType) || !utf8.Valid(x) {
			return hexText(x, engine), true
		}
		return string(x), true
	case string:
		return x, true
	case int64:
		return strconv.FormatInt(x, 10), true
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64), true
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32), true
	case bool:
		return strconv.FormatBool(x), true
	case time.Time:
		switch dbType {
		case "date":
			return x.Format(time.DateOnly), true
		case "timestamptz":
			return x.Format("2006-01-02 15:04:05.999999Z07:00"), true
		}
		return x.Format("2006-01-02 15:04:05.999999"), true
	}
	return fmt.Sprint(v), true
}

func isBinaryType(t string) bool {
	switch t {
	case "bytea", "blob", "tinyblob", "mediumblob", "longblob", "binary", "varbinary", "geometry":
		return true
	}
	return false
}

// hexText writes bytes the way the engine prints them: \x... or 0x....
func hexText(b []byte, engine driver.Engine) string {
	if len(b) > sqlgen.MaxCellChars/2 {
		b = b[:sqlgen.MaxCellChars/2+1]
	}
	if engine == driver.MariaDB {
		return "0x" + strings.ToUpper(hex.EncodeToString(b))
	}
	return `\x` + hex.EncodeToString(b)
}

type sqlCancel struct {
	QueryID string `json:"query_id"`
}

func (a *API) postSQLCancel(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in sqlCancel
	if err := decode(r, &in); err != nil {
		return err
	}
	if !queryIDPattern.MatchString(in.QueryID) {
		return invalid("query_id", "query id must be 1 to 64 letters, digits, - or _")
	}
	rc.Target = "query:" + in.QueryID
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	// Only the user's own statements can be found, so nobody can stop
	// someone else's query by guessing its id.
	if !a.running.Cancel(ctx, rc.User.ID, in.QueryID) {
		return errNotFound
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) getCompletion(w http.ResponseWriter, r *http.Request, rc *Req) error {
	q := r.URL.Query()
	t, _, err := a.editorTarget(r, rc, q.Get("database"), q.Get("schema"))
	if err != nil {
		return err
	}
	if t.drv.HasSchemas() && t.schema == "" {
		return invalid("schema", "schema is required")
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	db, _, err := a.openDB(ctx, rc, t.conn, t.database)
	if err != nil {
		return dbError(rc, err)
	}
	tables, err := t.drv.TableColumns(ctx, db, t.database, t.schema)
	if err != nil {
		return dbError(rc, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"tables": tables})
	return nil
}

func (a *API) getSQLHistory(w http.ResponseWriter, r *http.Request, rc *Req) error {
	q := r.URL.Query()
	limit := defaultHistoryRows
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 500 {
			return invalid("limit", "limit must be 1 to 500")
		}
		limit = n
	}
	connID := q.Get("connection_id")
	if len(connID) > 64 {
		return invalid("connection_id", "connection id is too long")
	}
	list, err := a.data.History(r.Context(), rc.User.ID, connID, limit)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, list)
	return nil
}

func (a *API) deleteSQLHistory(w http.ResponseWriter, r *http.Request, rc *Req) error {
	if err := a.data.ClearHistory(r.Context(), rc.User.ID); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type savedQueryInput struct {
	Name         string `json:"name"`
	SQL          string `json:"sql"`
	ConnectionID string `json:"connection_id"`
	Database     string `json:"database"`
}

func (a *API) checkSavedQuery(rc *Req, in *savedQueryInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > maxSavedQueryName {
		return invalid("name", "name must be 1 to %d characters", maxSavedQueryName)
	}
	if strings.TrimSpace(in.SQL) == "" || len(in.SQL) > maxSQLBytes {
		return invalid("sql", "the statement must be 1 byte to 256 KiB")
	}
	if len(in.Database) > 128 {
		return invalid("database", "database name is too long")
	}
	// A saved query may point at a connection only while the user sees it.
	if in.ConnectionID != "" && !rc.Principal.CanSeeConnection(in.ConnectionID) {
		return invalid("connection_id", "unknown connection")
	}
	rc.Target = "saved_query:" + in.Name
	return nil
}

func (a *API) storeSavedQuery(w http.ResponseWriter, r *http.Request, rc *Req, id string, in savedQueryInput, status int) error {
	q := &data.SavedQuery{ID: id, Name: in.Name, SQL: in.SQL, ConnectionID: in.ConnectionID, Database: in.Database}
	if err := a.data.SaveQuery(r.Context(), rc.User.ID, q); err != nil {
		if data.IsUniqueViolation(err) {
			return &Error{Status: http.StatusConflict, Code: "name_taken", Field: "name", Message: "a saved query with this name exists"}
		}
		return err
	}
	saved, err := a.data.SavedQuery(r.Context(), rc.User.ID, id)
	if err != nil {
		return err
	}
	writeJSON(w, status, saved)
	return nil
}

func (a *API) getSavedQueries(w http.ResponseWriter, r *http.Request, rc *Req) error {
	list, err := a.data.SavedQueries(r.Context(), rc.User.ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, list)
	return nil
}

func (a *API) postSavedQuery(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in savedQueryInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := a.checkSavedQuery(rc, &in); err != nil {
		return err
	}
	return a.storeSavedQuery(w, r, rc, auth.NewID(), in, http.StatusCreated)
}

func (a *API) putSavedQuery(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in savedQueryInput
	if err := decode(r, &in); err != nil {
		return err
	}
	id := pathParam(r, "id")
	if _, err := a.data.SavedQuery(r.Context(), rc.User.ID, id); errors.Is(err, store.ErrNotFound) {
		return errNotFound
	} else if err != nil {
		return err
	}
	if err := a.checkSavedQuery(rc, &in); err != nil {
		return err
	}
	return a.storeSavedQuery(w, r, rc, id, in, http.StatusOK)
}

func (a *API) deleteSavedQuery(w http.ResponseWriter, r *http.Request, rc *Req) error {
	id := pathParam(r, "id")
	rc.Target = "saved_query:" + id
	if err := a.data.DeleteSavedQuery(r.Context(), rc.User.ID, id); errors.Is(err, store.ErrNotFound) {
		return errNotFound
	} else if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
