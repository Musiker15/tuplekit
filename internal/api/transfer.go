// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	sqldriver "database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/sqlexec"
	"github.com/Musiker15/tuplekit/internal/sqlgen"
	"github.com/Musiker15/tuplekit/internal/transfer"
)

// Limits of import and export. The reverse proxy examples allow the same
// body size (client_max_body_size, LimitRequestBody) and time.
const (
	maxTransferBytes = 1 << 30
	transferTimeout  = time.Hour
	maxScriptStmt    = 16 << 20
	maxImportParams  = 60000
	maxImportBatch   = 500
)

func delimiterOf(s string) (rune, error) {
	switch s {
	case "", ",", "comma":
		return ',', nil
	case ";", "semicolon":
		return ';', nil
	case "tab", "\t":
		return '\t', nil
	}
	return 0, invalid("delimiter", "delimiter must be comma, semicolon or tab")
}

// contentDisposition names a download; non-ASCII names go into filename*.
func contentDisposition(name string) string {
	plain := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, name)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, plain, url.PathEscape(name))
}

func (a *API) getExport(w http.ResponseWriter, r *http.Request, rc *Req) error {
	q := r.URL.Query()
	format := q.Get("format")
	if format != "csv" && format != "json" && format != "sql" {
		return invalid("format", "format must be csv, json or sql")
	}
	delim, err := delimiterOf(q.Get("delimiter"))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), transferTimeout)
	defer cancel()
	t, db, tb, err := a.loadTable(ctx, r, rc, tableRef{Database: q.Get("database"), Schema: q.Get("schema"), Table: q.Get("table")}, authz.Read)
	if err != nil {
		return err
	}
	st, err := sqlgen.Export(t.drv, tb)
	if err != nil {
		return genError(err)
	}
	rc.Statement = st.SQL
	rc.note("format", format)
	tx, err := t.drv.ReadOnlyTx(ctx, db)
	if err != nil {
		return dbError(rc, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := t.drv.StatementTimeout(ctx, tx, transferTimeout); err != nil {
		return dbError(rc, err)
	}
	rows, err := tx.QueryContext(ctx, st.SQL)
	if err != nil {
		return dbError(rc, err)
	}
	defer rows.Close()

	names := make([]string, len(tb.Columns))
	quoted := make([]string, len(tb.Columns))
	for i, c := range tb.Columns {
		names[i] = c.Name
		quoted[i], _ = t.drv.QuoteIdentifier(c.Name)
	}
	var write func([]*string) error
	var finish func() error
	contentType := map[string]string{"csv": "text/csv; charset=utf-8", "json": "application/json; charset=utf-8", "sql": "application/sql; charset=utf-8"}[format]
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", contentDisposition(tb.Name+"."+format))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	switch format {
	case "csv":
		cw := transfer.NewCSVWriter(w, delim)
		if err := cw.WriteHeader(names); err != nil {
			return a.abortTransfer(rc, err)
		}
		write, finish = cw.Write, cw.Flush
	case "json":
		jw, err := transfer.NewJSONWriter(w, names)
		if err != nil {
			return a.abortTransfer(rc, err)
		}
		write, finish = jw.Write, jw.Close
	default:
		table, _ := t.drv.QualifiedName(tb.Database, tb.Schema, tb.Name)
		sw := transfer.NewSQLWriter(w, t.drv.Engine(), table, tb.Columns, quoted)
		if err := sw.Comment(fmt.Sprintf("Export of %s by Tuplekit at %s", tb.Name, time.Now().UTC().Format(time.RFC3339))); err != nil {
			return a.abortTransfer(rc, err)
		}
		write, finish = sw.Write, sw.Flush
	}
	vals := make([]sql.NullString, len(tb.Columns))
	ptrs := make([]any, len(vals))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	row := make([]*string, len(vals))
	count := 0
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return a.abortTransfer(rc, err)
		}
		for i, v := range vals {
			row[i] = nil
			if v.Valid {
				s := v.String
				row[i] = &s
			}
		}
		if err := write(row); err != nil {
			return a.abortTransfer(rc, err)
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return a.abortTransfer(rc, err)
	}
	if err := finish(); err != nil {
		return a.abortTransfer(rc, err)
	}
	rc.note("rows", count)
	return nil
}

