// SPDX-License-Identifier: AGPL-3.0-only

// Package mariadb implements the driver for MariaDB 10.6 and newer.
package mariadb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-sql-driver/mysql"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// Oldest supported version.
const (
	MinMajor = 10
	MinMinor = 6
)

const maxIdentifierChars = 64

func init() { driver.Register(Driver{}) }

// Driver is the MariaDB driver.
type Driver struct{}

// Engine implements driver.Driver.
func (Driver) Engine() driver.Engine { return driver.MariaDB }

// DefaultPort implements driver.Driver.
func (Driver) DefaultPort() int { return 3306 }

// QuoteIdentifier quotes name with backticks, doubling backticks inside.
func (Driver) QuoteIdentifier(name string) (string, error) {
	switch {
	case name == "":
		return "", errors.New("identifier is empty")
	case !utf8.ValidString(name):
		return "", errors.New("identifier is not valid UTF-8")
	case utf8.RuneCountInString(name) > maxIdentifierChars:
		return "", fmt.Errorf("identifier is longer than %d characters", maxIdentifierChars)
	case strings.ContainsRune(name, 0):
		return "", errors.New("identifier contains a NUL character")
	case strings.HasSuffix(name, " "):
		return "", errors.New("identifier ends with a space")
	}
	for _, r := range name {
		if r > 0xFFFF {
			return "", errors.New("identifier contains a character outside the Basic Multilingual Plane")
		}
	}
	return "`" + strings.ReplaceAll(name, "`", "``") + "`", nil
}

// HasSchemas implements driver.Driver: in MariaDB a database is a schema.
func (Driver) HasSchemas() bool { return false }

// PerDatabasePool implements driver.Driver: one pool reaches every database.
func (Driver) PerDatabasePool() bool { return false }

// Open implements driver.Driver.
func (Driver) Open(p driver.Params) (*sql.DB, error) {
	cfg := mysql.NewConfig()
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
	cfg.User = p.Username
	cfg.Passwd = p.Password
	cfg.DBName = p.Database
	cfg.Timeout = p.Timeout
	cfg.ParseTime = true
	// No LOAD DATA LOCAL, no cleartext passwords, no plaintext fallback, one statement per call.
	cfg.AllowAllFiles = false
	cfg.AllowCleartextPasswords = false
	cfg.AllowFallbackToPlaintext = false
	cfg.MultiStatements = false
	cfg.InterpolateParams = false
	// Report matched rows for UPDATE, so "exactly one row" checks work even
	// when a value is set to what it already was.
	cfg.ClientFoundRows = true
	tlsCfg, err := p.TLSConfig()
	if err != nil {
		return nil, err
	}
	if tlsCfg != nil {
		cfg.TLS = tlsCfg
	} else {
		cfg.TLSConfig = "false"
	}
	if p.Dial != nil {
		cfg.DialFunc = p.Dial
	}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(connector), nil
}

// ParseVersion splits "11.8.2-MariaDB-ubu2404" into major and minor and
// reports whether the server is MariaDB at all.
func ParseVersion(v string) (major, minor int, isMariaDB bool) {
	isMariaDB = strings.Contains(strings.ToLower(v), "mariadb")
	parts := strings.SplitN(strings.SplitN(v, "-", 2)[0], ".", 3)
	if len(parts) >= 2 {
		major, _ = strconv.Atoi(parts[0])
		minor, _ = strconv.Atoi(parts[1])
	}
	return major, minor, isMariaDB
}

