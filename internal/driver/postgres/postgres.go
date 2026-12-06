// SPDX-License-Identifier: AGPL-3.0-only

// Package postgres implements the driver for PostgreSQL 17 and newer.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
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

// Objects implements driver.Driver.
func (Driver) Objects(ctx context.Context, db *sql.DB, _, schema, query string) ([]driver.Object, error) {
	rows, err := db.QueryContext(ctx, `SELECT n.nspname, c.relname, c.relkind::text,
			coalesce(obj_description(c.oid, 'pg_class'), ''), c.reltuples::bigint
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f') AND NOT c.relispartition
		  AND n.nspname = $1 AND ($2 = '' OR strpos(lower(c.relname), lower($2)) > 0)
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