// abortTransfer ends a download that broke off after the headers went out.
func (a *API) abortTransfer(rc *Req, err error) error {
	rc.Result = "error"
	rc.note("detail", truncate(err.Error(), 300))
	rc.abort = true
	return nil
}

// importer collects rows and inserts them in batches.
type importer struct {
	d       driver.Driver
	tb      sqlgen.Table
	tx      *sql.Tx
	cols    []driver.Column
	batch   [][]*string
	first   int // record number of the first row in the batch
	count   int
	example string
}

func (im *importer) setColumns(names []string) error {
	if len(names) == 0 {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "import_invalid", Message: "the file names no columns"}
	}
	seen := map[string]bool{}
	cols := make([]driver.Column, len(names))
	for i, n := range names {
		c, err := im.tb.Importable(n)
		if err != nil {
			return genError(err)
		}
		if seen[c.Name] {
			return &Error{Status: http.StatusUnprocessableEntity, Code: "import_invalid", Message: fmt.Sprintf("column %q appears twice", n)}
		}
		seen[c.Name] = true
		cols[i] = c
	}
	im.cols = cols
	return nil
}

func (im *importer) add(ctx context.Context, record int, row []*string) error {
	for i, c := range im.cols {
		if row[i] != nil && c.Kind == driver.KindBinary && im.d.Engine() == driver.MariaDB && !strings.HasPrefix(*row[i], "0x") {
			return &Error{Status: http.StatusUnprocessableEntity, Code: "import_invalid",
				Message: fmt.Sprintf("record %d: binary column %q needs hex starting with 0x", record, c.Name)}
		}
	}
	if len(im.batch) == 0 {
		im.first = record
	}
	im.batch = append(im.batch, row)
	size := maxImportParams / len(im.cols)
	if size > maxImportBatch {
		size = maxImportBatch
	}
	if len(im.batch) >= size {
		return im.flush(ctx)
	}
	return nil
}

func (im *importer) flush(ctx context.Context) error {
	if len(im.batch) == 0 {
		return nil
	}
	st, err := sqlgen.InsertRows(im.d, im.tb, im.cols, im.batch)
	if err != nil {
		return genError(err)
	}
	if im.example == "" {
		im.example = st.SQL
	}
	if _, err := im.tx.ExecContext(ctx, st.SQL, st.Params...); err != nil {
		return &Error{Status: http.StatusBadGateway, Code: "database_error",
			Message: truncate(fmt.Sprintf("records %d to %d: %v", im.first, im.first+len(im.batch)-1, err), 1000)}
	}
	im.count += len(im.batch)
	im.batch = im.batch[:0]
	return nil
}

func bodyError(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return errorf(http.StatusRequestEntityTooLarge, "import_too_large", "the file is larger than 1 GiB")
	}
	if errors.Is(err, transfer.ErrSyntax) || errors.Is(err, transfer.ErrJSON) || errors.Is(err, sqlexec.ErrScript) {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "import_invalid", Message: truncate(err.Error(), 1000)}
	}
	return err
}

