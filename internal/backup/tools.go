// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Target is the database a dump or restore connects to.
type Target struct {
	Engine string // postgres or mariadb
	// Host is the name the server's certificate is checked against; Addr
	// is the checked address to connect to (see driver.AllowList.Resolve).
	Host     string
	Addr     string
	Port     int
	Database string
	Username string
	Password string
	// TLS is verify-full or disable; CACert is a PEM bundle or empty for
	// the system's certificates.
	TLS    string
	CACert string
}

// Tools finds the dump programs. The zero value searches the places Debian
// installs them and PATH.
type Tools struct {
	// PostgresGlob finds pg_dump, pg_restore and psql of every installed
	// version; it defaults to Debian's /usr/lib/postgresql/*/bin.
	PostgresGlob string
}

// ErrToolMissing means a dump program is not installed.
var ErrToolMissing = errors.New("the dump program is not installed")

// ErrToolTooOld means the newest pg_dump is older than the server.
var ErrToolTooOld = errors.New("pg_dump is older than the database server")

var versionPattern = regexp.MustCompile(`\(PostgreSQL\) (\d+)`)

// postgres returns the newest pg_dump, pg_restore or psql, which handles
// every older server too. pg_dump refuses servers newer than itself.
func (t Tools) postgres(ctx context.Context, name string, serverMajor int) (string, string, error) {
	glob := t.PostgresGlob
	if glob == "" {
		glob = "/usr/lib/postgresql/*/bin"
	}
	dirs, _ := filepath.Glob(glob)
	candidates := []string{}
	for _, d := range dirs {
		candidates = append(candidates, filepath.Join(d, name))
	}
	if p, err := exec.LookPath(name); err == nil {
		candidates = append(candidates, p)
	}
	type found struct {
		path, version string
		major         int
	}
	var all []found
	for _, p := range candidates {
		vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		out, err := exec.CommandContext(vctx, p, "--version").Output() //nolint:gosec // p comes from the fixed install paths or PATH
		cancel()
		if err != nil {
			continue
		}
		m := versionPattern.FindSubmatch(out)
		if m == nil {
			continue
		}
		major, _ := strconv.Atoi(string(m[1]))
		all = append(all, found{p, strings.TrimSpace(string(out)), major})
	}
	if len(all) == 0 {
		return "", "", fmt.Errorf("%w: %s", ErrToolMissing, name)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].major > all[j].major })
	if all[0].major < serverMajor {
		return "", "", fmt.Errorf("%w: %s is version %d, the server %d", ErrToolTooOld, name, all[0].major, serverMajor)
	}
	return all[0].path, all[0].version, nil
}

// mariadb returns the first of the names found on PATH.
func (Tools) mariadb(ctx context.Context, names ...string) (string, string, error) {
	for _, n := range names {
		p, err := exec.LookPath(n)
		if err != nil {
			continue
		}
		vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		out, _ := exec.CommandContext(vctx, p, "--version").Output() //nolint:gosec // p comes from PATH
		cancel()
		return p, strings.TrimSpace(string(out)), nil
	}
	return "", "", fmt.Errorf("%w: %s", ErrToolMissing, names[0])
}

// command is a prepared run of a dump program: never through a shell, with
// credentials in files of a private directory, and with an environment of
// its own, so ~/.pgpass, ~/.my.cnf and PG* variables of the service do not
// count.
type command struct {
	path    string
	args    []string
	env     []string
	version string
	dir     string
}

func (c *command) cleanup() { _ = os.RemoveAll(c.dir) }

// hostPattern is a DNS name or an IPv4 address; IPv6 addresses are checked
// with netip. A comma would make libpq try several hosts, one of them
// unchecked.
var hostPattern = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)

// checkTarget refuses hosts and credentials a program could misread.
func checkTarget(t Target) error {
	for _, h := range []string{t.Host, t.Addr} {
		if h == "" {
			continue
		}
		if _, err := netip.ParseAddr(h); err != nil && !hostPattern.MatchString(h) {
			return fmt.Errorf("the host %q cannot be passed to the dump program", h)
		}
	}
	if strings.ContainsAny(t.Username+t.Password, "\x00\n\r") {
		return errors.New("an account or password with a line break cannot be passed to the dump program")
	}
	return nil
}

// prepare writes the credential files of t into a new private directory
// below tmp.
func prepare(tmp string, t Target) (*command, error) {
	if err := checkTarget(t); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(tmp, "run-")
	if err != nil {
		return nil, err
	}
	c := &command{dir: dir, env: []string{"HOME=" + dir, "LC_ALL=C", "PATH=" + os.Getenv("PATH")}}
	write := func(name, content string) (string, error) {
		p := filepath.Join(dir, name)
		return p, os.WriteFile(p, []byte(content), 0o600)
	}
	if t.Engine == "postgres" {
		pass, err := write("pgpass", "*:*:*:"+pgpassEscape(t.Username)+":"+pgpassEscape(t.Password)+"\n")
		if err != nil {
			c.cleanup()
			return nil, err
		}
		c.env = append(c.env, "PGHOST="+t.Host, "PGPORT="+strconv.Itoa(t.Port), "PGUSER="+t.Username,
			"PGPASSFILE="+pass, "PGCONNECT_TIMEOUT=10", "PGAPPNAME=tuplekit", "PGSSLMODE="+sslMode(t.TLS))
		if t.Addr != "" && t.Addr != t.Host {
			c.env = append(c.env, "PGHOSTADDR="+t.Addr)
		}
		if t.TLS != "disable" {
			root := "system"
			if t.CACert != "" {
				if root, err = write("ca.pem", t.CACert); err != nil {
					c.cleanup()
					return nil, err
				}
			}
			c.env = append(c.env, "PGSSLROOTCERT="+root)
		}
		return c, nil
	}
	cnf, err := mariaOptions(t, func(pem string) (string, error) { return write("ca.pem", pem) })
	if err == nil {
		var p string
		if p, err = write("client.cnf", cnf); err == nil {
			// --defaults-file must come first and replaces every other
			// option file.
			c.args = []string{"--defaults-file=" + p}
		}
	}
	if err != nil {
		c.cleanup()
		return nil, err
	}
	return c, nil
}