// ServerInfo implements driver.Driver.
func (Driver) ServerInfo(ctx context.Context, db *sql.DB) (driver.ServerInfo, error) {
	var info driver.ServerInfo
	var current sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT VERSION(), CURRENT_USER(), DATABASE()`).Scan(&info.Version, &info.User, &current); err != nil {
		return info, err
	}
	info.Database = current.String
	var name, cipher string
	if err := db.QueryRowContext(ctx, `SHOW SESSION STATUS LIKE 'Ssl_cipher'`).Scan(&name, &cipher); err == nil {
		info.TLS = cipher != ""
	}
	var isMariaDB bool
	info.Engine = driver.MariaDB
	info.Major, info.Minor, isMariaDB = ParseVersion(info.Version)
	if !isMariaDB {
		return info, fmt.Errorf("%w: %s is not MariaDB (MySQL is not supported)", driver.ErrUnsupportedServer, info.Version)
	}
	info.Supported = info.Major > MinMajor || (info.Major == MinMajor && info.Minor >= MinMinor)
	info.Capabilities = Capabilities(info.Major, info.Minor)
	return info, nil
}

// Capabilities lists features of a version that the interface uses.
func Capabilities(major, minor int) []string {
	caps := []string{"sequences", "system_versioning", "check_constraints", "events", "storage_engines", "returning"}
	if major > 10 || (major == 10 && minor >= 7) {
		caps = append(caps, "uuid_type")
	}
	if major > 11 || (major == 11 && minor >= 7) {
		caps = append(caps, "vector")
	}
	return caps
}

// systemDatabases belong to the server itself.
var systemDatabases = map[string]bool{"information_schema": true, "performance_schema": true, "mysql": true, "sys": true}

// Databases implements driver.Driver.
func (Driver) Databases(ctx context.Context, db *sql.DB) ([]driver.Database, error) {
	rows, err := db.QueryContext(ctx, `SELECT SCHEMA_NAME FROM information_schema.SCHEMATA ORDER BY SCHEMA_NAME`)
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
		d.System = systemDatabases[d.Name]
		out = append(out, d)
	}
	return out, rows.Err()
}

// Schemas implements driver.Driver; MariaDB has no schemas inside databases.
func (Driver) Schemas(context.Context, *sql.DB) ([]driver.Schema, error) {
	return []driver.Schema{}, nil
}

// Objects implements driver.Driver.
func (Driver) Objects(ctx context.Context, db *sql.DB, database, _, query string) ([]driver.Object, error) {
	rows, err := db.QueryContext(ctx, `SELECT TABLE_NAME, TABLE_TYPE, TABLE_COMMENT, coalesce(TABLE_ROWS, -1)
		FROM information_schema.TABLES
		WHERE TABLE_SCHEMA = ? AND TABLE_TYPE <> 'SEQUENCE' AND (? = '' OR LOCATE(LOWER(?), LOWER(TABLE_NAME)) > 0)
		ORDER BY TABLE_NAME`, database, query, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.Object{}
	for rows.Next() {
		var o driver.Object
		var kind string
		if err := rows.Scan(&o.Name, &kind, &o.Comment, &o.EstimatedRows); err != nil {
			return nil, err
		}
		o.Schema = database
		o.Type = driver.ObjectTable
		if kind == "VIEW" || kind == "SYSTEM VIEW" {
			o.Type = driver.ObjectView
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// Placeholder implements driver.Dialect.
func (Driver) Placeholder(int) string { return "?" }

// QualifiedName implements driver.Dialect: database and table.
func (d Driver) QualifiedName(database, _, table string) (string, error) {
	db, err := d.QuoteIdentifier(database)
	if err != nil {
		return "", err
	}
	t, err := d.QuoteIdentifier(table)
	if err != nil {
		return "", err
	}
	return db + "." + t, nil
}

// ReadExpr implements driver.Dialect. Binary values are shown as hex.
func (Driver) ReadExpr(quotedCol string, col driver.Column, maxChars int) string {
	if maxChars <= 0 {
		if col.Kind == driver.KindBinary {
			return fmt.Sprintf("CONCAT('0x', HEX(%s))", quotedCol)
		}
		return fmt.Sprintf("CAST(%s AS CHAR)", quotedCol)
	}
	if col.Kind == driver.KindBinary {
		return fmt.Sprintf("CONCAT('0x', HEX(SUBSTRING(%s, 1, %d)))", quotedCol, maxChars/2+1)
	}
	return fmt.Sprintf("LEFT(CAST(%s AS CHAR), %d)", quotedCol, maxChars+1)
}

// BinaryValueExpr implements driver.Dialect: the value is 0x followed by hex.
func (Driver) BinaryValueExpr(int, driver.Column) string { return "UNHEX(SUBSTRING(?, 3))" }

// ValueExpr implements driver.Dialect; MariaDB converts text parameters itself.
func (Driver) ValueExpr(int, driver.Column) string { return "?" }

// ContainsExpr implements driver.Dialect.
func (Driver) ContainsExpr(quotedCol string, _ driver.Column, _ int) string {
	return fmt.Sprintf("CAST(%s AS CHAR) LIKE CONCAT('%%', ?, '%%') ESCAPE '!'", quotedCol)
}

// ReturningInsert implements driver.Dialect (INSERT ... RETURNING exists since 10.5).
func (Driver) ReturningInsert() bool { return true }

// LimitOffset implements driver.Dialect.
func (Driver) LimitOffset(int, int) string { return "LIMIT ? OFFSET ?" }

// ReadOnlyTx implements driver.Inspector.
func (Driver) ReadOnlyTx(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	return db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
}

// StatementTimeout implements driver.Inspector.
func (Driver) StatementTimeout(ctx context.Context, tx *sql.Tx, d time.Duration) error {
	_, err := tx.ExecContext(ctx, fmt.Sprintf("SET SESSION max_statement_time = %.3f", d.Seconds()))
	return err
}

var mariaKinds = map[string]string{
	"tinyint": driver.KindNumber, "smallint": driver.KindNumber, "mediumint": driver.KindNumber, "int": driver.KindNumber,
	"bigint": driver.KindNumber, "decimal": driver.KindNumber, "float": driver.KindNumber, "double": driver.KindNumber,
	"year": driver.KindNumber, "bit": driver.KindNumber,
	"char": driver.KindText, "varchar": driver.KindText, "tinytext": driver.KindText, "text": driver.KindText,
	"mediumtext": driver.KindText, "longtext": driver.KindText, "enum": driver.KindText, "set": driver.KindText,
	"uuid": driver.KindText, "inet4": driver.KindText, "inet6": driver.KindText,
	"date": driver.KindDate, "time": driver.KindTime, "datetime": driver.KindDateTime, "timestamp": driver.KindDateTime,
	"json":   driver.KindJSON,
	"binary": driver.KindBinary, "varbinary": driver.KindBinary, "tinyblob": driver.KindBinary, "blob": driver.KindBinary,
	"mediumblob": driver.KindBinary, "longblob": driver.KindBinary,
}

// QuoteValues implements driver.Inspector. Identifiers get backticks with
// inner backticks doubled and literals go through QUOTE(), after the
// session's sql_mode lost NO_BACKSLASH_ESCAPES, so QUOTE()'s backslash
// escapes mean what they say on this connection. Types are put together
// from a fixed list of names (TypeName).
func (Driver) QuoteValues(ctx context.Context, conn *sql.Conn, items []driver.QuoteItem) ([]string, error) {
	if _, err := conn.ExecContext(ctx, "SET SESSION sql_mode = REPLACE(@@SESSION.sql_mode, 'NO_BACKSLASH_ESCAPES', '')"); err != nil {
		return nil, err
	}
	for _, it := range items {
		if it.Kind == driver.QuotePassword {
			restore, err := keepOutOfLogs(ctx, conn)
			defer restore()
			if err != nil {
				return nil, err
			}
			break
		}
	}
	out := make([]string, len(items))
	for start := 0; start < len(items); start += 1000 {
		end := min(start+1000, len(items))
		var exprs []string
		var args []any
		var at []int
		for i := start; i < end; i++ {
			it := items[i]
			switch it.Kind {
			case driver.QuoteIdent:
				exprs = append(exprs, "CONCAT('`', REPLACE(?, '`', '``'), '`')")
			case driver.QuoteLiteral:
				exprs = append(exprs, "QUOTE(?)")
			case driver.QuotePassword:
				exprs = append(exprs, "QUOTE(PASSWORD(?))")
			default:
				name, ok := TypeName(it.Value)
				if !ok {
					return nil, fmt.Errorf("%w: %q", driver.ErrUnknownType, it.Value)
				}
				out[i] = name
				continue
			}
			args = append(args, it.Value)
			at = append(at, i)
		}
		if len(exprs) == 0 {
			continue
		}
		vals := make([]sql.NullString, len(exprs))
		ptrs := make([]any, len(vals))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := conn.QueryRowContext(ctx, "SELECT "+strings.Join(exprs, ", "), args...).Scan(ptrs...); err != nil {
			return nil, err
		}
		for k, v := range vals {
			if !v.Valid {
				return nil, errors.New("the server returned no quoted text")
			}
			if items[at[k]].Kind == driver.QuotePassword && !nativeHash.MatchString(v.String) {
				return nil, errors.New("the server returned no mysql_native_password hash")
			}
			out[at[k]] = v.String
		}
	}
	return out, nil
}