func (a *API) postImport(w http.ResponseWriter, r *http.Request, rc *Req) error {
	q := r.URL.Query()
	format := q.Get("format")
	if format != "csv" && format != "json" {
		return invalid("format", "format must be csv or json")
	}
	delim, err := delimiterOf(q.Get("delimiter"))
	if err != nil {
		return err
	}
	header := q.Get("header") != "false"
	emptyIsNull := q.Get("empty") != "text"
	ctx, cancel := context.WithTimeout(r.Context(), transferTimeout)
	defer cancel()
	t, db, tb, err := a.loadTable(ctx, r, rc, tableRef{Database: q.Get("database"), Schema: q.Get("schema"), Table: q.Get("table")}, authz.Write)
	if err != nil {
		return err
	}
	rc.note("format", format)
	body := http.MaxBytesReader(w, r.Body, maxTransferBytes)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return dbError(rc, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := t.drv.StatementTimeout(ctx, tx, transferTimeout); err != nil {
		return dbError(rc, err)
	}
	im := &importer{d: t.drv, tb: tb, tx: tx}
	if format == "csv" {
		err = im.readCSV(ctx, transfer.NewCSVReader(body, delim), header, emptyIsNull)
	} else {
		err = im.readJSON(ctx, transfer.NewJSONReader(body))
	}
	if err == nil {
		err = im.flush(ctx)
	}
	rc.Statement = im.example
	if err != nil {
		rc.note("rows_before_error", im.count)
		if e := asAPIError(err); e != nil && e.Code == "database_error" {
			rc.Result = "error"
			rc.note("detail", truncate(e.Message, 300))
		}
		return bodyError(err)
	}
	if err := tx.Commit(); err != nil {
		return dbError(rc, err)
	}
	rc.note("rows", im.count)
	writeJSON(w, http.StatusOK, map[string]any{"rows": im.count})
	return nil
}

func (im *importer) readCSV(ctx context.Context, cr *transfer.CSVReader, header, emptyIsNull bool) error {
	if header {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return &Error{Status: http.StatusUnprocessableEntity, Code: "import_invalid", Message: "the file is empty"}
		}
		if err != nil {
			return err
		}
		names := make([]string, len(rec))
		for i, f := range rec {
			names[i] = f.Value
		}
		if err := im.setColumns(names); err != nil {
			return err
		}
	} else {
		var names []string
		for _, c := range im.tb.Columns {
			if _, err := im.tb.Importable(c.Name); err == nil {
				names = append(names, c.Name)
			}
		}
		if err := im.setColumns(names); err != nil {
			return err
		}
	}
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if len(rec) == 1 && !rec[0].Quoted && rec[0].Value == "" {
			continue // a blank line
		}
		if len(rec) != len(im.cols) {
			return &Error{Status: http.StatusUnprocessableEntity, Code: "import_invalid",
				Message: fmt.Sprintf("line %d has %d fields, expected %d", cr.Line(), len(rec), len(im.cols))}
		}
		row := make([]*string, len(rec))
		for i, f := range rec {
			if !f.Quoted && ((emptyIsNull && f.Value == "") || f.Value == `\N`) {
				continue
			}
			v := f.Value
			row[i] = &v
		}
		if err := im.add(ctx, cr.Line(), row); err != nil {
			return err
		}
	}
}

func (im *importer) readJSON(ctx context.Context, jr *transfer.JSONReader) error {
	var names []string
	for {
		obj, err := jr.Read()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		// Columns in table order; objects with other keys start a new batch.
		var keys []string
		for _, c := range im.tb.Columns {
			if _, ok := obj[c.Name]; ok {
				keys = append(keys, c.Name)
			}
		}
		if len(keys) != len(obj) {
			for k := range obj {
				if _, err := im.tb.Importable(k); err != nil {
					return genError(err)
				}
			}
		}
		if strings.Join(keys, "\x00") != strings.Join(names, "\x00") || im.cols == nil {
			if err := im.flush(ctx); err != nil {
				return err
			}
			if err := im.setColumns(keys); err != nil {
				return err
			}
			names = keys
		}
		row := make([]*string, len(keys))
		for i, k := range keys {
			row[i] = obj[k]
		}
		if err := im.add(ctx, jr.Index(), row); err != nil {
			return err
		}
	}
}

