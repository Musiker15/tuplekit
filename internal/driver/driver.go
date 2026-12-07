// SPDX-License-Identifier: AGPL-3.0-only

// Package driver defines the interface every database engine implements and
// the registry of available engines.
package driver

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"sort"
	"time"
)

// Engine names a database system.
type Engine string

// Supported engines.
const (
	Postgres Engine = "postgres"
	MariaDB  Engine = "mariadb"
)

// TLSMode controls encryption of the connection to the database server.
type TLSMode string

// TLS modes. VerifyFull is the default for new connections. There is no
// mode that encrypts without checking the certificate: for a self-signed
// server certificate, store that certificate as the CA certificate.
const (
	TLSVerifyFull TLSMode = "verify-full" // encrypt and check certificate and host name
	TLSDisable    TLSMode = "disable"     // no encryption, for local servers only
)

// Valid reports whether m is a known mode.
func (m TLSMode) Valid() bool { return m == TLSVerifyFull || m == TLSDisable }

// DialFunc opens the network connection; the allow list is enforced here.
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// Params describe how to reach a database server.
type Params struct {
	Host     string
	Port     int
	Database string
	Username string
	Password string
	TLS      TLSMode
	// CACert is an optional PEM bundle for TLSVerifyFull.
	CACert  string
	Timeout time.Duration
	Dial    DialFunc
}

// TLSConfig builds the client TLS configuration for p, or nil for TLSDisable.
func (p Params) TLSConfig() (*tls.Config, error) {
	switch p.TLS {
	case TLSDisable:
		return nil, nil
	case TLSVerifyFull, "":
		cfg := &tls.Config{ServerName: p.Host, MinVersion: tls.VersionTLS12}
		if p.CACert != "" {
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM([]byte(p.CACert)) {
				return nil, errors.New("CA certificate is not valid PEM")
			}
			cfg.RootCAs = pool
		}
		return cfg, nil
	}
	return nil, fmt.Errorf("unknown TLS mode %q", p.TLS)
}

// ServerInfo describes a connected server.
type ServerInfo struct {
	Engine  Engine `json:"engine"`
	Version string `json:"version"`
	Major   int    `json:"major"`
	Minor   int    `json:"minor"`
	// Supported is false for versions older than Tuplekit supports.
	Supported    bool     `json:"supported"`
	User         string   `json:"user"`
	Database     string   `json:"database"`
	TLS          bool     `json:"tls"`
	Capabilities []string `json:"capabilities"`
}

// Database is a database on a server.
type Database struct {
	Name string `json:"name"`
	// System marks databases of the server itself, such as mysql or postgres.
	System bool `json:"system"`
}

// Schema is a namespace inside a PostgreSQL database.
type Schema struct {
	Name   string `json:"name"`
	System bool   `json:"system"`
}

// Object types in the object tree.
const (
	ObjectTable            = "table"
	ObjectView             = "view"
	ObjectMaterializedView = "materialized_view"
	ObjectForeignTable     = "foreign_table"
)

