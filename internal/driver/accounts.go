// SPDX-License-Identifier: AGPL-3.0-only

package driver

import (
	"context"
	"database/sql"
)

// AccountName names a database account. PostgreSQL roles have a name only;
// MariaDB users have a name and a host, MariaDB roles an empty host.
type AccountName struct {
	Name string `json:"name"`
	Host string `json:"host"`
}

// Account attributes. PostgreSQL knows the role attributes, MariaDB the
// account states.
const (
	AttrLogin           = "login"
	AttrSuperuser       = "superuser"
	AttrCreateDB        = "createdb"
	AttrCreateRole      = "createrole"
	AttrInherit         = "inherit"
	AttrReplication     = "replication"
	AttrBypassRLS       = "bypassrls"
	AttrLocked          = "locked"
	AttrPasswordExpired = "password_expired"
)

// Account is a database user or role.
type Account struct {
	AccountName
	// Role is true for accounts that cannot sign in: a PostgreSQL role
	// without LOGIN or a MariaDB role.
	Role bool `json:"role"`
	// System marks accounts of the server itself (PostgreSQL's predefined
	// pg_ roles, MariaDB's mariadb.sys); Tuplekit does not change them.
	System bool `json:"system"`
	// Current is the account this connection signs in with.
	Current    bool     `json:"current"`
	Attributes []string `json:"attributes"`
	// ConnectionLimit is -1 when there is no limit.
	ConnectionLimit int `json:"connection_limit"`
	// ValidUntil is the end of the password's validity (PostgreSQL, RFC 3339).
	ValidUntil string `json:"valid_until,omitempty"`
	// DefaultRole is the role a MariaDB user starts with.
	DefaultRole string       `json:"default_role,omitempty"`
	MemberOf    []Membership `json:"member_of"`
	// AuthPlugins are the authentication plugins of a MariaDB user, such as
	// mysql_native_password or unix_socket.
	AuthPlugins []string `json:"auth_plugins,omitempty"`
}

// Has reports whether the account has an attribute.
func (a Account) Has(attr string) bool {
	for _, v := range a.Attributes {
		if v == attr {
			return true
		}
	}
	return false
}

// Membership says that an account is a member of a role.
type Membership struct {
	Role string `json:"role"`
	// AdminOption lets the member grant the role to others.
	AdminOption bool `json:"admin_option"`
}

// Object kinds a privilege can be granted on.
const (
	ObjGlobal       = "global"        // MariaDB: *.*
	ObjDatabase     = "database"      // both
	ObjSchema       = "schema"        // PostgreSQL
	ObjTable        = "table"         // both; views included
	ObjSequence     = "sequence"      // PostgreSQL
	ObjAllTables    = "all_tables"    // PostgreSQL: every table in a schema
	ObjAllSequences = "all_sequences" // PostgreSQL: every sequence in a schema
	// Default privileges (PostgreSQL): objects a role creates from now on,
	// in one schema or in every schema. ObjectRef.Name holds that role.
	ObjDefaultTables    = "default_tables"
	ObjDefaultSequences = "default_sequences"
	ObjDefaultFunctions = "default_functions"
	ObjDefaultTypes     = "default_types"
	ObjDefaultSchemas   = "default_schemas"
)

// DefaultKinds maps each kind of default privilege to the word ALTER
// DEFAULT PRIVILEGES uses for it.
var DefaultKinds = map[string]string{
	ObjDefaultTables: "TABLES", ObjDefaultSequences: "SEQUENCES", ObjDefaultFunctions: "FUNCTIONS",
	ObjDefaultTypes: "TYPES", ObjDefaultSchemas: "SCHEMAS",
}

// ObjectRef names what a privilege applies to.
type ObjectRef struct {
	Kind     string `json:"kind"`
	Database string `json:"database,omitempty"`
	Schema   string `json:"schema,omitempty"`
	Name     string `json:"name,omitempty"`
}

// Grant is one privilege an account holds directly.
type Grant struct {
	Object    ObjectRef `json:"object"`
	Privilege string    `json:"privilege"`
	// GrantOption lets the account pass the privilege on.
	GrantOption bool `json:"grant_option"`
}

// AccountReader reads database accounts and their privileges.
type AccountReader interface {
	// Accounts lists all users and roles of the server with their
	// memberships.
	Accounts(ctx context.Context, db *sql.DB) ([]Account, error)
	// AccountGrants lists the privileges the account holds directly. On
	// PostgreSQL these are the privileges on databases and those on schemas,
	// tables and sequences of the database db is connected to. Truncated is
	// true when there were more than MaxGrants.
	AccountGrants(ctx context.Context, db *sql.DB, a AccountName) (grants []Grant, truncated bool, err error)
}

// MaxGrants limits how many privileges AccountGrants returns.
const MaxGrants = 5000