// postScript runs an SQL file. The file is stored first and checked
// completely (every statement against the role, UPDATE and DELETE without
// WHERE against the confirmation) before the first statement runs.
func (a *API) postScript(w http.ResponseWriter, r *http.Request, rc *Req) error {
	q := r.URL.Query()
	confirm := q.Get("confirm_unbounded") == "true"
	queryID := q.Get("query_id")
	if queryID != "" && !queryIDPattern.MatchString(queryID) {
		return invalid("query_id", "query id must be 1 to 64 letters, digits, - or _")
	}
	t, level, err := a.editorTarget(r, rc, q.Get("database"), q.Get("schema"))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), transferTimeout)
	defer cancel()

	dir := filepath.Join(a.cfg.DataDir, "tmp")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "script-*.sql")
	if err != nil {
		return err
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}()
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(f, hash), http.MaxBytesReader(w, r.Body, maxTransferBytes))
	if err != nil {
		return bodyError(err)
	}
	rc.note("bytes", size)
	rc.note("sha256", hex.EncodeToString(hash.Sum(nil)))

	syn := syntaxOf(t.drv)
	read := func(mode sqlexec.Mode, fn func(stmt string, line int) error) error {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		return sqlexec.SplitIn(f, syn, maxScriptStmt, mode, fn)
	}
	// Pass 1: check every statement before anything runs.
	// A statement may change how the session reads strings for the ones
	// after it; modes tracks how the session may read them.
	total := 0
	var preview strings.Builder
	check := func(start sqlexec.Mode) error {
		total = 0
		preview.Reset()
		modes := []sqlexec.Mode{start}
		return read(start, func(stmt string, line int) error {
			info := sqlexec.ClassifyAll(stmt, syn, modes)
			modes = sqlexec.ModesAfter(stmt, syn, modes)
			return checkScriptStatement(rc, t, level, confirm, stmt, line, info, &preview, &total)
		})
	}
	err = check(sqlexec.Mode{})
	rc.Statement = preview.String()
	rc.note("statements", total)
	if err != nil {
		return bodyError(err)
	}

	// Pass 2: run them on one connection that never returns to the pool.
	db, _, err := a.openDB(ctx, rc, t.conn, t.database)
	if err != nil {
		return dbError(rc, err)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return dbError(rc, err)
	}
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
	if err := t.drv.SessionTimeout(ctx, conn, transferTimeout); err != nil {
		return dbError(rc, err)
	}
	// Check the file again the way this session reads strings.
	mode, err := lexMode(ctx, conn, t.drv)
	var refused *Error
	if errors.As(err, &refused) {
		return refused
	} else if err != nil {
		return dbError(rc, err)
	}
	if mode != (sqlexec.Mode{}) {
		err := check(mode)
		rc.Statement = preview.String()
		rc.note("statements", total)
		if err != nil {
			return bodyError(err)
		}
	}
	qctx, qcancel := context.WithCancel(ctx)
	defer qcancel()
	if queryID != "" {
		run := &sqlexec.Running{UserID: rc.User.ID, Cancel: qcancel}
		if sid, err := t.drv.SessionID(ctx, conn); err == nil {
			run.Kill = func(kctx context.Context) error { return t.drv.CancelSession(kctx, db, sid) }
		}
		if !a.running.Add(queryID, run) {
			return &Error{Status: http.StatusConflict, Code: "query_id_in_use", Field: "query_id", Message: "a statement with this id is still running"}
		}
		defer a.running.Remove(rc.User.ID, queryID)
	}
	var exec interface {
		ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	} = conn
	var tx *sql.Tx
	if !t.drv.DDLCommits() {
		// PostgreSQL: the whole file is one transaction.
		if tx, err = conn.BeginTx(qctx, nil); err != nil {
			return dbError(rc, err)
		}
		defer func() { _ = tx.Rollback() }()
		exec = tx
	}
	done := 0
	var live interface {
		QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	} = conn
	if tx != nil {
		live = tx
	}
	// An earlier statement may have changed how the session reads text in
	// ways no text shows. On MariaDB only a structure change can do that
	// (SET, PREPARE, EXECUTE; routines restore sql_mode and the character
	// set), so the live mode is read again after one and every statement is
	// checked in it. On PostgreSQL any function may call set_config, so the
	// live mode is read before each statement whose rights depend on it.
	stale, now := false, mode
	err = read(mode, func(stmt string, line int) error {
		mariadb := syn == sqlexec.MariaDB
		sensitive := !mariadb && sqlexec.LexSensitive(stmt, syn)
		if mariadb && stale || sensitive {
			var lerr error
			if now, lerr = lexMode(qctx, live, t.drv); lerr != nil {
				return lerr
			}
		}
		info := sqlexec.ClassifyIn(stmt, syn, now)
		if mariadb || sensitive {
			var ignored strings.Builder
			var n int
			if err := checkScriptStatement(rc, t, level, confirm, stmt, line, info, &ignored, &n); err != nil {
				return err
			}
		}
		stale = info.Kind == sqlexec.Structure
		if _, err := execStatement(qctx, t.drv, conn, exec, stmt); err != nil {
			return fmt.Errorf("line %d: %w", line, err)
		}
		done++
		return nil
	})
	if err == nil && tx != nil {
		err = tx.Commit()
	}
	rc.note("executed", done)
	if err != nil {
		if tx == nil && done > 0 {
			rc.Result = "error"
			return &Error{Status: http.StatusBadGateway, Code: "script_partly_applied", Message: truncate(fmt.Sprintf(
				"statement %d of %d failed, the ones before it are saved: %v", done+1, total, err), 1000)}
		}
		if errors.Is(err, context.Canceled) && r.Context().Err() == nil {
			rc.Result = "cancelled"
			return &Error{Status: http.StatusConflict, Code: "query_cancelled", Message: "the file was stopped; nothing was saved"}
		}
		// A statement refused in the live check: nothing was saved.
		if errors.As(err, &refused) {
			return refused
		}
		return dbError(rc, err)
	}
	if tx == nil {
		done = total
	}
	writeJSON(w, http.StatusOK, map[string]any{"statements": total, "executed": done})
	return nil
}

