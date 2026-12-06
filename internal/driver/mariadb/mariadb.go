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

// Connect implements driver.Driver.
func (Driver) Connect(ctx context.Context, p driver.Params) (driver.Conn, error) {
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
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Conn{db: db}, nil
}

// Conn is an open MariaDB connection.
type Conn struct{ db *sql.DB }

// Close implements driver.Conn.
func (c *Conn) Close() error { return c.db.Close() }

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

// ServerInfo implements driver.Conn.
func (c *Conn) ServerInfo(ctx context.Context) (driver.ServerInfo, error) {
	var info driver.ServerInfo
	var db sql.NullString
	if err := c.db.QueryRowContext(ctx, `SELECT VERSION(), CURRENT_USER(), DATABASE()`).Scan(&info.Version, &info.User, &db); err != nil {
		return info, err
	}
	info.Database = db.String
	var name, cipher string
	if err := c.db.QueryRowContext(ctx, `SHOW SESSION STATUS LIKE 'Ssl_cipher'`).Scan(&name, &cipher); err == nil {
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
