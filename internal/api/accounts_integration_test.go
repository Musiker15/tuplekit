// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"database/sql"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"

	"github.com/Musiker15/tuplekit/internal/accounts"
	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
)

// signIn opens a connection as another account and runs query; it returns
// the error of whichever step failed.
func (s server) signIn(t *testing.T, user, password, query string) error {
	t.Helper()
	addr := net.JoinHostPort(s.host, strconv.Itoa(s.port))
	var dsn, drv string
	if s.engine == "postgres" {
		drv = "pgx"
		dsn = "postgres://" + url.UserPassword(user, password).String() + "@" + addr + "/sample?sslmode=disable"
	} else {
		drv = "mysql"
		cfg := mysql.NewConfig()
		// No default database: a new user may not have one.
		cfg.User, cfg.Passwd, cfg.Net, cfg.Addr = user, password, "tcp", addr
		dsn = cfg.FormatDSN()
	}
	db, err := sql.Open(drv, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(context.Background(), query); err != nil {
		return err
	}
	return nil
}

func TestDatabaseAccountsAgainstRealServers(t *testing.T) {
	for _, image := range testImages() {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, image)
			ctx := context.Background()
			pg := s.engine == "postgres"
			e := newEnv(t)
			e.cfg.Connections.AllowedHosts = append(e.cfg.Connections.AllowedHosts, s.host)
			e.a.allow, _ = driver.NewAllowList(e.cfg.Connections.AllowedHosts)
			admin := e.session(e.user("ann", authz.Admin), true, true)
			// On PostgreSQL the container's user is a superuser; on MariaDB the
			// account administration needs root.
			login := "app"
			if !pg {
				login = "root"
			}
			var conn connectionView
			e.do("POST", "/connections", map[string]any{"name": "srv", "engine": s.engine, "host": s.host, "port": s.port,
				"database": "sample", "tls_mode": "disable", "username": login, "password": "app-pw", "environment": data.EnvProduction}, admin).json(&conn)
			base := "/connections/" + conn.ID + "/accounts"
			if _, err := s.admin.ExecContext(ctx, "CREATE TABLE items (id int PRIMARY KEY, name varchar(20))"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.admin.ExecContext(ctx, "INSERT INTO items VALUES (1, 'one')"); err != nil {
				t.Fatal(err)
			}

			user, password := `al'i"ce`, `pa'ss wörd\`
			host := ""
			if !pg {
				host = "%"
			}
			acct := map[string]any{"name": user, "host": host}
			preview := func(sess sess, ch map[string]any) (resp, string) {
				t.Helper()
				r := e.do("POST", base+"/preview", map[string]any{"database": "sample", "change": ch}, sess)
				var p struct {
					Fingerprint string `json:"fingerprint"`
				}
				if r.Code == http.StatusOK {
					r.json(&p)
				}
				return r, p.Fingerprint
			}
			change := func(sess sess, ch map[string]any, confirm string) resp {
				t.Helper()
				r, fp := preview(sess, ch)
				if r.Code != http.StatusOK {
					return r
				}
				return e.do("POST", base+"/apply", map[string]any{"database": "sample", "change": ch, "fingerprint": fp, "confirm": confirm}, sess)
			}
			must := func(r resp) {
				t.Helper()
				if r.Code != http.StatusOK {
					t.Fatalf("got %d %s", r.Code, r.Body.String())
				}
			}
			list := func() []driver.Account {
				t.Helper()
				var out struct {
					Accounts []driver.Account `json:"accounts"`
				}
				r := e.do("GET", base, nil, admin)
				if r.Code != http.StatusOK {
					t.Fatalf("list: %d %s", r.Code, r.Body.String())
				}
				r.json(&out)
				return out.Accounts
			}
			find := func(name, host string) *driver.Account {
				for _, a := range list() {
					if a.Name == name && a.Host == host {
						return &a
					}
				}
				return nil
			}
			grants := func(name, host string) []driver.Grant {
				t.Helper()
				var out struct {
					Grants []driver.Grant `json:"grants"`
				}
				q := url.Values{"database": {"sample"}, "name": {name}, "host": {host}}
				r := e.do("GET", base+"/grants?"+q.Encode(), nil, admin)
				if r.Code != http.StatusOK {
					t.Fatalf("grants: %d %s", r.Code, r.Body.String())
				}
				r.json(&out)
				return out.Grants
			}
			table := map[string]any{"kind": "table", "database": "sample", "name": "items"}
			readItems := "SELECT * FROM sample.items"
			if pg {
				table = map[string]any{"kind": "table", "schema": "public", "name": "items"}
				readItems = "SELECT * FROM items"
			}

			// Create a user with an awkward name and password; only a hash
			// travels, and signing in with the password works.
			create := map[string]any{"account": acct, "create": map[string]any{"password": password, "attributes": []string{}}}
			if pg {
				create["create"].(map[string]any)["attributes"] = []string{"inherit"}
			}
			r, _ := preview(admin, create)
			must(r)
			if strings.Contains(r.Body.String(), "SCRAM") || strings.Contains(r.Body.String(), "*") && !strings.Contains(r.Body.String(), "********") {
				t.Fatalf("preview shows the hash: %s", r.Body.String())
			}
			must(change(admin, create, ""))
			if err := s.signIn(t, user, password, "SELECT 1"); err != nil {
				t.Fatalf("new user cannot sign in: %v", err)
			}
			if err := s.signIn(t, user, password+"x", "SELECT 1"); err == nil {
				t.Fatal("a wrong password signs in")
			}
			logged := auditStatements(t, e)
			joined := strings.Join(logged, "\n")
			if !strings.Contains(joined, "'********'") || strings.Contains(joined, "SCRAM") || strings.Contains(joined, "wörd") ||
				strings.Contains(joined, accounts.NativeHash(password)) {
				t.Fatalf("audit log: %s", joined)
			}
			if find(user, host) == nil {
				t.Fatal("new user is not listed")
			}

			// Without a privilege the user cannot read the table; with it, it can.
			if err := s.signIn(t, user, password, readItems); err == nil {
				t.Fatal("reads before the grant")
			}
			must(change(admin, map[string]any{"account": acct, "actions": []any{
				map[string]any{"kind": "grant", "privileges": []string{"SELECT", "INSERT"}, "object": table, "grant_option": true}}}, ""))
			if err := s.signIn(t, user, password, readItems); err != nil {
				t.Fatalf("cannot read after the grant: %v", err)
			}
			var gotSelect bool
			for _, g := range grants(user, host) {
				if g.Privilege == "SELECT" && g.Object.Name == "items" && g.GrantOption {
					gotSelect = true
				}
			}
			if !gotSelect {
				t.Fatalf("grants: %+v", grants(user, host))
			}
			must(change(admin, map[string]any{"account": acct, "actions": []any{
				map[string]any{"kind": "revoke", "privileges": []string{"SELECT", "INSERT"}, "object": table}}}, ""))
			if err := s.signIn(t, user, password, readItems); err == nil {
				t.Fatal("reads after the revoke")
			}

			// A role passes its privileges on to its members.
			roleAcct := map[string]any{"name": "readers", "host": ""}
			must(change(admin, map[string]any{"account": roleAcct, "create": map[string]any{"role": true}, "actions": []any{
				map[string]any{"kind": "grant", "privileges": []string{"SELECT"}, "object": table}}}, ""))
			acts := []any{map[string]any{"kind": "grant_role", "role": "readers"}}
			if !pg {
				acts = append(acts, map[string]any{"kind": "set_default_role", "role": "readers"})
			}
			must(change(admin, map[string]any{"account": acct, "actions": acts}, ""))
			a := find(user, host)
			if a == nil || len(a.MemberOf) != 1 || a.MemberOf[0].Role != "readers" || (!pg && a.DefaultRole != "readers") {
				t.Fatalf("membership: %+v", a)
			}
			if err := s.signIn(t, user, password, readItems); err != nil {
				t.Fatalf("cannot read through the role: %v", err)
			}

			// Powerful rights need the account name.
			powerful := map[string]any{"account": acct, "actions": []any{
				map[string]any{"kind": "set_attributes", "attributes": map[string]bool{"superuser": true}}}}
			if !pg {
				powerful = map[string]any{"account": acct, "actions": []any{
					map[string]any{"kind": "grant", "privileges": []string{"FILE"}, "object": map[string]any{"kind": "global"}}}}
			}
			if r := change(admin, powerful, ""); r.code() != "confirm_account" {
				t.Fatalf("powerful without confirmation: %d %s", r.Code, r.Body.String())
			}
			if r := change(admin, powerful, "someone"); r.code() != "confirm_account" {
				t.Fatalf("powerful with the wrong name: %d %s", r.Code, r.Body.String())
			}
			must(change(admin, powerful, user))

			// Attributes: a connection limit; on MariaDB a lock stops sign-in.
			attrs := map[string]any{"kind": "set_attributes", "connection_limit": 3}
			if !pg {
				attrs["attributes"] = map[string]bool{"locked": true}
			}
			must(change(admin, map[string]any{"account": acct, "actions": []any{attrs}}, ""))
			if a := find(user, host); a == nil || a.ConnectionLimit != 3 || (!pg && !a.Has(driver.AttrLocked)) {
				t.Fatalf("attributes: %+v", a)
			}
			if !pg {
				if err := s.signIn(t, user, password, "SELECT 1"); err == nil {
					t.Fatal("a locked account signs in")
				}
				must(change(admin, map[string]any{"account": acct, "actions": []any{
					map[string]any{"kind": "set_attributes", "attributes": map[string]bool{"locked": false}}}}, ""))
			}

			// A new password replaces the old one.
			must(change(admin, map[string]any{"account": acct, "actions": []any{
				map[string]any{"kind": "set_password", "password": "neu"}}}, ""))
			if err := s.signIn(t, user, "neu", "SELECT 1"); err != nil {
				t.Fatalf("new password: %v", err)
			}
			if err := s.signIn(t, user, password, "SELECT 1"); err == nil {
				t.Fatal("the old password still works")
			}

			// The statements must match the preview.
			ch := map[string]any{"account": acct, "actions": []any{map[string]any{"kind": "set_attributes", "connection_limit": 4}}}
			_, fp := preview(admin, ch)
			ch["actions"] = []any{map[string]any{"kind": "set_attributes", "connection_limit": 5}}
			if r := e.do("POST", base+"/apply", map[string]any{"database": "sample", "change": ch, "fingerprint": fp}, admin); r.code() != "preview_outdated" {
				t.Fatalf("changed after preview: %d %s", r.Code, r.Body.String())
			}

			// Accounts of the server itself stay untouched.
			system := map[string]any{"name": "pg_monitor", "host": ""}
			if !pg {
				system = map[string]any{"name": "mariadb.sys", "host": "localhost"}
			}
			if r, _ := preview(admin, map[string]any{"account": system, "drop": true}); r.code() != "system_account" {
				t.Fatalf("system account: %d %s", r.Code, r.Body.String())
			}

			// Dropping on a production connection needs the account name.
			drop := map[string]any{"account": acct, "drop": true}
			if pg {
				// A superuser that owns nothing can be dropped once its privileges are gone.
				must(change(admin, map[string]any{"account": acct, "actions": []any{
					map[string]any{"kind": "revoke", "privileges": []string{"SELECT"}, "object": table}}}, ""))
			}
			if r := change(admin, drop, ""); r.code() != "confirm_account" {
				t.Fatalf("drop without confirmation: %d %s", r.Code, r.Body.String())
			}
			must(change(admin, drop, user))
			if find(user, host) != nil {
				t.Fatal("dropped user is still listed")
			}
			must(change(admin, map[string]any{"account": roleAcct, "actions": []any{
				map[string]any{"kind": "revoke", "privileges": []string{"SELECT"}, "object": table}}}, ""))
			must(change(admin, map[string]any{"account": roleAcct, "drop": true}, "readers"))
		})
	}
}

// auditStatements returns the statements the audit log recorded for account changes.
func auditStatements(t *testing.T, e *env) []string {
	t.Helper()
	rows, err := e.db.QueryContext(context.Background(), "SELECT statement FROM audit_log WHERE action LIKE 'accounts.%'")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var st string
		if err := rows.Scan(&st); err != nil {
			t.Fatal(err)
		}
		out = append(out, st)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
