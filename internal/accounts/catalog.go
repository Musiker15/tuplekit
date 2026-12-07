// SPDX-License-Identifier: AGPL-3.0-only

// Package accounts builds the statements that create, change and drop
// database users and roles and grant or revoke their privileges.
package accounts

import (
	"regexp"
	"strings"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// Attribute is a setting of an account that can be switched on or off.
type Attribute struct {
	Name string `json:"name"`
	// Powerful attributes give rights over the whole server; switching them
	// on needs the account name typed as confirmation.
	Powerful bool `json:"powerful"`
}

// Privilege is a privilege that can be granted on a kind of object.
type Privilege struct {
	Name     string `json:"name"`
	Powerful bool   `json:"powerful"`
}

// Catalog lists what an engine offers: account attributes and, per object
// kind, the privileges.
type Catalog struct {
	Attributes []Attribute            `json:"attributes"`
	Objects    map[string][]Privilege `json:"objects"`
	Powerful   map[string]bool        `json:"-"`
	byKind     map[string]map[string]string
}

var pgTable = []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE", "REFERENCES", "TRIGGER", "MAINTAIN"}
var pgSequence = []string{"USAGE", "SELECT", "UPDATE"}

var mariaGlobal = []string{"SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "RELOAD", "SHUTDOWN",
	"PROCESS", "FILE", "REFERENCES", "INDEX", "ALTER", "SHOW DATABASES", "SUPER", "CREATE TEMPORARY TABLES",
	"LOCK TABLES", "EXECUTE", "REPLICATION SLAVE", "BINLOG MONITOR", "CREATE VIEW", "SHOW VIEW",
	"CREATE ROUTINE", "ALTER ROUTINE", "CREATE USER", "EVENT", "TRIGGER", "CREATE TABLESPACE",
	"DELETE HISTORY", "SET USER", "FEDERATED ADMIN", "CONNECTION ADMIN", "READ_ONLY ADMIN",
	"REPLICATION SLAVE ADMIN", "REPLICATION MASTER ADMIN", "BINLOG ADMIN", "BINLOG REPLAY", "SLAVE MONITOR",
	"ALL PRIVILEGES"}

// mariaGlobalHarmless are the privileges on *.* that give no rights over
// other accounts or the server. Every other privilege on *.* is powerful:
// reading or writing every database includes the grant tables in mysql.
var mariaGlobalHarmless = map[string]bool{"SHOW DATABASES": true, "CREATE TEMPORARY TABLES": true,
	"LOCK TABLES": true, "SHOW VIEW": true, "BINLOG MONITOR": true, "SLAVE MONITOR": true, "USAGE": true}

var mariaDatabase = []string{"SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "REFERENCES", "INDEX",
	"ALTER", "CREATE TEMPORARY TABLES", "LOCK TABLES", "EXECUTE", "CREATE VIEW", "SHOW VIEW", "CREATE ROUTINE",
	"ALTER ROUTINE", "EVENT", "TRIGGER", "DELETE HISTORY", "ALL PRIVILEGES"}

var mariaTable = []string{"SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "REFERENCES", "INDEX",
	"ALTER", "CREATE VIEW", "SHOW VIEW", "TRIGGER", "DELETE HISTORY", "ALL PRIVILEGES"}

// pgRiskyRoles are predefined roles whose members can read server files,
// run programs on the server or read and write every table.
var pgRiskyRoles = map[string]bool{"pg_read_server_files": true, "pg_write_server_files": true,
	"pg_execute_server_program": true, "pg_read_all_data": true, "pg_write_all_data": true}

func privileges(names []string, powerful func(string) bool) []Privilege {
	out := make([]Privilege, len(names))
	for i, n := range names {
		out[i] = Privilege{Name: n, Powerful: powerful(n)}
	}
	return out
}

func never(string) bool { return false }

// CatalogFor returns what an engine offers.
func CatalogFor(e driver.Engine) Catalog {
	var c Catalog
	switch e {
	case driver.Postgres:
		c.Attributes = []Attribute{{driver.AttrLogin, false}, {driver.AttrInherit, false},
			{driver.AttrCreateDB, false}, {driver.AttrCreateRole, false}, {driver.AttrSuperuser, true},
			{driver.AttrReplication, true}, {driver.AttrBypassRLS, true}}
		c.Objects = map[string][]Privilege{
			driver.ObjDatabase:     privileges([]string{"CONNECT", "CREATE", "TEMPORARY"}, never),
			driver.ObjSchema:       privileges([]string{"USAGE", "CREATE"}, never),
			driver.ObjTable:        privileges(pgTable, never),
			driver.ObjAllTables:    privileges(pgTable, never),
			driver.ObjSequence:     privileges(pgSequence, never),
			driver.ObjAllSequences: privileges(pgSequence, never),
			// Default privileges for objects created from now on.
			driver.ObjDefaultTables:    privileges(pgTable, never),
			driver.ObjDefaultSequences: privileges(pgSequence, never),
			driver.ObjDefaultFunctions: privileges([]string{"EXECUTE"}, never),
			driver.ObjDefaultTypes:     privileges([]string{"USAGE"}, never),
			driver.ObjDefaultSchemas:   privileges([]string{"USAGE", "CREATE"}, never),
		}
	case driver.MariaDB:
		c.Attributes = []Attribute{{driver.AttrLocked, false}, {driver.AttrPasswordExpired, false}}
		c.Objects = map[string][]Privilege{
			driver.ObjGlobal:   privileges(mariaGlobal, func(n string) bool { return !mariaGlobalHarmless[n] }),
			driver.ObjDatabase: privileges(mariaDatabase, never),
			driver.ObjTable:    privileges(mariaTable, never),
		}
	}
	c.byKind = map[string]map[string]string{}
	for kind, ps := range c.Objects {
		c.byKind[kind] = map[string]string{}
		for _, p := range ps {
			c.byKind[kind][p.Name] = p.Name
		}
	}
	c.Powerful = map[string]bool{}
	for _, a := range c.Attributes {
		c.Powerful[a.Name] = a.Powerful
	}
	return c
}

func (c Catalog) hasAttribute(name string) bool {
	_, ok := c.Powerful[name]
	return ok
}

// privilege returns the catalog's own spelling of a privilege that can be
// granted on a kind of object. The statement is built from this string, not
// from the request, so only names of the catalog reach the SQL.
func (c Catalog) privilege(kind, name string) (string, bool) {
	p, ok := c.byKind[kind][name]
	return p, ok
}

// PowerfulGrant reports whether a privilege gives rights over the whole
// server or over other accounts. On MariaDB that is every privilege on *.*
// except a few harmless ones, a grant option on *.*, and every privilege on
// the mysql database, which holds the accounts.
func PowerfulGrant(e driver.Engine, g driver.Grant) bool {
	if e != driver.MariaDB {
		return false
	}
	switch g.Object.Kind {
	case driver.ObjGlobal:
		return !mariaGlobalHarmless[g.Privilege] || g.GrantOption
	case driver.ObjDatabase, driver.ObjTable:
		return likeMatches(g.Object.Database, "mysql")
	}
	return false
}

// PowerfulRole reports whether membership in a role gives powerful rights:
// on PostgreSQL a role with a powerful attribute (members can switch to it)
// or one of the predefined roles for server files and all data; on MariaDB a
// role that holds a powerful privilege.
func PowerfulRole(e driver.Engine, role driver.Account, grants []driver.Grant) bool {
	switch e {
	case driver.Postgres:
		if pgRiskyRoles[role.Name] {
			return true
		}
		cat := CatalogFor(e)
		for _, a := range role.Attributes {
			if cat.Powerful[a] {
				return true
			}
		}
	case driver.MariaDB:
		for _, g := range grants {
			if PowerfulGrant(e, g) {
				return true
			}
		}
	}
	return false
}

// likeMatches reports whether a MariaDB database pattern from a grant (with
// the wildcards % and _ and the escape \) matches name, ignoring case.
func likeMatches(pattern, name string) bool {
	var sb strings.Builder
	sb.WriteString("(?is)^")
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case c == '\\' && i+1 < len(pattern):
			i++
			sb.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
		case c == '%':
			sb.WriteString(".*")
		case c == '_':
			sb.WriteString(".")
		default:
			sb.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
		}
	}
	sb.WriteString("$")
	re, err := regexp.Compile(sb.String())
	return err == nil && re.MatchString(name)
}