// keepOutOfLogs makes sure statements on conn reach neither the slow log,
// the general log nor the audit plugin's log, before a password is sent
// there for hashing. It returns a function that switches the general log
// back on for the session, so the statements of the change itself are logged
// as usual. The connection is discarded afterwards, so the settings never
// reach the pool.
func keepOutOfLogs(ctx context.Context, conn *sql.Conn) (restore func(), err error) {
	restore = func() {}
	// The longest time MariaDB accepts; no statement of this session is slow.
	if _, err := conn.ExecContext(ctx, "SET SESSION long_query_time = 31536000"); err != nil {
		return restore, err
	}
	// Other slow log filters do not depend on the time; the variable has
	// another name before 10.11, so errors are ignored here.
	_, _ = conn.ExecContext(ctx, "SET SESSION log_slow_query = OFF")
	_, _ = conn.ExecContext(ctx, "SET SESSION slow_query_log = OFF")
	// PASSWORD() must return the 41-character hash, not the pre-4.1 one.
	if _, err := conn.ExecContext(ctx, "SET SESSION old_passwords = 0"); err != nil {
		return restore, err
	}
	// The audit plugin logs the statement with its values and ignores
	// sql_log_off, so a password is not sent while it logs queries.
	var audit int
	if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.PLUGINS WHERE PLUGIN_NAME = 'SERVER_AUDIT' AND PLUGIN_STATUS = 'ACTIVE'").Scan(&audit); err != nil {
		return restore, err
	}
	if audit > 0 {
		var logging, events string
		if err := conn.QueryRowContext(ctx, "SELECT @@GLOBAL.server_audit_logging, @@GLOBAL.server_audit_events").Scan(&logging, &events); err != nil {
			return restore, err
		}
		if (logging == "1" || strings.EqualFold(logging, "ON")) && (events == "" || strings.Contains(strings.ToUpper(events), "QUERY")) {
			return restore, driver.ErrPasswordWouldBeLogged
		}
	}
	// Switching the general log off for the session needs SUPER. It is
	// tried even when the log is off, so switching it on in between does not
	// matter; only when it fails and the log is on, the password stays here.
	if _, err := conn.ExecContext(ctx, "SET SESSION sql_log_off = ON"); err == nil {
		return func() { _, _ = conn.ExecContext(context.Background(), "SET SESSION sql_log_off = OFF") }, nil
	}
	var general bool
	if err := conn.QueryRowContext(ctx, "SELECT @@GLOBAL.general_log").Scan(&general); err != nil {
		return restore, err
	}
	if general {
		return restore, driver.ErrPasswordWouldBeLogged
	}
	return restore, nil
}

