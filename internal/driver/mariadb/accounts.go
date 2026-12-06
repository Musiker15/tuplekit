// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// Accounts implements driver.AccountReader. It reads the grant tables in
// the mysql database, which needs SELECT on them.
func (Driver) Accounts(ctx context.Context, db *sql.DB) ([]driver.Account, error) {
	var current string
	if err := db.QueryRowContext(ctx, "SELECT CURRENT_USER()").Scan(&current); err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT u.User, u.Host, u.is_role, COALESCE(u.default_role, ''), u.password_expired, u.max_user_connections,
       COALESCE(JSON_VALUE(p.Priv, '$.account_locked'), ''),
       COALESCE(JSON_VALUE(p.Priv, '$.plugin'), ''),
       COALESCE(JSON_EXTRACT(p.Priv, '$.auth_or'), '')
FROM mysql.user u
JOIN mysql.global_priv p ON p.User = u.User AND p.Host = u.Host
ORDER BY u.User, u.Host`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.Account{}
	at := map[driver.AccountName]int{}
	for rows.Next() {
		var a driver.Account
		var isRole, expired, locked, plugin, alternatives string
		var maxConn int64
		if err := rows.Scan(&a.Name, &a.Host, &isRole, &a.DefaultRole, &expired, &maxConn, &locked, &plugin, &alternatives); err != nil {
			return nil, err
		}
		if isRole != "Y" {
			a.AuthPlugins = AuthPlugins(plugin, alternatives)
		}
		a.Role = isRole == "Y"
		a.System = (a.Name == "mariadb.sys" && a.Host == "localhost") || (a.Name == "PUBLIC" && a.Host == "")
		// CURRENT_USER() returns user@host; a role is never the current user.
		a.Current = !a.Role && current == a.Name+"@"+a.Host
		a.Attributes = []string{}
		if locked == "1" || locked == "true" {
			a.Attributes = append(a.Attributes, driver.AttrLocked)
		}
		if expired == "Y" {
			a.Attributes = append(a.Attributes, driver.AttrPasswordExpired)
		}
		a.ConnectionLimit = -1
		if maxConn > 0 {
			a.ConnectionLimit = int(maxConn)
		}
		a.MemberOf = []driver.Membership{}
		at[a.AccountName] = len(out)
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	mrows, err := db.QueryContext(ctx, "SELECT User, Host, Role, Admin_option FROM mysql.roles_mapping ORDER BY User, Host, Role")
	if err != nil {
		return nil, err
	}
	defer mrows.Close()
	for mrows.Next() {
		var n driver.AccountName
		var m driver.Membership
		var admin string
		if err := mrows.Scan(&n.Name, &n.Host, &m.Role, &admin); err != nil {
			return nil, err
		}
		m.AdminOption = admin == "Y"
		if i, ok := at[n]; ok {
			out[i].MemberOf = append(out[i].MemberOf, m)
		}
	}
	return out, mrows.Err()
}

// AuthPlugins lists the authentication plugins of an account from
// global_priv, in the order MariaDB tries them. An account with an OR chain
// has the list in auth_or, where an empty object stands for the main plugin;
// otherwise the main plugin is the only one. An empty main plugin means
// mysql_native_password.
func AuthPlugins(plugin, authOr string) []string {
	if plugin == "" {
		plugin = "mysql_native_password"
	}
	var chain []struct {
		Plugin string `json:"plugin"`
	}
	if authOr == "" || json.Unmarshal([]byte(authOr), &chain) != nil || len(chain) == 0 {
		return []string{plugin}
	}
	out := make([]string, len(chain))
	for i, c := range chain {
		out[i] = c.Plugin
		if out[i] == "" {
			out[i] = plugin
		}
	}
	return out
}

// privilegeName matches one privilege in a SHOW GRANTS line, such as
// "SELECT" or "CREATE TEMPORARY TABLES".
var privilegeName = regexp.MustCompile(`^[A-Z][A-Z_ ]*[A-Z]$`)

// GlobalPrivileges reads the privileges on *.* from the lines of SHOW
// GRANTS. Only lines of the form "GRANT <privileges> ON *.* TO" count, and
// only when every item is a plain privilege name, so a name that contains
// such text cannot add privileges.
func GlobalPrivileges(lines []string) []string {
	var out []string
	for _, line := range lines {
		rest, ok := strings.CutPrefix(line, "GRANT ")
		if !ok {
			continue
		}
		i := strings.Index(rest, " ON *.* TO ")
		if i < 0 {
			continue
		}
		items := strings.Split(rest[:i], ", ")
		valid := true
		for _, it := range items {
			if !privilegeName.MatchString(it) {
				valid = false
			}
		}
		if !valid {
			continue
		}
		for _, it := range items {
			if it != "USAGE" {
				out = append(out, it)
			}
		}
	}
	return out
}

// grantee is how information_schema names an account: 'name'@'host', with
// nothing escaped. It is compared as a parameter, never put into SQL.
func grantee(a driver.AccountName) string { return "'" + a.Name + "'@'" + a.Host + "'" }

// AccountGrants implements driver.AccountReader. Privileges on *.* come from
// SHOW GRANTS (information_schema leaves roles out there), those on
// databases and tables from information_schema.
func (d Driver) AccountGrants(ctx context.Context, db *sql.DB, a driver.AccountName) ([]driver.Grant, bool, error) {
	out := []driver.Grant{}
	var grantOpt string
	err := db.QueryRowContext(ctx, "SELECT Grant_priv FROM mysql.user WHERE User = ? AND Host = ?", a.Name, a.Host).Scan(&grantOpt)
	if errors.Is(err, sql.ErrNoRows) {
		return out, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	lines, err := d.showGrants(ctx, db, a)
	if err != nil {
		return nil, false, err
	}
	global := GlobalPrivileges(lines)
	if len(global) == 0 && grantOpt == "Y" {
		global = []string{"USAGE"}
	}
	for _, p := range global {
		out = append(out, driver.Grant{Object: driver.ObjectRef{Kind: driver.ObjGlobal}, Privilege: p, GrantOption: grantOpt == "Y"})
	}
	rows, err := db.QueryContext(ctx, `
SELECT 'database', TABLE_SCHEMA, '', PRIVILEGE_TYPE, IS_GRANTABLE FROM information_schema.SCHEMA_PRIVILEGES WHERE GRANTEE = ?
UNION ALL
SELECT 'table', TABLE_SCHEMA, TABLE_NAME, PRIVILEGE_TYPE, IS_GRANTABLE FROM information_schema.TABLE_PRIVILEGES WHERE GRANTEE = ?
ORDER BY 1, 2, 3, 4
LIMIT ?`, grantee(a), grantee(a), driver.MaxGrants+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var g driver.Grant
		var grantable string
		if err := rows.Scan(&g.Object.Kind, &g.Object.Database, &g.Object.Name, &g.Privilege, &grantable); err != nil {
			return nil, false, err
		}
		g.GrantOption = grantable == "YES"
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

// showGrants runs SHOW GRANTS for an account. The name and host are quoted
// by the server on a connection that is discarded afterwards, because
// QuoteValues changes its sql_mode. The lines also contain the password
// hash; only the privileges are taken from them.
func (d Driver) showGrants(ctx context.Context, db *sql.DB, a driver.AccountName) ([]string, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = conn.Raw(func(any) error { return sqldriver.ErrBadConn })
		_ = conn.Close()
	}()
	items := []driver.QuoteItem{{Kind: driver.QuoteLiteral, Value: a.Name}}
	if a.Host != "" {
		items = append(items, driver.QuoteItem{Kind: driver.QuoteLiteral, Value: a.Host})
	}
	q, err := d.QuoteValues(ctx, conn, items)
	if err != nil {
		return nil, err
	}
	account := q[0]
	if len(q) > 1 {
		account += "@" + q[1]
	}
	rows, err := conn.QueryContext(ctx, "SHOW GRANTS FOR "+account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, err
		}
		lines = append(lines, l)
	}
	return lines, rows.Err()
}
