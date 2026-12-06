// SPDX-License-Identifier: AGPL-3.0-only

// Package mariadb implements the driver for MariaDB 10.6 and newer.
package mariadb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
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
		WHERE TABLE_SCHEMA = ? AND (? = '' OR LOCATE(LOWER(?), LOWER(TABLE_NAME)) > 0)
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