// nativeHash matches a quoted mysql_native_password hash as PASSWORD() returns it.
var nativeHash = regexp.MustCompile(`^'\*[0-9A-F]{40}'$`)

// mariaTypes are the type names a new column may have, written as MariaDB
// writes them.
var mariaTypes = map[string]string{
	"tinyint": "tinyint", "smallint": "smallint", "mediumint": "mediumint", "int": "int", "integer": "int",
	"bigint": "bigint", "decimal": "decimal", "dec": "decimal", "numeric": "decimal", "fixed": "decimal",
	"float": "float", "double": "double", "double precision": "double", "real": "double", "bit": "bit",
	"bool": "tinyint(1)", "boolean": "tinyint(1)", "date": "date", "time": "time", "datetime": "datetime",
	"timestamp": "timestamp", "year": "year", "char": "char", "varchar": "varchar", "binary": "binary",
	"varbinary": "varbinary", "tinyblob": "tinyblob", "blob": "blob", "mediumblob": "mediumblob",
	"longblob": "longblob", "tinytext": "tinytext", "text": "text", "mediumtext": "mediumtext",
	"longtext": "longtext", "json": "json", "uuid": "uuid", "inet4": "inet4", "inet6": "inet6",
}

var mariaModifiers = map[string]string{"unsigned": "unsigned", "signed": "signed", "zerofill": "zerofill"}

