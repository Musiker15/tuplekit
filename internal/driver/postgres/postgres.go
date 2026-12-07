// SPDX-License-Identifier: AGPL-3.0-only

// Package postgres implements the driver for PostgreSQL 17 and newer.
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// MinMajor is the oldest supported major version.
const MinMajor = 17

// maxIdentifierBytes is NAMEDATALEN - 1. Longer names are silently truncated
// by PostgreSQL, so they are rejected instead.
const maxIdentifierBytes = 63

func init() { driver.Register(Driver{}) }

// Driver is the PostgreSQL driver.
type Driver struct{}

// Engine implements driver.Driver.
func (Driver) Engine() driver.Engine { return driver.Postgres }

// DefaultPort implements driver.Driver.
func (Driver) DefaultPort() int { return 5432 }

// HasSchemas implements driver.Driver.
func (Driver) HasSchemas() bool { return true }

// PerDatabasePool implements driver.Driver: a PostgreSQL connection belongs
// to exactly one database.
func (Driver) PerDatabasePool() bool { return true }

// QuoteIdentifier quotes name with double quotes, doubling quotes inside.
func (Driver) QuoteIdentifier(name string) (string, error) {
	switch {
	case name == "":
		return "", errors.New("identifier is empty")
	case len(name) > maxIdentifierBytes:
		return "", fmt.Errorf("identifier is longer than %d bytes", maxIdentifierBytes)
	case strings.ContainsRune(name, 0):
		return "", errors.New("identifier contains a NUL character")
	case !utf8.ValidString(name):
		return "", errors.New("identifier is not valid UTF-8")
	}
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`, nil
}

// Open implements driver.Driver.
func (Driver) Open(p driver.Params) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig("")
	if err != nil {
		return nil, err
	}
	cfg.Host = p.Host
	cfg.Port = uint16(p.Port) //nolint:gosec // validated to 1-65535 by the caller
	cfg.Database = p.Database
	if cfg.Database == "" {
		cfg.Database = "postgres"
	}
	cfg.User = p.Username
	cfg.Password = p.Password
	cfg.ConnectTimeout = p.Timeout
	cfg.Fallbacks = nil // never fall back to a plaintext connection
	cfg.RuntimeParams = map[string]string{"application_name": "tuplekit"}
	if cfg.TLSConfig, err = p.TLSConfig(); err != nil {
		return nil, err
	}
	if p.Dial != nil {
		cfg.DialFunc = pgconn.DialFunc(p.Dial)
		// Hand the host name to the dialer unresolved, so the allow list sees
		// the name and checks the addresses it resolves to itself.
		cfg.LookupFunc = func(_ context.Context, host string) ([]string, error) { return []string{host}, nil }
	}
	return stdlib.OpenDB(*cfg), nil
}

// ServerInfo implements driver.Driver.
func (Driver) ServerInfo(ctx context.Context, db *sql.DB) (driver.ServerInfo, error) {
	var info driver.ServerInfo
	var num int
	var ssl sql.NullBool
	err := db.QueryRowContext(ctx, `SELECT current_setting('server_version'), current_setting('server_version_num')::int,
		current_user, current_database(), (SELECT ssl FROM pg_stat_ssl WHERE pid = pg_backend_pid())`).
		Scan(&info.Version, &num, &info.User, &info.Database, &ssl)
	if err != nil {
		return info, err
	}
	info.Engine = driver.Postgres
	info.Major, info.Minor = num/10000, num%10000
	info.Supported = info.Major >= MinMajor
	info.TLS = ssl.Valid && ssl.Bool
	info.Capabilities = Capabilities(info.Major)
	return info, nil
}

// Capabilities lists features of a major version that the interface uses.
func Capabilities(major int) []string {
	caps := []string{"schemas", "sequences", "materialized_views", "row_level_security", "extensions",
		"partitioning", "transactional_ddl", "returning", "merge", "json_table"}
	if major >= 18 {
		caps = append(caps, "virtual_generated_columns", "uuidv7")
	}
	return caps
}

// Databases implements driver.Driver. It lists databases the user may connect to.
func (Driver) Databases(ctx context.Context, db *sql.DB) ([]driver.Database, error) {
	rows, err := db.QueryContext(ctx, `SELECT datname FROM pg_database
		WHERE datallowconn AND NOT datistemplate AND has_database_privilege(datname, 'CONNECT')
		ORDER BY datname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.Database{}
	for rows.Next() {
		var d driver.Database
		if err := rows.Scan(&d.Name); err != nil {
			return nil, err
		}
		d.System = d.Name == "postgres"
		out = append(out, d)
	}
	return out, rows.Err()
}

