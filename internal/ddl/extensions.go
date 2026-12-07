// SPDX-License-Identifier: AGPL-3.0-only

package ddl

import "github.com/Musiker15/tuplekit/internal/driver"

// Changes to a PostgreSQL extension.
const (
	InstallExtension = "install"
	UpdateExtension  = "update"
	RemoveExtension  = "remove"
)

// ExtensionChange installs, updates or removes an extension. The caller
// checks name, schema and version against the server's catalog first; the
// server quotes them.
type ExtensionChange struct {
	Action string `json:"action"`
	Name   string `json:"name"`
	// Schema receives a new extension's objects; empty for the server's
	// choice.
	Schema string `json:"schema"`
	// Version to install or update to; empty for the default.
	Version string `json:"version"`
	// Cascade also installs the extensions this one needs.
	Cascade bool `json:"cascade"`
}

// WriteExtension builds the statement of an extension change.
func WriteExtension(d driver.Driver, c ExtensionChange) (Result, error) {
	if d.Engine() != driver.Postgres {
		return Result{}, bad("not_supported", "action", "extensions exist on PostgreSQL only")
	}
	b := &builder{d: d, engine: d.Engine()}
	if c.Name == "" {
		return Result{}, bad("invalid_name", "name", "name is required")
	}
	name := b.pend(driver.QuoteIdent, c.Name)
	var sql string
	destructive := false
	switch c.Action {
	case InstallExtension:
		sql = "CREATE EXTENSION " + name
		if c.Schema != "" {
			sql += " SCHEMA " + b.pend(driver.QuoteIdent, c.Schema)
		}
		if c.Version != "" {
			sql += " VERSION " + b.pend(driver.QuoteLiteral, c.Version)
		}
		if c.Cascade {
			sql += " CASCADE"
		}
	case UpdateExtension:
		sql = "ALTER EXTENSION " + name + " UPDATE"
		if c.Version != "" {
			sql += " TO " + b.pend(driver.QuoteLiteral, c.Version)
		}
	case RemoveExtension:
		// Without CASCADE: the server refuses while other objects depend
		// on the extension and names them.
		sql = "DROP EXTENSION " + name
		destructive = true
	default:
		return Result{}, bad("invalid_action", "action", "unknown action %q", c.Action)
	}
	b.add(sql)
	res := Result{Statements: b.out, Pending: b.pending, Destructive: destructive}
	if err := checkPlaceholders(res); err != nil {
		return Result{}, err
	}
	return res, nil
}