// Object is a table or view.
type Object struct {
	Schema  string `json:"schema"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Comment string `json:"comment"`
	// EstimatedRows comes from the server's statistics; -1 when unknown.
	EstimatedRows int64 `json:"estimated_rows"`
}

// Driver is implemented by every engine. Queries go through database/sql;
// Open returns a pool that connects lazily.
type Driver interface {
	Dialect
	Inspector
	AccountReader
	ServerReader
	SchemaObjectReader
	Engine() Engine
	DefaultPort() int
	// HasSchemas reports whether databases contain schemas (PostgreSQL) or
	// are schemas themselves (MariaDB).
	HasSchemas() bool
	// PerDatabasePool reports whether a pool is bound to one database.
	PerDatabasePool() bool
	Open(p Params) (*sql.DB, error)
	ServerInfo(ctx context.Context, db *sql.DB) (ServerInfo, error)
	Databases(ctx context.Context, db *sql.DB) ([]Database, error)
	// Schemas lists the schemas of the database db is connected to.
	Schemas(ctx context.Context, db *sql.DB) ([]Schema, error)
	// Objects lists tables and views. For PostgreSQL, db must be connected to
	// database and schema names the namespace; for MariaDB, schema is ignored.
	// A non-empty query keeps only names that contain it, ignoring case.
	Objects(ctx context.Context, db *sql.DB, database, schema, query string) ([]Object, error)
}

// Connect opens a pool, checks that the server answers and returns its
// information; the caller closes the pool.
func Connect(ctx context.Context, d Driver, p Params) (*sql.DB, ServerInfo, error) {
	db, err := d.Open(p)
	if err != nil {
		return nil, ServerInfo{}, err
	}
	info, err := d.ServerInfo(ctx, db)
	if err != nil {
		_ = db.Close()
		return nil, info, err
	}
	return db, info, nil
}

var registry = map[Engine]Driver{}

// Register makes a driver available. It is called from init functions.
func Register(d Driver) { registry[d.Engine()] = d }

// Get returns the driver for an engine.
func Get(e Engine) (Driver, bool) {
	d, ok := registry[e]
	return d, ok
}

// Engines lists the registered engines.
func Engines() []Engine {
	out := make([]Engine, 0, len(registry))
	for e := range registry {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// ErrUnsupportedServer is returned for MySQL or versions that are too old.
var ErrUnsupportedServer = errors.New("unsupported database server")

// Value kinds tell the interface how to show and edit a column.
const (
	KindText     = "text"
	KindNumber   = "number"
	KindBoolean  = "boolean"
	KindDate     = "date"
	KindTime     = "time"
	KindDateTime = "datetime"
	KindJSON     = "json"
	KindBinary   = "binary"
	KindOther    = "other"
)

// Column describes a column of a table or view.
type Column struct {
	Name string `json:"name"`
	// Type is the type as the server prints it, for example "character varying(200)".
	Type       string `json:"type"`
	Kind       string `json:"kind"`
	Nullable   bool   `json:"nullable"`
	Default    string `json:"default"`
	HasDefault bool   `json:"has_default"`
	// Generated columns (identity always, computed) cannot be written.
	Generated  bool   `json:"generated"`
	PrimaryKey bool   `json:"primary_key"`
	Comment    string `json:"comment"`
	// Identity is an identity column (PostgreSQL) or AUTO_INCREMENT (MariaDB).
	Identity bool `json:"identity"`
	// Computed is a generated column whose value the server calculates.
	Computed bool `json:"computed"`
	// Collation is set for text columns on MariaDB.
	Collation string `json:"collation,omitempty"`
	// OnUpdate is MariaDB's ON UPDATE clause, for example current_timestamp().
	OnUpdate string `json:"on_update,omitempty"`
}

// Constraint is a primary key or unique constraint.
type Constraint struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
}

// ForeignKey is a foreign key constraint.
type ForeignKey struct {
	Name       string   `json:"name"`
	Columns    []string `json:"columns"`
	RefSchema  string   `json:"ref_schema"`
	RefTable   string   `json:"ref_table"`
	RefColumns []string `json:"ref_columns"`
	// OnUpdate and OnDelete are no_action, restrict, cascade, set_null or set_default.
	OnUpdate string `json:"on_update"`
	OnDelete string `json:"on_delete"`
}

// Check is a check constraint.
type Check struct {
	Name       string `json:"name"`
	Expression string `json:"expression"`
}

// Index is an index of a table.
type Index struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
	Unique  bool     `json:"unique"`
	// Constraint is true when the index belongs to a primary key or unique
	// constraint; it is changed through the constraint.
	Constraint bool   `json:"constraint"`
	Definition string `json:"definition"`
}

// StorageEngine is a MariaDB storage engine the server offers.
type StorageEngine struct {
	Name string `json:"name"`
	// Default is true for the engine new tables get without ENGINE.
	Default      bool   `json:"default"`
	Transactions bool   `json:"transactions"`
	Comment      string `json:"comment"`
}

// Structure describes a table with its keys, indexes and constraints.
type Structure struct {
	Comment string `json:"comment"`
	// Engine is the storage engine of a MariaDB table.
	Engine      string       `json:"engine,omitempty"`
	Columns     []Column     `json:"columns"`
	PrimaryKey  *Constraint  `json:"primary_key"`
	Uniques     []Constraint `json:"uniques"`
	ForeignKeys []ForeignKey `json:"foreign_keys"`
	Checks      []Check      `json:"checks"`
	Indexes     []Index      `json:"indexes"`
}

// Referential actions of foreign keys.
const (
	RefNoAction   = "no_action"
	RefRestrict   = "restrict"
	RefCascade    = "cascade"
	RefSetNull    = "set_null"
	RefSetDefault = "set_default"
)

// Dialect holds the engine-specific pieces of SQL the statement builder needs.
type Dialect interface {
	QuoteIdentifier(name string) (string, error)
	// Placeholder returns the n-th parameter marker (1-based).
	Placeholder(n int) string
	// QualifiedName returns the quoted name of a table.
	QualifiedName(database, schema, table string) (string, error)
	// ReadExpr returns an expression that reads col as text, cut to maxChars;
	// 0 reads the whole value.
	ReadExpr(quotedCol string, col Column, maxChars int) string
	// BinaryValueExpr returns the expression for parameter n written to a
	// binary column; the value is hex as ReadExpr prints it (\x... or 0x...).
	BinaryValueExpr(n int, col Column) string
	// ValueExpr returns the expression for parameter n written to or compared with col.
	ValueExpr(n int, col Column) string
	// ContainsExpr returns a case-insensitive "contains" test of col against
	// parameter n, whose value has LIKE wildcards escaped with a backslash.
	ContainsExpr(quotedCol string, col Column, n int) string
	// OrderExpr returns an ORDER BY term. NULL sorts as the smallest value on
	// every engine, so both systems show the same order.
	OrderExpr(quotedCol string, desc bool) string
	// InsertDefaults returns an INSERT that writes only default values.
	InsertDefaults(qualifiedName string) string
	// ReturningInsert reports whether INSERT ... RETURNING is available.
	ReturningInsert() bool
	// LimitOffset returns the LIMIT clause for the given parameter numbers.
	LimitOffset(limitParam, offsetParam int) string
}

// QuoteKind tells QuoteValues what a value becomes.
type QuoteKind int

// Quote kinds.
const (
	QuoteIdent   QuoteKind = iota // a quoted identifier
	QuoteLiteral                  // a string literal
	QuoteType                     // a type name, checked and written the server's way
	// QuotePassword turns a password into the quoted hash the server stores
	// for it (MariaDB: PASSWORD()). The connection is kept out of the
	// server's logs first, see ErrPasswordWouldBeLogged.
	QuotePassword
)

// QuoteItem is one value for QuoteValues.
type QuoteItem struct {
	Kind  QuoteKind
	Value string
}

// ErrUnknownType is a type name the server does not know.
var ErrUnknownType = errors.New("unknown type")

// ErrPasswordWouldBeLogged means the server's general log is on and the
// account cannot switch it off for its session, so a password sent for
// hashing would end up in the log.
var ErrPasswordWouldBeLogged = errors.New("the general query log is on and cannot be switched off for this session")

// ErrUnknownDatabase means the database does not exist on the server.
var ErrUnknownDatabase = errors.New("unknown database")

// TableName names a table or view as the server stores it.
type TableName struct {
	Database, Schema, Name string
}

// Inspector reads table structure.
type Inspector interface {
	// Columns lists the columns of a table or view in their order.
	Columns(ctx context.Context, db *sql.DB, database, schema, table string) ([]Column, error)
	// ResolveTable looks up a table or view and returns its names as the
	// server stores them; found is false when it does not exist. Statements
	// are built from these names, not from the request.
	ResolveTable(ctx context.Context, db *sql.DB, database, schema, table string) (name TableName, found bool, err error)
	// ResolveSchema looks up a schema (PostgreSQL) or database (MariaDB) by
	// its exact name and returns the names as the server stores them.
	ResolveSchema(ctx context.Context, db *sql.DB, database, schema string) (name TableName, found bool, err error)
	// QuoteValues lets the server turn values into SQL text: identifiers,
	// string literals and type names. The values travel as parameters, so
	// text from a request never becomes SQL in Tuplekit itself. It may change
	// the session (MariaDB: sql_mode); statements that use the result must
	// run on the same connection.
	QuoteValues(ctx context.Context, conn *sql.Conn, items []QuoteItem) ([]string, error)
	// Structure reads keys, indexes, constraints and the comment of a table.
	Structure(ctx context.Context, db *sql.DB, name TableName) (Structure, error)
	// StorageEngines lists the storage engines a MariaDB server offers for
	// new tables; PostgreSQL has none to choose.
	StorageEngines(ctx context.Context, db *sql.DB) ([]StorageEngine, error)
	// ReadOnlyTx starts a transaction in which the server rejects writes.
	ReadOnlyTx(ctx context.Context, db *sql.DB) (*sql.Tx, error)
	// StatementTimeout limits statements in tx to d.
	StatementTimeout(ctx context.Context, tx *sql.Tx, d time.Duration) error
	// SessionTimeout limits statements on a pinned connection. The SQL editor
	// discards the connection afterwards, so the setting never reaches the pool.
	SessionTimeout(ctx context.Context, conn *sql.Conn, d time.Duration) error
	// UseDatabase makes database the current one on a pinned connection
	// (MariaDB); PostgreSQL pools are bound to a database already.
	UseDatabase(ctx context.Context, conn *sql.Conn, database string) error
	// SearchPath makes schema the default for unqualified names on a pinned
	// connection (PostgreSQL).
	SearchPath(ctx context.Context, conn *sql.Conn, schema string) error
	// SessionID returns the server's id of a pinned connection.
	SessionID(ctx context.Context, conn *sql.Conn) (string, error)
	// CancelSession stops the statement running in that session, using another connection.
	CancelSession(ctx context.Context, db *sql.DB, sessionID string) error
	// DDLCommits reports whether structure changes commit at once and cannot
	// be rolled back (MariaDB), which rules out a dry run for them.
	DDLCommits() bool
	// TableColumns lists table and column names of a schema (PostgreSQL) or
	// database (MariaDB) for completion in the SQL editor.
	TableColumns(ctx context.Context, db *sql.DB, database, schema string) ([]TableColumns, error)
}

// TableColumns is a table with the names of its columns.
type TableColumns struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
}

// QueryTableColumns runs a query that returns (table, column) rows ordered by
// table and groups the columns by table.
func QueryTableColumns(ctx context.Context, db *sql.DB, query string, args ...any) ([]TableColumns, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TableColumns{}
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].Name != table {
			out = append(out, TableColumns{Name: table})
		}
		last := &out[len(out)-1]
		last.Columns = append(last.Columns, column)
	}
	return out, rows.Err()
}

// SingleStatementExecer runs one statement from the SQL editor or an SQL
// file so that the server refuses a second statement in the same text.
// PostgreSQL needs it: database/sql sends a statement without arguments over
// the simple protocol, which runs any number of statements. MariaDB
// connections run without multi-statements, so a plain ExecContext does.
type SingleStatementExecer interface {
	// ExecOne runs query on conn, also inside a transaction begun on it,
	// and returns the rows it changed.
	ExecOne(ctx context.Context, conn *sql.Conn, query string) (int64, error)
}
