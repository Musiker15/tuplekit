// SPDX-License-Identifier: AGPL-3.0-only

// Package postgres implements the driver for PostgreSQL 17 and newer.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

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

// Connect implements driver.Driver.
func (Driver) Connect(ctx context.Context, p driver.Params) (driver.Conn, error) {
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
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &Conn{conn: conn}, nil
}

// Conn is an open PostgreSQL connection.
type Conn struct{ conn *pgx.Conn }

// Close implements driver.Conn.
func (c *Conn) Close() error { return c.conn.Close(context.Background()) }

// ServerInfo implements driver.Conn.
func (c *Conn) ServerInfo(ctx context.Context) (driver.ServerInfo, error) {
	var info driver.ServerInfo
	var num int
	var ssl *bool
	err := c.conn.QueryRow(ctx, `SELECT current_setting('server_version'), current_setting('server_version_num')::int,
		current_user, current_database(), (SELECT ssl FROM pg_stat_ssl WHERE pid = pg_backend_pid())`).
		Scan(&info.Version, &num, &info.User, &info.Database, &ssl)
	if err != nil {
		return info, err
	}
	info.Engine = driver.Postgres
	info.Major, info.Minor = num/10000, num%10000
	info.Supported = info.Major >= MinMajor
	info.TLS = ssl != nil && *ssl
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