// checkScriptStatement refuses a statement of an SQL file that cannot be
// run as it is or that the role does not allow, and adds it to the preview.
func checkScriptStatement(rc *Req, t *target, level authz.Level, confirm bool, stmt string, line int,
	info sqlexec.Info, preview *strings.Builder, total *int) error {
	at := fmt.Sprintf("line %d: ", line)
	switch {
	case info.Statements != 1:
		return &Error{Status: http.StatusUnprocessableEntity, Code: "import_invalid", Message: at + "cannot separate this statement"}
	case strings.HasPrefix(stmt, `\`):
		return &Error{Status: http.StatusUnprocessableEntity, Code: "script_unsupported", Message: at + "psql commands such as \\connect are not supported"}
	case info.Keyword == "COPY" && strings.Contains(strings.ToUpper(stmt), "STDIN"):
		return &Error{Status: http.StatusUnprocessableEntity, Code: "script_unsupported", Message: at + "COPY ... FROM stdin is not supported; export with pg_dump --inserts"}
	case level < neededLevel(info.Kind):
		return &Error{Status: http.StatusForbidden, Code: "statement_not_allowed",
			Message: at + fmt.Sprintf("your role does not allow %s statements on this database", info.Kind)}
	case info.Unbounded && !confirm:
		return &Error{Status: http.StatusUnprocessableEntity, Code: "confirm_unbounded", Message: at + info.Keyword + " without WHERE changes every row; confirm to run the file"}
	case !t.drv.DDLCommits() && endsTransaction(stmt):
		return &Error{Status: http.StatusUnprocessableEntity, Code: "script_unsupported", Message: at + "the file runs in one transaction, so it may not begin or end one"}
	}
	if err := serverStatementAllowed(rc, t, info, at); err != nil {
		return err
	}
	if preview.Len() < 4000 {
		preview.WriteString(truncate(stmt, 4000-preview.Len()) + ";\n")
	}
	*total++
	return nil
}

// endsTransaction tells whether a PostgreSQL statement begins or ends a
// transaction. A file runs in one transaction; COMMIT inside it would save
// half the file, ROLLBACK would drop what ran before.
func endsTransaction(stmt string) bool {
	toks := sqlexec.Tokens(stmt, sqlexec.Postgres)
	if len(toks) == 0 {
		return false
	}
	switch toks[0].Text {
	case "BEGIN", "START", "COMMIT", "END", "ABORT":
		return true
	case "ROLLBACK":
		// ROLLBACK [WORK | TRANSACTION] TO SAVEPOINT stays inside.
		i := 1
		if i < len(toks) && (toks[i].Text == "WORK" || toks[i].Text == "TRANSACTION") {
			i++
		}
		return i >= len(toks) || toks[i].Text != "TO"
	case "PREPARE":
		return len(toks) > 1 && toks[1].Text == "TRANSACTION"
	}
	return false
}
