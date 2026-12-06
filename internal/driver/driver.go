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
	Engine() Engine
	DefaultPort() int
	// QuoteIdentifier returns name as a quoted identifier, or an error if the
	// engine cannot represent it.
	QuoteIdentifier(name string) (string, error)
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
