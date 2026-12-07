// SPDX-License-Identifier: AGPL-3.0-only

package ddl

import "github.com/Musiker15/tuplekit/internal/driver"

// Changes to the row-level security of a PostgreSQL table.
const (
	EnableRowSecurity  = "enable"
	DisableRowSecurity = "disable"
	ForceRowSecurity   = "force"
	NoForceRowSecurity = "no_force"
	DropPolicy         = "drop_policy"
)

// RowSecurityChange switches row-level security of a table or drops one of
// its policies. The caller checks table and policy against the catalog;
// the server quotes the names. New policies are written in the SQL editor,
// because their conditions are SQL.
type RowSecurityChange struct {
	Action string `json:"action"`
	Schema string `json:"schema"`
	Table  string `json:"table"`
	// Policy names the policy DropPolicy drops.
	Policy string `json:"policy"`
}

// WriteRowSecurity builds the statement of a row-level security change.
func WriteRowSecurity(d driver.Driver, c RowSecurityChange) (Result, error) {
	if d.Engine() != driver.Postgres {
		return Result{}, bad("not_supported", "action", "row-level security exists on PostgreSQL only")
	}
	if c.Schema == "" || c.Table == "" {
		return Result{}, bad("invalid_name", "table", "schema and table are required")
	}
	b := &builder{d: d, engine: d.Engine()}
	table := b.pend(driver.QuoteIdent, c.Schema) + "." + b.pend(driver.QuoteIdent, c.Table)
	destructive := false
	switch c.Action {
	case EnableRowSecurity:
		b.add("ALTER TABLE " + table + " ENABLE ROW LEVEL SECURITY")
	case DisableRowSecurity:
		// The policies stay, but nobody is held to them any more.
		b.add("ALTER TABLE " + table + " DISABLE ROW LEVEL SECURITY")
		destructive = true
	case ForceRowSecurity:
		b.add("ALTER TABLE " + table + " FORCE ROW LEVEL SECURITY")
	case NoForceRowSecurity:
		b.add("ALTER TABLE " + table + " NO FORCE ROW LEVEL SECURITY")
		destructive = true
	case DropPolicy:
		if c.Policy == "" {
			return Result{}, bad("invalid_name", "policy", "policy is required")
		}
		b.add("DROP POLICY " + b.pend(driver.QuoteIdent, c.Policy) + " ON " + table)
		destructive = true
	default:
		return Result{}, bad("invalid_action", "action", "unknown action %q", c.Action)
	}
	res := Result{Statements: b.out, Pending: b.pending, Destructive: destructive}
	if err := checkPlaceholders(res); err != nil {
		return Result{}, err
	}
	return res, nil
}