var mariaTypePattern = regexp.MustCompile(`^([a-z0-9]+(?: precision)?)\s*(?:\(\s*(\d{1,5})\s*(?:,\s*(\d{1,3})\s*)?\))?((?:\s+[a-z]+)*)$`)

// TypeName checks a type name for a new MariaDB column and returns it
// written from the fixed list and the numbers, so no text from the request
// reaches the statement.
func TypeName(t string) (string, bool) {
	m := mariaTypePattern.FindStringSubmatch(strings.ToLower(strings.TrimSpace(t)))
	if m == nil {
		return "", false
	}
	base, ok := mariaTypes[m[1]]
	if !ok {
		return "", false
	}
	out := base
	if m[2] != "" {
		if strings.Contains(base, "(") {
			return "", false
		}
		size, err := strconv.Atoi(m[2])
		if err != nil {
			return "", false
		}
		out += "(" + strconv.Itoa(size)
		if m[3] != "" {
			scale, err := strconv.Atoi(m[3])
			if err != nil {
				return "", false
			}
			out += "," + strconv.Itoa(scale)
		}
		out += ")"
	}
	for _, word := range strings.Fields(m[4]) {
		mod, ok := mariaModifiers[word]
		if !ok {
			return "", false
		}
		out += " " + mod
	}
	return out, true
}

// ResolveSchema implements driver.Inspector; the database is the schema.
func (Driver) ResolveSchema(ctx context.Context, db *sql.DB, database, _ string) (driver.TableName, bool, error) {
	var n driver.TableName
	err := db.QueryRowContext(ctx, `SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = ?`, database).Scan(&n.Database)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && n.Database != database) {
		return driver.TableName{}, false, nil
	}
	return n, err == nil, err
}

// ResolveTable implements driver.Inspector.
func (Driver) ResolveTable(ctx context.Context, db *sql.DB, database, _, table string) (driver.TableName, bool, error) {
	var n driver.TableName
	err := db.QueryRowContext(ctx, `SELECT TABLE_SCHEMA, TABLE_NAME FROM information_schema.TABLES
		WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?`, database, table).Scan(&n.Database, &n.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return n, false, nil
	}
	if err != nil {
		return n, false, err
	}
	// information_schema may compare without regard to case. Only the exact
	// name counts, so a role on one database never reaches another.
	if n.Database != database || n.Name != table {
		return driver.TableName{}, false, nil
	}
	return n, true, nil
}