func sslMode(tls string) string {
	if tls == "disable" {
		return "disable"
	}
	return "verify-full"
}

// pgpassEscape escapes : and \ as .pgpass needs.
func pgpassEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `:`, `\:`).Replace(s)
}

// conninfo returns a libpq connection string that names only the database,
// so a database name containing "=" cannot add parameters.
func conninfo(database string) string {
	return "dbname='" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(database) + "'"
}

// optionValue quotes a value for a MariaDB option file. Option files know
// the escapes \\, \n, \r, \t and \s, but not an escaped quote, so a value
// is put in the kind of quotes it does not contain.
func optionValue(v string) (string, error) {
	esc := strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(v)
	switch {
	case !strings.Contains(v, `"`):
		return `"` + esc + `"`, nil
	case !strings.Contains(v, `'`):
		return `'` + esc + `'`, nil
	}
	return "", errors.New("a value with both kinds of quotes cannot be written to a MariaDB option file")
}

func mariaOptions(t Target, writeCA func(string) (string, error)) (string, error) {
	host := t.Host
	if t.TLS == "disable" && t.Addr != "" {
		// Without TLS no certificate is checked, so the checked address
		// can be used directly.
		host = t.Addr
	}
	var b strings.Builder
	b.WriteString("[client]\n")
	for _, kv := range [][2]string{{"host", host}, {"user", t.Username}, {"password", t.Password}} {
		v, err := optionValue(kv[1])
		if err != nil {
			return "", fmt.Errorf("%s: %w", kv[0], err)
		}
		b.WriteString(kv[0] + " = " + v + "\n")
	}
	b.WriteString("port = " + strconv.Itoa(t.Port) + "\n")
	b.WriteString("protocol = tcp\n")
	if t.TLS == "disable" {
		b.WriteString("skip-ssl\n")
		return b.String(), nil
	}
	b.WriteString("ssl\nssl-verify-server-cert\n")
	if t.CACert != "" {
		p, err := writeCA(t.CACert)
		if err != nil {
			return "", err
		}
		v, err := optionValue(p)
		if err != nil {
			return "", err
		}
		b.WriteString("ssl-ca = " + v + "\n")
	}
	return b.String(), nil
}

// checkDatabaseName refuses names a dump program could read as an option.
func checkDatabaseName(name string) error {
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsAny(name, "\x00\n") {
		return errors.New("this database name cannot be passed to the dump program")
	}
	return nil
}

// dumpCommand prepares pg_dump or mariadb-dump for t.
func (tl Tools) dumpCommand(ctx context.Context, tmp string, t Target, serverMajor int) (*command, error) {
	if err := checkDatabaseName(t.Database); err != nil {
		return nil, err
	}
	var path, version string
	var err error
	if t.Engine == "postgres" {
		path, version, err = tl.postgres(ctx, "pg_dump", serverMajor)
	} else {
		path, version, err = tl.mariadb(ctx, "mariadb-dump", "mysqldump")
	}
	if err != nil {
		return nil, err
	}
	c, err := prepare(tmp, t)
	if err != nil {
		return nil, err
	}
	c.path, c.version = path, version
	if t.Engine == "postgres" {
		c.args = append(c.args, "--format=custom", "--no-password", "--verbose", "--dbname="+conninfo(t.Database))
	} else {
		c.args = append(c.args, "--single-transaction", "--routines", "--triggers", "--events", "--hex-blob",
			"--no-tablespaces", "--default-character-set=utf8mb4", "--verbose", t.Database)
	}
	return c, nil
}

// restoreCommand prepares pg_restore or the mariadb client that reads a
// dump from standard input into t.Database. clean drops the objects of the
// dump first (PostgreSQL).
func (tl Tools) restoreCommand(ctx context.Context, tmp string, t Target, serverMajor int, clean bool) (*command, error) {
	if err := checkDatabaseName(t.Database); err != nil {
		return nil, err
	}
	var path, version string
	var err error
	if t.Engine == "postgres" {
		path, version, err = tl.postgres(ctx, "pg_restore", serverMajor)
	} else {
		path, version, err = tl.mariadb(ctx, "mariadb", "mysql")
	}
	if err != nil {
		return nil, err
	}
	c, err := prepare(tmp, t)
	if err != nil {
		return nil, err
	}
	c.path, c.version = path, version
	if t.Engine == "postgres" {
		c.args = append(c.args, "--no-password", "--verbose", "--exit-on-error", "--single-transaction")
		if clean {
			c.args = append(c.args, "--clean", "--if-exists")
		}
		c.args = append(c.args, "--dbname="+conninfo(t.Database))
	} else {
		c.args = append(c.args, "--batch", "--binary-mode", "--database="+t.Database)
	}
	return c, nil
}