// Schemas implements driver.Driver. Temporary and TOAST schemas are left out.
func (Driver) Schemas(ctx context.Context, db *sql.DB) ([]driver.Schema, error) {
	rows, err := db.QueryContext(ctx, `SELECT nspname FROM pg_namespace
		WHERE has_schema_privilege(oid, 'USAGE')
		  AND nspname NOT LIKE 'pg\_toast%' AND nspname NOT LIKE 'pg\_temp\_%'
		ORDER BY nspname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.Schema{}
	for rows.Next() {
		var s driver.Schema
		if err := rows.Scan(&s.Name); err != nil {
			return nil, err
		}
		s.System = s.Name == "pg_catalog" || s.Name == "information_schema"
		out = append(out, s)
	}
	return out, rows.Err()
}

var relkinds = map[string]string{
	"r": driver.ObjectTable, "p": driver.ObjectTable, "v": driver.ObjectView,
	"m": driver.ObjectMaterializedView, "f": driver.ObjectForeignTable,
}

// Objects implements driver.Driver. Partitions are left out, since a table
// can have thousands; the page of a partitioned table lists them, and a
// search for a partition's exact name finds it.
func (Driver) Objects(ctx context.Context, db *sql.DB, _, schema, query string) ([]driver.Object, error) {
	rows, err := db.QueryContext(ctx, `SELECT n.nspname, c.relname, c.relkind::text,
			coalesce(obj_description(c.oid, 'pg_class'), ''), c.reltuples::bigint
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f') AND (NOT c.relispartition OR c.relname = $2::text)
		  AND n.nspname = $1 AND ($2::text = '' OR strpos(lower(c.relname), lower($2::text)) > 0)
		  AND has_schema_privilege(n.oid, 'USAGE')
		ORDER BY c.relname`, schema, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.Object{}
	for rows.Next() {
		var o driver.Object
		var kind string
		if err := rows.Scan(&o.Schema, &o.Name, &kind, &o.Comment, &o.EstimatedRows); err != nil {
			return nil, err
		}
		o.Type = relkinds[kind]
		out = append(out, o)
	}
	return out, rows.Err()
}

// Placeholder implements driver.Dialect.
func (Driver) Placeholder(n int) string { return "$" + strconv.Itoa(n) }

// QualifiedName implements driver.Dialect. The pool is bound to the database,
// so the name has two parts.
func (d Driver) QualifiedName(_, schema, table string) (string, error) {
	s, err := d.QuoteIdentifier(schema)
	if err != nil {
		return "", err
	}
	t, err := d.QuoteIdentifier(table)
	if err != nil {
		return "", err
	}
	return s + "." + t, nil
}

// ReadExpr implements driver.Dialect.
func (Driver) ReadExpr(quotedCol string, _ driver.Column, maxChars int) string {
	if maxChars <= 0 {
		return quotedCol + "::text"
	}
	return fmt.Sprintf("left(%s::text, %d)", quotedCol, maxChars+1)
}

// BinaryValueExpr implements driver.Dialect; bytea reads \x... as hex.
func (d Driver) BinaryValueExpr(n int, col driver.Column) string { return d.ValueExpr(n, col) }

// ValueExpr implements driver.Dialect. The value travels as text and is cast
// to the column type, which works for every type with a text input.
func (Driver) ValueExpr(n int, col driver.Column) string {
	return fmt.Sprintf("CAST($%d::text AS %s)", n, col.Type)
}

// ContainsExpr implements driver.Dialect.
func (Driver) ContainsExpr(quotedCol string, _ driver.Column, n int) string {
	return fmt.Sprintf("%s::text ILIKE '%%' || $%d || '%%' ESCAPE '!'", quotedCol, n)
}

// ReturningInsert implements driver.Dialect.
func (Driver) ReturningInsert() bool { return true }

// LimitOffset implements driver.Dialect.
func (Driver) LimitOffset(limitParam, offsetParam int) string {
	return fmt.Sprintf("LIMIT $%d OFFSET $%d", limitParam, offsetParam)
}

// ReadOnlyTx implements driver.Inspector.
func (Driver) ReadOnlyTx(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	return db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
}

// StatementTimeout implements driver.Inspector.
func (Driver) StatementTimeout(ctx context.Context, tx *sql.Tx, d time.Duration) error {
	_, err := tx.ExecContext(ctx, fmt.Sprintf("SET LOCAL statement_timeout = %d", d.Milliseconds()))
	return err
}

func kindOf(category, typname string) string {
	switch category {
	case "N":
		return driver.KindNumber
	case "B":
		return driver.KindBoolean
	case "S":
		return driver.KindText
	case "D":
		switch typname {
		case "date":
			return driver.KindDate
		case "time", "timetz":
			return driver.KindTime
		default:
			return driver.KindDateTime
		}
	}
	switch typname {
	case "json", "jsonb":
		return driver.KindJSON
	case "bytea":
		return driver.KindBinary
	case "uuid", "inet", "cidr", "macaddr":
		return driver.KindText
	}
	return driver.KindOther
}

// QuoteValues implements driver.Inspector. Identifiers are always quoted,
// as QuoteIdentifier does; literals go through quote_literal; types through
// to_regtype and to_regtypemod, which also refuse unknown types.
func (Driver) QuoteValues(ctx context.Context, conn *sql.Conn, items []driver.QuoteItem) ([]string, error) {
	out := make([]string, 0, len(items))
	for start := 0; start < len(items); start += 1000 {
		end := min(start+1000, len(items))
		exprs := make([]string, 0, end-start)
		args := make([]any, 0, end-start)
		for i, it := range items[start:end] {
			n := i + 1
			switch it.Kind {
			case driver.QuoteIdent:
				exprs = append(exprs, fmt.Sprintf(`'"' || replace($%d::text, '"', '""') || '"'`, n))
			case driver.QuoteLiteral:
				exprs = append(exprs, fmt.Sprintf("quote_literal($%d::text)", n))
			case driver.QuotePassword:
				// Tuplekit sends PostgreSQL a SCRAM verifier it computed itself.
				return nil, errors.New("PostgreSQL passwords are hashed by Tuplekit")
			default:
				exprs = append(exprs, fmt.Sprintf("format_type(to_regtype($%d::text), to_regtypemod($%d::text))", n, n))
			}
			args = append(args, it.Value)
		}
		vals := make([]sql.NullString, len(exprs))
		ptrs := make([]any, len(vals))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := conn.QueryRowContext(ctx, "SELECT "+strings.Join(exprs, ", "), args...).Scan(ptrs...); err != nil {
			// to_regtype refuses malformed names and impossible sizes with an
			// error instead of NULL (syntax error, invalid parameter value).
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && (pgErr.Code == "42601" || pgErr.Code == "22023" || pgErr.Code == "42704") {
				return nil, fmt.Errorf("%w: %s", driver.ErrUnknownType, pgErr.Message)
			}
			return nil, err
		}
		for i, v := range vals {
			if !v.Valid {
				return nil, fmt.Errorf("%w: %q", driver.ErrUnknownType, items[start+i].Value)
			}
			out = append(out, v.String)
		}
	}
	return out, nil
}

// ResolveSchema implements driver.Inspector.
func (Driver) ResolveSchema(ctx context.Context, db *sql.DB, _, schema string) (driver.TableName, bool, error) {
	var n driver.TableName
	err := db.QueryRowContext(ctx, `SELECT current_database(), nspname FROM pg_namespace WHERE nspname = $1`, schema).
		Scan(&n.Database, &n.Schema)
	if errors.Is(err, sql.ErrNoRows) {
		return n, false, nil
	}
	return n, err == nil, err
}

// ResolveTable implements driver.Inspector.
func (Driver) ResolveTable(ctx context.Context, db *sql.DB, _, schema, table string) (driver.TableName, bool, error) {
	var n driver.TableName
	err := db.QueryRowContext(ctx, `SELECT current_database(), n.nspname, c.relname
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relname = $2 AND c.relkind IN ('r', 'p', 'v', 'm', 'f')`, schema, table).
		Scan(&n.Database, &n.Schema, &n.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return n, false, nil
	}
	return n, err == nil, err
}

// Columns implements driver.Inspector.
func (Driver) Columns(ctx context.Context, db *sql.DB, _, schema, table string) ([]driver.Column, error) {
	rows, err := db.QueryContext(ctx, `SELECT a.attname, format_type(a.atttypid, a.atttypmod), t.typcategory::text, t.typname,
			NOT a.attnotnull, coalesce(pg_get_expr(d.adbin, d.adrelid), ''), d.adbin IS NOT NULL OR a.attidentity <> '',
			a.attidentity = 'a' OR a.attgenerated <> '',
			coalesce(a.attnum = ANY(i.indkey), false), coalesce(col_description(c.oid, a.attnum), ''),
			a.attidentity <> '', a.attgenerated <> ''
		FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_type t ON t.oid = a.atttypid
		LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		LEFT JOIN pg_index i ON i.indrelid = c.oid AND i.indisprimary
		WHERE n.nspname = $1 AND c.relname = $2 AND a.attnum > 0 AND NOT a.attisdropped
		ORDER BY a.attnum`, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.Column{}
	for rows.Next() {
		var c driver.Column
		var category, typname string
		if err := rows.Scan(&c.Name, &c.Type, &category, &typname, &c.Nullable, &c.Default, &c.HasDefault,
			&c.Generated, &c.PrimaryKey, &c.Comment, &c.Identity, &c.Computed); err != nil {
			return nil, err
		}
		c.Kind = kindOf(category, typname)
		out = append(out, c)
	}
	return out, rows.Err()
}

// InsertDefaults implements driver.Dialect.
func (Driver) InsertDefaults(name string) string { return "INSERT INTO " + name + " DEFAULT VALUES" }

// OrderExpr implements driver.Dialect: NULL is the smallest value, as in MariaDB.
func (Driver) OrderExpr(quotedCol string, desc bool) string {
	if desc {
		return quotedCol + " DESC NULLS LAST"
	}
	return quotedCol + " ASC NULLS FIRST"
}

// SessionID implements driver.Inspector.
func (Driver) SessionID(ctx context.Context, conn *sql.Conn) (string, error) {
	var pid int64
	err := conn.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&pid)
	return strconv.FormatInt(pid, 10), err
}

// CancelSession implements driver.Inspector.
func (Driver) CancelSession(ctx context.Context, db *sql.DB, sessionID string) error {
	pid, err := strconv.ParseInt(sessionID, 10, 64)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `SELECT pg_cancel_backend($1)`, pid)
	return err
}

// DDLCommits implements driver.Inspector: PostgreSQL rolls back structure changes.
func (Driver) DDLCommits() bool { return false }

// TableColumns implements driver.Inspector.
func (Driver) TableColumns(ctx context.Context, db *sql.DB, _, schema string) ([]driver.TableColumns, error) {
	return driver.QueryTableColumns(ctx, db, `SELECT c.relname, a.attname
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		WHERE n.nspname = $1 AND c.relkind IN ('r', 'p', 'v', 'm', 'f')
		ORDER BY c.relname, a.attnum
		LIMIT 50000`, schema)
}

// SessionTimeout implements driver.Inspector.
func (Driver) SessionTimeout(ctx context.Context, conn *sql.Conn, d time.Duration) error {
	_, err := conn.ExecContext(ctx, fmt.Sprintf("SET statement_timeout = %d", d.Milliseconds()))
	return err
}

// UseDatabase implements driver.Inspector; the pool is bound to the database.
func (Driver) UseDatabase(context.Context, *sql.Conn, string) error { return nil }

// SearchPath implements driver.Inspector. The schema name is a parameter;
// quote_ident on the server turns it into the identifier.
func (Driver) SearchPath(ctx context.Context, conn *sql.Conn, schema string) error {
	if schema == "" {
		return nil
	}
	_, err := conn.ExecContext(ctx, "SELECT set_config('search_path', quote_ident($1) || ', public', false)", schema)
	return err
}

var refActions = map[string]string{
	"a": driver.RefNoAction, "r": driver.RefRestrict, "c": driver.RefCascade, "n": driver.RefSetNull, "d": driver.RefSetDefault,
}

// StorageEngines implements driver.Inspector: PostgreSQL has one.
func (Driver) StorageEngines(context.Context, *sql.DB) ([]driver.StorageEngine, error) {
	return []driver.StorageEngine{}, nil
}

// Structure implements driver.Inspector.
func (d Driver) Structure(ctx context.Context, db *sql.DB, name driver.TableName) (driver.Structure, error) {
	s := driver.Structure{Uniques: []driver.Constraint{}, ForeignKeys: []driver.ForeignKey{}, Checks: []driver.Check{}, Indexes: []driver.Index{}}
	var err error
	if s.Columns, err = d.Columns(ctx, db, name.Database, name.Schema, name.Name); err != nil {
		return s, err
	}
	var oid int64
	if err := db.QueryRowContext(ctx, `SELECT c.oid, coalesce(obj_description(c.oid, 'pg_class'), '')
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relname = $2`, name.Schema, name.Name).Scan(&oid, &s.Comment); err != nil {
		return s, err
	}
	if err := d.constraints(ctx, db, oid, &s); err != nil {
		return s, err
	}
	return s, d.indexes(ctx, db, oid, &s)
}

func (Driver) constraints(ctx context.Context, db *sql.DB, oid int64, s *driver.Structure) error {
	rows, err := db.QueryContext(ctx, `SELECT con.conname, con.contype::text,
			coalesce((SELECT json_agg(a.attname ORDER BY k.ord) FROM unnest(con.conkey) WITH ORDINALITY k(attnum, ord)
				JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = k.attnum), '[]')::text,
			coalesce(fn.nspname, ''), coalesce(fc.relname, ''),
			coalesce((SELECT json_agg(a.attname ORDER BY k.ord) FROM unnest(con.confkey) WITH ORDINALITY k(attnum, ord)
				JOIN pg_attribute a ON a.attrelid = con.confrelid AND a.attnum = k.attnum), '[]')::text,
			con.confupdtype::text, con.confdeltype::text, pg_get_constraintdef(con.oid, true)
		FROM pg_constraint con
		LEFT JOIN pg_class fc ON fc.oid = con.confrelid
		LEFT JOIN pg_namespace fn ON fn.oid = fc.relnamespace
		WHERE con.conrelid = $1 AND con.contype IN ('p', 'u', 'f', 'c')
		ORDER BY con.conname`, oid)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name, kind, cols, refSchema, refTable, refCols, upd, del, def string
		if err := rows.Scan(&name, &kind, &cols, &refSchema, &refTable, &refCols, &upd, &del, &def); err != nil {
			return err
		}
		var columns, refColumns []string
		if err := json.Unmarshal([]byte(cols), &columns); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(refCols), &refColumns); err != nil {
			return err
		}
		switch kind {
		case "p":
			s.PrimaryKey = &driver.Constraint{Name: name, Columns: columns}
		case "u":
			s.Uniques = append(s.Uniques, driver.Constraint{Name: name, Columns: columns})
		case "f":
			s.ForeignKeys = append(s.ForeignKeys, driver.ForeignKey{Name: name, Columns: columns, RefSchema: refSchema,
				RefTable: refTable, RefColumns: refColumns, OnUpdate: refActions[upd], OnDelete: refActions[del]})
		case "c":
			s.Checks = append(s.Checks, driver.Check{Name: name, Expression: strings.TrimSuffix(strings.TrimPrefix(def, "CHECK ("), ")")})
		}
	}
	return rows.Err()
}

func (Driver) indexes(ctx context.Context, db *sql.DB, oid int64, s *driver.Structure) error {
	rows, err := db.QueryContext(ctx, `SELECT ic.relname, i.indisunique,
			EXISTS (SELECT 1 FROM pg_constraint con WHERE con.conindid = i.indexrelid AND con.contype IN ('p', 'u', 'x')),
			coalesce((SELECT json_agg(pg_get_indexdef(i.indexrelid, k, true) ORDER BY k)
				FROM generate_series(1, i.indnkeyatts::int) k), '[]')::text,
			pg_get_indexdef(i.indexrelid)
		FROM pg_index i JOIN pg_class ic ON ic.oid = i.indexrelid
		WHERE i.indrelid = $1
		ORDER BY ic.relname`, oid)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var x driver.Index
		var cols string
		if err := rows.Scan(&x.Name, &x.Unique, &x.Constraint, &cols, &x.Definition); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(cols), &x.Columns); err != nil {
			return err
		}
		s.Indexes = append(s.Indexes, x)
	}
	return rows.Err()
}

// ExecOne implements driver.SingleStatementExecer. database/sql sends a
// statement without arguments over the simple protocol, which runs any
// number of statements in one text; the extended protocol used here
// refuses a second one.
func (Driver) ExecOne(ctx context.Context, conn *sql.Conn, query string) (int64, error) {
	var tag pgconn.CommandTag
	err := conn.Raw(func(dc any) error {
		c, ok := dc.(*stdlib.Conn)
		if !ok {
			return fmt.Errorf("postgres: unexpected driver connection %T", dc)
		}
		var err error
		tag, err = c.Conn().PgConn().ExecParams(ctx, query, nil, nil, nil, nil).Close()
		return err
	})
	return tag.RowsAffected(), err
}