// Columns implements driver.Inspector.
func (Driver) Columns(ctx context.Context, db *sql.DB, database, _, table string) ([]driver.Column, error) {
	rows, err := db.QueryContext(ctx, `SELECT COLUMN_NAME, COLUMN_TYPE, DATA_TYPE, IS_NULLABLE = 'YES',
			COLUMN_DEFAULT, EXTRA, COLUMN_KEY = 'PRI', COLUMN_COMMENT, coalesce(COLLATION_NAME, '')
		FROM information_schema.COLUMNS
		WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?
		ORDER BY ORDINAL_POSITION`, database, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.Column{}
	for rows.Next() {
		var c driver.Column
		var dataType, extra string
		var def sql.NullString
		if err := rows.Scan(&c.Name, &c.Type, &dataType, &c.Nullable, &def, &extra, &c.PrimaryKey, &c.Comment, &c.Collation); err != nil {
			return nil, err
		}
		extra = strings.ToLower(extra)
		c.Default = def.String
		c.HasDefault = (def.Valid && def.String != "NULL") || strings.Contains(extra, "auto_increment")
		c.Generated = strings.Contains(extra, "generated")
		c.Computed = c.Generated
		c.Identity = strings.Contains(extra, "auto_increment")
		if i := strings.Index(extra, "on update "); i >= 0 {
			c.OnUpdate = strings.TrimSpace(extra[i+len("on update "):])
		}
		c.Kind = mariaKinds[strings.ToLower(dataType)]
		if c.Kind == "" {
			c.Kind = driver.KindOther
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// InsertDefaults implements driver.Dialect.
func (Driver) InsertDefaults(name string) string { return "INSERT INTO " + name + " () VALUES ()" }

// OrderExpr implements driver.Dialect; MariaDB already sorts NULL as the smallest value.
func (Driver) OrderExpr(quotedCol string, desc bool) string {
	if desc {
		return quotedCol + " DESC"
	}
	return quotedCol + " ASC"
}

// SessionID implements driver.Inspector.
func (Driver) SessionID(ctx context.Context, conn *sql.Conn) (string, error) {
	var id int64
	err := conn.QueryRowContext(ctx, `SELECT CONNECTION_ID()`).Scan(&id)
	return strconv.FormatInt(id, 10), err
}

// CancelSession implements driver.Inspector. Cancelling the context only
// drops the client connection; KILL QUERY stops the statement on the server.
func (Driver) CancelSession(ctx context.Context, db *sql.DB, sessionID string) error {
	id, err := strconv.ParseInt(sessionID, 10, 64)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "KILL QUERY "+strconv.FormatInt(id, 10))
	return err
}

// DDLCommits implements driver.Inspector: MariaDB commits structure changes at once.
func (Driver) DDLCommits() bool { return true }

// TableColumns implements driver.Inspector.
func (Driver) TableColumns(ctx context.Context, db *sql.DB, database, _ string) ([]driver.TableColumns, error) {
	return driver.QueryTableColumns(ctx, db, `SELECT TABLE_NAME, COLUMN_NAME FROM information_schema.COLUMNS
		WHERE TABLE_SCHEMA = ? ORDER BY TABLE_NAME, ORDINAL_POSITION LIMIT 50000`, database)
}

// SessionTimeout implements driver.Inspector.
func (Driver) SessionTimeout(ctx context.Context, conn *sql.Conn, d time.Duration) error {
	_, err := conn.ExecContext(ctx, fmt.Sprintf("SET SESSION max_statement_time = %.3f", d.Seconds()))
	return err
}

// UseDatabase implements driver.Inspector. USE takes no parameter, so the
// name comes from the server: only a database that exists under exactly
// this name is selected, and nothing from the request reaches the SQL text.
func (d Driver) UseDatabase(ctx context.Context, conn *sql.Conn, database string) error {
	var name string
	err := conn.QueryRowContext(ctx, `SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = ?`, database).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && name != database) {
		return driver.ErrUnknownDatabase
	}
	if err != nil {
		return err
	}
	q, err := d.QuoteIdentifier(name)
	if err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, "USE "+q)
	return err
}

// SearchPath implements driver.Inspector; MariaDB has no schemas inside databases.
func (Driver) SearchPath(context.Context, *sql.Conn, string) error { return nil }

var mariaRefActions = map[string]string{
	"NO ACTION": driver.RefNoAction, "RESTRICT": driver.RefRestrict, "CASCADE": driver.RefCascade,
	"SET NULL": driver.RefSetNull, "SET DEFAULT": driver.RefSetDefault,
}

// StorageEngines implements driver.Inspector. Engines the server knows but
// cannot use (SUPPORT NO or DISABLED) are left out, and so are the ones that
// hold no user tables: PERFORMANCE_SCHEMA and SEQUENCE.
func (Driver) StorageEngines(ctx context.Context, db *sql.DB) ([]driver.StorageEngine, error) {
	rows, err := db.QueryContext(ctx, `SELECT ENGINE, SUPPORT = 'DEFAULT', COALESCE(TRANSACTIONS, '') = 'YES', COALESCE(COMMENT, '')
		FROM information_schema.ENGINES WHERE SUPPORT IN ('YES', 'DEFAULT')
		  AND ENGINE NOT IN ('PERFORMANCE_SCHEMA', 'SEQUENCE') ORDER BY ENGINE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.StorageEngine{}
	for rows.Next() {
		var e driver.StorageEngine
		if err := rows.Scan(&e.Name, &e.Default, &e.Transactions, &e.Comment); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Structure implements driver.Inspector.
func (d Driver) Structure(ctx context.Context, db *sql.DB, name driver.TableName) (driver.Structure, error) {
	s := driver.Structure{Uniques: []driver.Constraint{}, ForeignKeys: []driver.ForeignKey{}, Checks: []driver.Check{}, Indexes: []driver.Index{}}
	var err error
	if s.Columns, err = d.Columns(ctx, db, name.Database, "", name.Name); err != nil {
		return s, err
	}
	if err := db.QueryRowContext(ctx, `SELECT TABLE_COMMENT, COALESCE(ENGINE, '') FROM information_schema.TABLES
		WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?`, name.Database, name.Name).Scan(&s.Comment, &s.Engine); err != nil {
		return s, err
	}
	if err := keyConstraints(ctx, db, name, &s); err != nil {
		return s, err
	}
	if err := checks(ctx, db, name, &s); err != nil {
		return s, err
	}
	return s, indexes(ctx, db, name, &s)
}

func keyConstraints(ctx context.Context, db *sql.DB, name driver.TableName, s *driver.Structure) error {
	rows, err := db.QueryContext(ctx, `SELECT tc.CONSTRAINT_NAME, tc.CONSTRAINT_TYPE, kcu.COLUMN_NAME,
			coalesce(kcu.REFERENCED_TABLE_SCHEMA, ''), coalesce(kcu.REFERENCED_TABLE_NAME, ''), coalesce(kcu.REFERENCED_COLUMN_NAME, ''),
			coalesce(rc.UPDATE_RULE, ''), coalesce(rc.DELETE_RULE, '')
		FROM information_schema.TABLE_CONSTRAINTS tc
		JOIN information_schema.KEY_COLUMN_USAGE kcu ON kcu.CONSTRAINT_SCHEMA = tc.CONSTRAINT_SCHEMA
			AND kcu.TABLE_NAME = tc.TABLE_NAME AND kcu.CONSTRAINT_NAME = tc.CONSTRAINT_NAME
		LEFT JOIN information_schema.REFERENTIAL_CONSTRAINTS rc ON rc.CONSTRAINT_SCHEMA = tc.CONSTRAINT_SCHEMA
			AND rc.TABLE_NAME = tc.TABLE_NAME AND rc.CONSTRAINT_NAME = tc.CONSTRAINT_NAME
		WHERE tc.TABLE_SCHEMA = ? AND tc.TABLE_NAME = ? AND tc.CONSTRAINT_TYPE IN ('PRIMARY KEY', 'UNIQUE', 'FOREIGN KEY')
		ORDER BY tc.CONSTRAINT_NAME, kcu.ORDINAL_POSITION`, name.Database, name.Name)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cname, kind, col, refSchema, refTable, refCol, upd, del string
		if err := rows.Scan(&cname, &kind, &col, &refSchema, &refTable, &refCol, &upd, &del); err != nil {
			return err
		}
		switch kind {
		case "PRIMARY KEY":
			if s.PrimaryKey == nil {
				s.PrimaryKey = &driver.Constraint{Name: cname}
			}
			s.PrimaryKey.Columns = append(s.PrimaryKey.Columns, col)
		case "UNIQUE":
			if n := len(s.Uniques); n == 0 || s.Uniques[n-1].Name != cname {
				s.Uniques = append(s.Uniques, driver.Constraint{Name: cname})
			}
			u := &s.Uniques[len(s.Uniques)-1]
			u.Columns = append(u.Columns, col)
		case "FOREIGN KEY":
			if n := len(s.ForeignKeys); n == 0 || s.ForeignKeys[n-1].Name != cname {
				s.ForeignKeys = append(s.ForeignKeys, driver.ForeignKey{Name: cname, RefSchema: refSchema, RefTable: refTable,
					OnUpdate: mariaRefActions[upd], OnDelete: mariaRefActions[del]})
			}
			f := &s.ForeignKeys[len(s.ForeignKeys)-1]
			f.Columns = append(f.Columns, col)
			f.RefColumns = append(f.RefColumns, refCol)
		}
	}
	return rows.Err()
}

func checks(ctx context.Context, db *sql.DB, name driver.TableName, s *driver.Structure) error {
	rows, err := db.QueryContext(ctx, `SELECT CONSTRAINT_NAME, CHECK_CLAUSE FROM information_schema.CHECK_CONSTRAINTS
		WHERE CONSTRAINT_SCHEMA = ? AND TABLE_NAME = ? ORDER BY CONSTRAINT_NAME`, name.Database, name.Name)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var c driver.Check
		if err := rows.Scan(&c.Name, &c.Expression); err != nil {
			return err
		}
		s.Checks = append(s.Checks, c)
	}
	return rows.Err()
}

func indexes(ctx context.Context, db *sql.DB, name driver.TableName, s *driver.Structure) error {
	rows, err := db.QueryContext(ctx, `SELECT INDEX_NAME, NON_UNIQUE = 0, coalesce(COLUMN_NAME, ''), coalesce(SUB_PART, 0)
		FROM information_schema.STATISTICS
		WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? ORDER BY INDEX_NAME, SEQ_IN_INDEX`, name.Database, name.Name)
	if err != nil {
		return err
	}
	defer rows.Close()
	constraint := map[string]bool{"PRIMARY": true}
	for _, u := range s.Uniques {
		constraint[u.Name] = true
	}
	for rows.Next() {
		var iname, col string
		var unique bool
		var sub int
		if err := rows.Scan(&iname, &unique, &col, &sub); err != nil {
			return err
		}
		if sub > 0 {
			col = fmt.Sprintf("%s(%d)", col, sub)
		}
		if n := len(s.Indexes); n == 0 || s.Indexes[n-1].Name != iname {
			s.Indexes = append(s.Indexes, driver.Index{Name: iname, Unique: unique, Constraint: constraint[iname]})
		}
		x := &s.Indexes[len(s.Indexes)-1]
		x.Columns = append(x.Columns, col)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range s.Indexes {
		x := &s.Indexes[i]
		kind := "INDEX"
		if x.Unique {
			kind = "UNIQUE INDEX"
		}
		x.Definition = kind + " (" + strings.Join(x.Columns, ", ") + ")"
	}
	return nil
}

// ExecOne implements driver.Driver. The connection runs without
// multi-statements, so the server refuses a second statement.
func (Driver) ExecOne(ctx context.Context, conn *sql.Conn, query string) (int64, error) {
	r, err := conn.ExecContext(ctx, query)
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}
