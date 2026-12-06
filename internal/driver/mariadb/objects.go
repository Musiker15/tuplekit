// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"encoding/json"
	"errors"
	"strings"

	mysqldrv "github.com/go-sql-driver/mysql"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// SchemaObjects implements driver.SchemaObjectReader. Sequences are tables
// in MariaDB; they are listed here and not with the tables.
func (Driver) SchemaObjects(ctx context.Context, db *sql.DB, database, _, query string) ([]driver.SchemaObject, error) {
	rows, err := db.QueryContext(ctx, `
SELECT * FROM (
  SELECT LOWER(ROUTINE_TYPE) AS kind, ROUTINE_NAME AS name, '' AS tbl, COALESCE(DTD_IDENTIFIER, '') AS detail, ROUTINE_COMMENT AS note
  FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = ? AND ROUTINE_TYPE IN ('FUNCTION', 'PROCEDURE')
  UNION ALL
  SELECT 'trigger', TRIGGER_NAME, EVENT_OBJECT_TABLE, CONCAT(ACTION_TIMING, ' ', EVENT_MANIPULATION), ''
  FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = ?
  UNION ALL
  SELECT 'event', EVENT_NAME, '', LOWER(STATUS), EVENT_COMMENT
  FROM information_schema.EVENTS WHERE EVENT_SCHEMA = ?
  UNION ALL
  SELECT 'sequence', TABLE_NAME, '', '', TABLE_COMMENT
  FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_TYPE = 'SEQUENCE'
) o
WHERE ? = '' OR LOCATE(LOWER(?), LOWER(o.name)) > 0
ORDER BY 1, 2
LIMIT ?`, database, database, database, database, query, query, driver.MaxSchemaObjects)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.SchemaObject{}
	for rows.Next() {
		o := driver.SchemaObject{Schema: database}
		if err := rows.Scan(&o.Kind, &o.Name, &o.Table, &o.Detail, &o.Comment); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// unmarshalProperties reads the JSON array of key and value pairs the
// definition queries build.
func unmarshalProperties(raw string, out *[]driver.Property) error {
	*out = []driver.Property{}
	return json.Unmarshal([]byte(raw), out)
}

// isAccessDenied reports errors for missing rights on an object.
func isAccessDenied(err error) bool {
	var me *mysqldrv.MySQLError
	if !errors.As(err, &me) {
		return false
	}
	switch me.Number {
	case 1044, 1142, 1370, 1227: // database, table, routine, privilege
		return true
	}
	return false
}

// showCreate maps a kind to the SHOW CREATE statement and the column that
// holds the definition.
var showCreate = map[string][2]string{
	driver.KindFunction:  {"SHOW CREATE FUNCTION ", "Create Function"},
	driver.KindProcedure: {"SHOW CREATE PROCEDURE ", "Create Procedure"},
	driver.KindTrigger:   {"SHOW CREATE TRIGGER ", "SQL Original Statement"},
	driver.KindEvent:     {"SHOW CREATE EVENT ", "Create Event"},
	driver.KindSequence:  {"SHOW CREATE SEQUENCE ", "Create Table"},
	driver.KindView:      {"SHOW CREATE VIEW ", "Create View"},
}

// ObjectDefinition implements driver.SchemaObjectReader. The details come
// from information_schema, the definition from SHOW CREATE, which needs
// more rights; without them it stays empty. Trigger and sequence names are
// case-sensitive on most systems while information_schema compares them
// without case, so they are compared in binary; routine and event names are
// case-insensitive in MariaDB.
func (d Driver) ObjectDefinition(ctx context.Context, db *sql.DB, database, _, kind, name, _ string) (driver.ObjectDefinition, bool, error) {
	def := driver.ObjectDefinition{Object: driver.SchemaObject{Kind: kind, Schema: database}, Properties: []driver.Property{}}
	var row *sql.Row
	switch kind {
	case driver.KindFunction, driver.KindProcedure:
		row = db.QueryRowContext(ctx, `
SELECT ROUTINE_NAME, '', COALESCE(DTD_IDENTIFIER, ''), ROUTINE_COMMENT,
       JSON_ARRAY(JSON_OBJECT('key', 'returns', 'value', COALESCE(DTD_IDENTIFIER, '')),
                  JSON_OBJECT('key', 'security', 'value', LOWER(SECURITY_TYPE)),
                  JSON_OBJECT('key', 'deterministic', 'value', IF(IS_DETERMINISTIC = 'YES', 'yes', 'no')),
                  JSON_OBJECT('key', 'data_access', 'value', SQL_DATA_ACCESS),
                  JSON_OBJECT('key', 'definer', 'value', DEFINER))
FROM information_schema.ROUTINES
WHERE ROUTINE_SCHEMA = ? AND ROUTINE_NAME = ? AND ROUTINE_TYPE = UPPER(?)`, database, name, kind)
	case driver.KindTrigger:
		row = db.QueryRowContext(ctx, `
SELECT TRIGGER_NAME, EVENT_OBJECT_TABLE, CONCAT(ACTION_TIMING, ' ', EVENT_MANIPULATION), '',
       JSON_ARRAY(JSON_OBJECT('key', 'table', 'value', EVENT_OBJECT_TABLE),
                  JSON_OBJECT('key', 'timing', 'value', CONCAT(ACTION_TIMING, ' ', EVENT_MANIPULATION)),
                  JSON_OBJECT('key', 'definer', 'value', DEFINER))
FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = ? AND BINARY TRIGGER_NAME = ?`, database, name)
	case driver.KindEvent:
		row = db.QueryRowContext(ctx, `
SELECT EVENT_NAME, '', LOWER(STATUS), EVENT_COMMENT,
       JSON_ARRAY(JSON_OBJECT('key', 'status', 'value', LOWER(STATUS)),
                  JSON_OBJECT('key', 'schedule', 'value', IF(EVENT_TYPE = 'ONE TIME', CONCAT('AT ', EXECUTE_AT),
                                                             CONCAT('EVERY ', INTERVAL_VALUE, ' ', INTERVAL_FIELD))),
                  JSON_OBJECT('key', 'starts', 'value', COALESCE(STARTS, '')),
                  JSON_OBJECT('key', 'ends', 'value', COALESCE(ENDS, '')),
                  JSON_OBJECT('key', 'on_completion', 'value', ON_COMPLETION),
                  JSON_OBJECT('key', 'definer', 'value', DEFINER))
FROM information_schema.EVENTS WHERE EVENT_SCHEMA = ? AND EVENT_NAME = ?`, database, name)
	case driver.KindSequence:
		row = db.QueryRowContext(ctx, `
SELECT TABLE_NAME, '', '', TABLE_COMMENT, JSON_ARRAY()
FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND BINARY TABLE_NAME = ? AND TABLE_TYPE = 'SEQUENCE'`, database, name)
	case driver.KindView:
		row = db.QueryRowContext(ctx, `
SELECT TABLE_NAME, '', '', '',
       JSON_ARRAY(JSON_OBJECT('key', 'security', 'value', LOWER(SECURITY_TYPE)),
                  JSON_OBJECT('key', 'check_option', 'value', IF(CHECK_OPTION = 'NONE', '', LOWER(CHECK_OPTION))),
                  JSON_OBJECT('key', 'algorithm', 'value', LOWER(ALGORITHM)),
                  JSON_OBJECT('key', 'definer', 'value', DEFINER))
FROM information_schema.VIEWS WHERE TABLE_SCHEMA = ? AND BINARY TABLE_NAME = ?`, database, name)
	default:
		return def, false, nil
	}
	var props string
	err := row.Scan(&def.Object.Name, &def.Object.Table, &def.Object.Detail, &def.Object.Comment, &props)
	if errors.Is(err, sql.ErrNoRows) {
		return def, false, nil
	}
	if err != nil {
		return def, false, err
	}
	if err := unmarshalProperties(props, &def.Properties); err != nil {
		return def, false, err
	}
	text, err := d.showCreate(ctx, db, kind, database, def.Object.Name)
	if err != nil {
		return def, false, err
	}
	def.Definition = text
	return def, true, nil
}

// showCreate reads the definition with SHOW CREATE. The names are quoted by
// the server on a connection that is discarded afterwards, because
// QuoteValues changes its sql_mode. Missing rights leave it empty.
func (d Driver) showCreate(ctx context.Context, db *sql.DB, kind, database, name string) (string, error) {
	sc := showCreate[kind]
	conn, err := db.Conn(ctx)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = conn.Raw(func(any) error { return sqldriver.ErrBadConn })
		_ = conn.Close()
	}()
	q, err := d.QuoteValues(ctx, conn, []driver.QuoteItem{{Kind: driver.QuoteIdent, Value: database}, {Kind: driver.QuoteIdent, Value: name}})
	if err != nil {
		return "", err
	}
	rows, err := conn.QueryContext(ctx, sc[0]+q[0]+"."+q[1])
	if noProcess(err) || isAccessDenied(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return "", err
	}
	if !rows.Next() {
		return "", rows.Err()
	}
	vals := make([]sql.NullString, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return "", err
	}
	for i, c := range cols {
		if strings.EqualFold(c, sc[1]) {
			return vals[i].String, nil
		}
	}
	return "", nil
}

// ExecOne implements driver.SchemaObjectReader. The connection does not
// allow multiple statements (Open), so the server refuses a second one.
// Routines, triggers and events cannot be prepared in MariaDB. MariaDB has
// no overloading, so the name alone tells which object is replaced; MariaDB
// cannot roll back structure changes, so the caller checks the name.
func (Driver) ExecOne(ctx context.Context, conn *sql.Conn, _, query string, _ *driver.SchemaObject) error {
	_, err := conn.ExecContext(ctx, query)
	return err
}
