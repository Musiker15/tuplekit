// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"database/sql"
	"strings"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// Accounts implements driver.AccountReader. Roles named pg_ are the
// predefined roles of the server.
func (Driver) Accounts(ctx context.Context, db *sql.DB) ([]driver.Account, error) {
	rows, err := db.QueryContext(ctx, `
SELECT r.rolname, r.rolcanlogin, r.rolsuper, r.rolcreatedb, r.rolcreaterole, r.rolinherit,
       r.rolreplication, r.rolbypassrls, r.rolconnlimit,
       CASE WHEN r.rolvaliduntil IS NOT NULL AND isfinite(r.rolvaliduntil)
            THEN to_char(r.rolvaliduntil AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') ELSE '' END,
       r.rolname = current_user, r.rolname ~ '^pg_'
FROM pg_roles r
ORDER BY r.rolname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.Account{}
	at := map[string]int{}
	for rows.Next() {
		var a driver.Account
		var login, super, createDB, createRole, inherit, repl, bypass bool
		if err := rows.Scan(&a.Name, &login, &super, &createDB, &createRole, &inherit, &repl, &bypass,
			&a.ConnectionLimit, &a.ValidUntil, &a.Current, &a.System); err != nil {
			return nil, err
		}
		a.Role = !login
		a.Attributes = []string{}
		for _, f := range []struct {
			on   bool
			name string
		}{{login, driver.AttrLogin}, {super, driver.AttrSuperuser}, {createDB, driver.AttrCreateDB},
			{createRole, driver.AttrCreateRole}, {inherit, driver.AttrInherit}, {repl, driver.AttrReplication},
			{bypass, driver.AttrBypassRLS}} {
			if f.on {
				a.Attributes = append(a.Attributes, f.name)
			}
		}
		a.MemberOf = []driver.Membership{}
		at[a.Name] = len(out)
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Since PostgreSQL 16 a membership can be granted more than once, by
	// different grantors; the admin option counts if any grant has it.
	mrows, err := db.QueryContext(ctx, `
SELECT m.rolname, g.rolname, bool_or(am.admin_option)
FROM pg_auth_members am
JOIN pg_roles m ON m.oid = am.member
JOIN pg_roles g ON g.oid = am.roleid
GROUP BY m.rolname, g.rolname
ORDER BY 1, 2`)
	if err != nil {
		return nil, err
	}
	defer mrows.Close()
	for mrows.Next() {
		var member string
		var m driver.Membership
		if err := mrows.Scan(&member, &m.Role, &m.AdminOption); err != nil {
			return nil, err
		}
		if i, ok := at[member]; ok {
			out[i].MemberOf = append(out[i].MemberOf, m)
		}
	}
	return out, mrows.Err()
}

// AccountGrants implements driver.AccountReader. It lists explicit grants
// only: an owner's rights come from owning the object and are left out.
func (Driver) AccountGrants(ctx context.Context, db *sql.DB, a driver.AccountName) ([]driver.Grant, bool, error) {
	rows, err := db.QueryContext(ctx, `
WITH r AS (SELECT oid FROM pg_roles WHERE rolname = $1)
SELECT 'database', d.datname, '', '', x.privilege_type, x.is_grantable
FROM pg_database d, aclexplode(d.datacl) x, r
WHERE x.grantee = r.oid AND x.grantee <> d.datdba
UNION ALL
SELECT 'schema', current_database(), n.nspname, '', x.privilege_type, x.is_grantable
FROM pg_namespace n, aclexplode(n.nspacl) x, r
WHERE x.grantee = r.oid AND x.grantee <> n.nspowner
  AND n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'
UNION ALL
SELECT CASE WHEN c.relkind = 'S' THEN 'sequence' ELSE 'table' END, current_database(), n.nspname, c.relname,
       x.privilege_type, x.is_grantable
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace, aclexplode(c.relacl) x, r
WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f', 'S') AND x.grantee = r.oid AND x.grantee <> c.relowner
  AND n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'
UNION ALL
SELECT CASE d.defaclobjtype WHEN 'r' THEN 'default_tables' WHEN 'S' THEN 'default_sequences'
         WHEN 'f' THEN 'default_functions' WHEN 'T' THEN 'default_types' WHEN 'n' THEN 'default_schemas'
         ELSE 'default_other' END,
       current_database(), coalesce(n.nspname, ''), o.rolname, x.privilege_type, x.is_grantable
FROM pg_default_acl d JOIN pg_roles o ON o.oid = d.defaclrole
     LEFT JOIN pg_namespace n ON n.oid = d.defaclnamespace, aclexplode(d.defaclacl) x, r
WHERE x.grantee = r.oid AND x.grantee <> d.defaclrole
ORDER BY 1, 2, 3, 4, 5
LIMIT $2`, a.Name, driver.MaxGrants+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []driver.Grant{}
	for rows.Next() {
		var g driver.Grant
		if err := rows.Scan(&g.Object.Kind, &g.Object.Database, &g.Object.Schema, &g.Object.Name,
			&g.Privilege, &g.GrantOption); err != nil {
			return nil, false, err
		}
		g.Privilege = strings.ToUpper(g.Privilege)
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(out) > driver.MaxGrants {
		return out[:driver.MaxGrants], true, nil
	}
	return out, false, nil
}
