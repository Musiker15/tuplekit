// SPDX-License-Identifier: AGPL-3.0-only

package accounts

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestScramVerifierMatchesRFC7677(t *testing.T) {
	// The example of RFC 7677; its server signature was checked against the
	// keys of this verifier.
	salt, _ := base64.StdEncoding.DecodeString("W22ZaJ0SNY7soEsUEjb6gQ==")
	got, err := scramVerifier("pencil", salt, 4096)
	if err != nil {
		t.Fatal(err)
	}
	want := "SCRAM-SHA-256$4096:W22ZaJ0SNY7soEsUEjb6gQ==$WG5d8oPm3OtcPnkdi4Uo7BkeZkBFzpcXkuLmtbsT4qY=:wfPLwcE6nTWhTAmQ7tl2KeoiWGPlZqQxSrmfPwDl2dU="
	if got != want {
		t.Fatalf("verifier\n got %s\nwant %s", got, want)
	}
	a, _ := ScramVerifier("pencil")
	b, _ := ScramVerifier("pencil")
	if a == b {
		t.Fatal("two verifiers share a salt")
	}
}

// fill stands in for the server's quoting.
func fill(t *testing.T, e driver.Engine, res Result, mask bool) []string {
	t.Helper()
	vals := make([]string, len(res.Pending))
	for i, it := range res.Pending {
		switch {
		case it.Kind == driver.QuoteIdent && e == driver.Postgres:
			vals[i] = `"` + strings.ReplaceAll(it.Value, `"`, `""`) + `"`
		case it.Kind == driver.QuoteIdent:
			vals[i] = "`" + strings.ReplaceAll(it.Value, "`", "``") + "`"
		case it.Kind == driver.QuotePassword:
			// MariaDB hashes the password itself.
			vals[i] = "'*HASH-OF-" + it.Value + "'"
		default:
			vals[i] = "'" + strings.ReplaceAll(it.Value, "'", "''") + "'"
		}
	}
	stmts, err := Fill(res, vals, mask)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(stmts))
	for i, s := range stmts {
		out[i] = s.SQL
	}
	return out
}

func intp(n int) *int { return &n }

func TestBuildPostgres(t *testing.T) {
	app := &driver.Account{AccountName: driver.AccountName{Name: "app"}, Attributes: []string{"login"}}
	admins := RoleInfo{Account: driver.Account{AccountName: driver.AccountName{Name: "admins"}, Role: true, Attributes: []string{"superuser"}}, Powerful: true}
	readers := RoleInfo{Account: driver.Account{AccountName: driver.AccountName{Name: "readers"}, Role: true}}
	roles := map[string]RoleInfo{"admins": admins, "readers": readers}
	cases := []struct {
		name     string
		target   *driver.Account
		change   Change
		want     []string
		powerful int
	}{
		{"create user", nil, Change{Account: driver.AccountName{Name: "new"}, Create: &Spec{
			Password: "secret", Attributes: []string{"inherit", "createdb"}, ConnectionLimit: intp(5), ValidUntil: "2027-01-31T23:59:59+01:00"},
			Actions: []Action{{Kind: GrantPrivs, Privileges: []string{"CONNECT"}, Object: driver.ObjectRef{Kind: "database", Database: "shop"}}}},
			[]string{`CREATE ROLE "new" WITH LOGIN NOINHERIT ...`, `GRANT CONNECT ON DATABASE "shop" TO "new"`}, 0},
		{"create superuser role", nil, Change{Account: driver.AccountName{Name: "boss"}, Create: &Spec{Role: true, Attributes: []string{"superuser", "inherit"}}},
			[]string{`CREATE ROLE "boss" WITH NOLOGIN INHERIT NOCREATEDB NOCREATEROLE SUPERUSER NOREPLICATION NOBYPASSRLS`}, 1},
		{"attributes", app, Change{Account: app.AccountName, Actions: []Action{{Kind: SetAttributes,
			Attributes: map[string]bool{"createrole": true, "login": false}, ConnectionLimit: intp(-1), ValidUntil: new(string)}}},
			[]string{`ALTER ROLE "app" WITH NOLOGIN CREATEROLE CONNECTION LIMIT -1 VALID UNTIL 'infinity'`}, 0},
		{"grant tables", app, Change{Account: app.AccountName, Actions: []Action{
			{Kind: GrantPrivs, Privileges: []string{"SELECT", "INSERT", "SELECT"}, Object: driver.ObjectRef{Kind: "table", Schema: "public", Name: `we"ird`}, GrantOption: true},
			{Kind: GrantPrivs, Privileges: []string{"USAGE"}, Object: driver.ObjectRef{Kind: "all_sequences", Schema: "public"}},
			{Kind: RevokePrivs, Privileges: []string{"UPDATE"}, Object: driver.ObjectRef{Kind: "sequence", Database: "shop", Schema: "s", Name: "seq"}, GrantOption: true},
			{Kind: RevokePrivs, Privileges: []string{"CREATE"}, Object: driver.ObjectRef{Kind: "schema", Schema: "public"}}}},
			[]string{`GRANT SELECT, INSERT ON TABLE "public"."we""ird" TO "app" WITH GRANT OPTION`,
				`GRANT USAGE ON ALL SEQUENCES IN SCHEMA "public" TO "app"`,
				`REVOKE GRANT OPTION FOR UPDATE ON SEQUENCE "s"."seq" FROM "app"`,
				`REVOKE CREATE ON SCHEMA "public" FROM "app"`}, 0},
		{"membership", app, Change{Account: app.AccountName, Actions: []Action{
			{Kind: GrantRole, Role: "admins", AdminOption: true}, {Kind: GrantRole, Role: "readers"},
			{Kind: RevokeRole, Role: "readers", AdminOption: true}}},
			[]string{`GRANT "admins" TO "app" WITH ADMIN OPTION`, `GRANT "readers" TO "app"`, `REVOKE ADMIN OPTION FOR "readers" FROM "app"`}, 1},
		{"drop", app, Change{Account: app.AccountName, Drop: true}, []string{`DROP ROLE "app"`}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := Build(Input{Engine: driver.Postgres, Database: "shop", Target: c.target, Roles: roles}, c.change)
			if err != nil {
				t.Fatal(err)
			}
			got := fill(t, driver.Postgres, res, true)
			if c.name == "create user" {
				want := `CREATE ROLE "new" WITH LOGIN INHERIT CREATEDB NOCREATEROLE NOSUPERUSER NOREPLICATION NOBYPASSRLS CONNECTION LIMIT 5 VALID UNTIL '2027-01-31 22:59:59Z' PASSWORD '********'`
				if got[0] != want {
					t.Fatalf("got  %s\nwant %s", got[0], want)
				}
				got, c.want = got[1:], c.want[1:]
			}
			if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"))
			}
			if len(res.Powerful) != c.powerful {
				t.Fatalf("powerful %v, want %d", res.Powerful, c.powerful)
			}
			if res.Destructive != (c.name == "drop") {
				t.Fatalf("destructive %v", res.Destructive)
			}
		})
	}
}

func TestPasswordIsMaskedButRuns(t *testing.T) {
	res, err := Build(Input{Engine: driver.Postgres, Database: "shop"}, Change{Account: driver.AccountName{Name: "u"}, Create: &Spec{Password: "hunter2"}})
	if err != nil {
		t.Fatal(err)
	}
	shown := fill(t, driver.Postgres, res, true)[0]
	run := fill(t, driver.Postgres, res, false)[0]
	if strings.Contains(shown, "SCRAM") || !strings.Contains(shown, Mask) {
		t.Fatalf("shown statement leaks the hash: %s", shown)
	}
	if !strings.Contains(run, "PASSWORD 'SCRAM-SHA-256$4096:") || strings.Contains(run, "hunter2") {
		t.Fatalf("statement to run: %s", run)
	}
	m, err := Build(Input{Engine: driver.MariaDB}, Change{Account: driver.AccountName{Name: "u", Host: "%"}, Create: &Spec{Password: "password"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := fill(t, driver.MariaDB, m, false)[0]; got != `CREATE USER 'u'@'%' IDENTIFIED BY PASSWORD '*HASH-OF-password'` {
		t.Fatalf("got %s", got)
	}
}

func TestBuildMariaDB(t *testing.T) {
	user := &driver.Account{AccountName: driver.AccountName{Name: "app", Host: "%"}}
	role := &driver.Account{AccountName: driver.AccountName{Name: "readers"}, Role: true}
	roles := map[string]RoleInfo{"readers": {Account: *role}, "dba": {Account: driver.Account{AccountName: driver.AccountName{Name: "dba"}, Role: true}, Powerful: true}}
	cases := []struct {
		name     string
		target   *driver.Account
		change   Change
		want     []string
		powerful int
	}{
		{"create user", nil, Change{Account: driver.AccountName{Name: "new", Host: "10.0.%"}, Create: &Spec{
			Attributes: []string{"locked", "password_expired"}, ConnectionLimit: intp(3)}},
			[]string{`CREATE USER 'new'@'10.0.%' WITH MAX_USER_CONNECTIONS 3 ACCOUNT LOCK PASSWORD EXPIRE`}, 0},
		{"create role", nil, Change{Account: driver.AccountName{Name: "r"}, Create: &Spec{Role: true}}, []string{`CREATE ROLE 'r'`}, 0},
		{"attributes", user, Change{Account: user.AccountName, Actions: []Action{{Kind: SetAttributes,
			Attributes: map[string]bool{"locked": false}, ConnectionLimit: intp(-1)}}},
			[]string{`ALTER USER 'app'@'%' WITH MAX_USER_CONNECTIONS 0 ACCOUNT UNLOCK`}, 0},
		{"grants", user, Change{Account: user.AccountName, Actions: []Action{
			{Kind: GrantPrivs, Privileges: []string{"SELECT", "SHOW DATABASES"}, Object: driver.ObjectRef{Kind: "global"}},
			{Kind: GrantPrivs, Privileges: []string{"ALL PRIVILEGES"}, Object: driver.ObjectRef{Kind: "database", Database: "shop"}, GrantOption: true},
			{Kind: GrantPrivs, Privileges: []string{"INSERT"}, Object: driver.ObjectRef{Kind: "table", Database: "mysql", Name: "user"}},
			{Kind: RevokePrivs, Object: driver.ObjectRef{Kind: "database", Database: "shop"}, GrantOption: true},
			{Kind: RevokePrivs, Privileges: []string{"DELETE"}, Object: driver.ObjectRef{Kind: "table", Database: "shop", Name: "t`x"}}}},
			[]string{"GRANT SELECT, SHOW DATABASES ON *.* TO 'app'@'%'",
				"GRANT ALL PRIVILEGES ON `shop`.* TO 'app'@'%' WITH GRANT OPTION",
				"GRANT INSERT ON `mysql`.`user` TO 'app'@'%'",
				"REVOKE GRANT OPTION ON `shop`.* FROM 'app'@'%'",
				"REVOKE DELETE ON `shop`.`t``x` FROM 'app'@'%'"}, 2},
		{"roles", user, Change{Account: user.AccountName, Actions: []Action{
			{Kind: GrantRole, Role: "dba"}, {Kind: SetDefaultRole, Role: "readers"}, {Kind: SetDefaultRole}, {Kind: RevokeRole, Role: "readers"}}},
			[]string{"GRANT 'dba' TO 'app'@'%'", "SET DEFAULT ROLE 'readers' FOR 'app'@'%'", "SET DEFAULT ROLE NONE FOR 'app'@'%'", "REVOKE 'readers' FROM 'app'@'%'"}, 1},
		{"grant to role", role, Change{Account: role.AccountName, Actions: []Action{
			{Kind: GrantPrivs, Privileges: []string{"SELECT"}, Object: driver.ObjectRef{Kind: "database", Database: "m_sql"}}}},
			[]string{"GRANT SELECT ON `m_sql`.* TO 'readers'"}, 1},
		{"drop role", role, Change{Account: role.AccountName, Drop: true}, []string{"DROP ROLE 'readers'"}, 0},
		{"drop user", user, Change{Account: user.AccountName, Drop: true}, []string{"DROP USER 'app'@'%'"}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := Build(Input{Engine: driver.MariaDB, Target: c.target, Roles: roles}, c.change)
			if err != nil {
				t.Fatal(err)
			}
			got := fill(t, driver.MariaDB, res, true)
			if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"))
			}
			if len(res.Powerful) != c.powerful {
				t.Fatalf("powerful %v, want %d", res.Powerful, c.powerful)
			}
		})
	}
}

func TestBuildRejects(t *testing.T) {
	pgApp := &driver.Account{AccountName: driver.AccountName{Name: "app"}}
	system := &driver.Account{AccountName: driver.AccountName{Name: "pg_monitor"}, System: true}
	mUser := &driver.Account{AccountName: driver.AccountName{Name: "app", Host: "%"}}
	mRole := &driver.Account{AccountName: driver.AccountName{Name: "r"}, Role: true}
	cases := []struct {
		name   string
		engine driver.Engine
		target *driver.Account
		change Change
		code   string
	}{
		{"unknown account", driver.Postgres, nil, Change{Account: driver.AccountName{Name: "x"}, Actions: []Action{{Kind: SetPassword, Password: "p"}}}, "unknown_account"},
		{"exists", driver.Postgres, pgApp, Change{Account: pgApp.AccountName, Create: &Spec{}}, "account_exists"},
		{"system", driver.Postgres, system, Change{Account: system.AccountName, Drop: true}, "system_account"},
		{"nothing", driver.Postgres, pgApp, Change{Account: pgApp.AccountName}, "invalid_value"},
		{"drop with actions", driver.Postgres, pgApp, Change{Account: pgApp.AccountName, Drop: true, Actions: []Action{{Kind: SetPassword, Password: "p"}}}, "invalid_value"},
		{"long pg name", driver.Postgres, nil, Change{Account: driver.AccountName{Name: strings.Repeat("ä", 32)}, Create: &Spec{}}, "invalid_value"},
		{"pg host", driver.Postgres, nil, Change{Account: driver.AccountName{Name: "x", Host: "%"}, Create: &Spec{}}, "invalid_value"},
		{"nul", driver.Postgres, nil, Change{Account: driver.AccountName{Name: "a\x00b"}, Create: &Spec{}}, "invalid_value"},
		{"unknown attribute", driver.Postgres, pgApp, Change{Account: pgApp.AccountName, Actions: []Action{{Kind: SetAttributes, Attributes: map[string]bool{"god": true}}}}, "invalid_attribute"},
		{"login on create", driver.Postgres, nil, Change{Account: driver.AccountName{Name: "x"}, Create: &Spec{Attributes: []string{"login"}}}, "invalid_attribute"},
		{"privilege for kind", driver.Postgres, pgApp, Change{Account: pgApp.AccountName, Actions: []Action{{Kind: GrantPrivs, Privileges: []string{"TRUNCATE"}, Object: driver.ObjectRef{Kind: "schema", Schema: "s"}}}}, "invalid_privilege"},
		{"injected privilege", driver.Postgres, pgApp, Change{Account: pgApp.AccountName, Actions: []Action{{Kind: GrantPrivs, Privileges: []string{"SELECT ON ALL TABLES IN SCHEMA x TO PUBLIC; --"}, Object: driver.ObjectRef{Kind: "table", Schema: "s", Name: "t"}}}}, "invalid_privilege"},
		{"no privilege", driver.Postgres, pgApp, Change{Account: pgApp.AccountName, Actions: []Action{{Kind: GrantPrivs, Object: driver.ObjectRef{Kind: "table", Schema: "s", Name: "t"}}}}, "invalid_privilege"},
		{"other database", driver.Postgres, pgApp, Change{Account: pgApp.AccountName, Actions: []Action{{Kind: GrantPrivs, Privileges: []string{"SELECT"}, Object: driver.ObjectRef{Kind: "table", Database: "other", Schema: "s", Name: "t"}}}}, "invalid_object"},
		{"global on pg", driver.Postgres, pgApp, Change{Account: pgApp.AccountName, Actions: []Action{{Kind: GrantPrivs, Privileges: []string{"SELECT"}, Object: driver.ObjectRef{Kind: "global"}}}}, "invalid_privilege"},
		{"unknown role", driver.Postgres, pgApp, Change{Account: pgApp.AccountName, Actions: []Action{{Kind: GrantRole, Role: "ghost"}}}, "unknown_role"},
		{"bad time", driver.Postgres, pgApp, Change{Account: pgApp.AccountName, Actions: []Action{{Kind: SetAttributes, ValidUntil: func() *string { s := "tomorrow"; return &s }()}}}, "invalid_value"},
		{"limit", driver.Postgres, pgApp, Change{Account: pgApp.AccountName, Actions: []Action{{Kind: SetAttributes, ConnectionLimit: intp(-5)}}}, "invalid_value"},
		{"empty password", driver.Postgres, pgApp, Change{Account: pgApp.AccountName, Actions: []Action{{Kind: SetPassword}}}, "invalid_value"},
		{"unknown kind", driver.Postgres, pgApp, Change{Account: pgApp.AccountName, Actions: []Action{{Kind: "sudo"}}}, "invalid_value"},
		{"maria role password", driver.MariaDB, mRole, Change{Account: mRole.AccountName, Actions: []Action{{Kind: SetPassword, Password: "p"}}}, "invalid_value"},
		{"maria role host", driver.MariaDB, nil, Change{Account: driver.AccountName{Name: "r", Host: "%"}, Create: &Spec{Role: true}}, "invalid_value"},
		{"maria user without host", driver.MariaDB, nil, Change{Account: driver.AccountName{Name: "u"}, Create: &Spec{}}, "invalid_value"},
		{"maria unexpire", driver.MariaDB, mUser, Change{Account: mUser.AccountName, Actions: []Action{{Kind: SetAttributes, Attributes: map[string]bool{"password_expired": false}}}}, "invalid_attribute"},
		{"maria grant option with privileges", driver.MariaDB, mUser, Change{Account: mUser.AccountName, Actions: []Action{{Kind: RevokePrivs, Privileges: []string{"SELECT"}, GrantOption: true, Object: driver.ObjectRef{Kind: "global"}}}}, "invalid_privilege"},
		{"maria schema", driver.MariaDB, mUser, Change{Account: mUser.AccountName, Actions: []Action{{Kind: GrantPrivs, Privileges: []string{"SELECT"}, Object: driver.ObjectRef{Kind: "schema", Schema: "s"}}}}, "invalid_privilege"},
		{"maria default role on pg", driver.Postgres, pgApp, Change{Account: pgApp.AccountName, Actions: []Action{{Kind: SetDefaultRole, Role: "x"}}}, "invalid_value"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Build(Input{Engine: c.engine, Database: "shop", Target: c.target, Roles: map[string]RoleInfo{}}, c.change)
			var e *Error
			if !errors.As(err, &e) || e.Code != c.code {
				t.Fatalf("got %v, want code %s", err, c.code)
			}
		})
	}
}

func TestPowerful(t *testing.T) {
	g := func(kind, db, priv string, opt bool) driver.Grant {
		return driver.Grant{Object: driver.ObjectRef{Kind: kind, Database: db}, Privilege: priv, GrantOption: opt}
	}
	for _, c := range []struct {
		g    driver.Grant
		want bool
	}{
		{g("global", "", "SUPER", false), true},
		{g("global", "", "SELECT", false), true},
		{g("global", "", "SHOW DATABASES", false), false},
		{g("global", "", "SHOW DATABASES", true), true},
		{g("database", "shop", "ALL PRIVILEGES", true), false},
		{g("database", "MySQL", "SELECT", false), true},
		{g("database", "%", "SELECT", false), true},
		{g("database", "my\\_ql", "SELECT", false), false},
		{g("database", "my_ql", "SELECT", false), true},
		{g("table", "mysql", "SELECT", false), true},
	} {
		if got := PowerfulGrant(driver.MariaDB, c.g); got != c.want {
			t.Errorf("%+v: got %v", c.g, got)
		}
	}
	if PowerfulGrant(driver.Postgres, g("database", "mysql", "CREATE", true)) {
		t.Error("PostgreSQL grants are never powerful")
	}
	if !PowerfulRole(driver.Postgres, driver.Account{AccountName: driver.AccountName{Name: "pg_read_server_files"}}, nil) ||
		!PowerfulRole(driver.Postgres, driver.Account{AccountName: driver.AccountName{Name: "x"}, Attributes: []string{"bypassrls"}}, nil) ||
		PowerfulRole(driver.Postgres, driver.Account{AccountName: driver.AccountName{Name: "pg_monitor"}, Attributes: []string{"inherit"}}, nil) {
		t.Error("PostgreSQL roles")
	}
	if !PowerfulRole(driver.MariaDB, driver.Account{}, []driver.Grant{g("global", "", "FILE", false)}) ||
		PowerfulRole(driver.MariaDB, driver.Account{}, []driver.Grant{g("database", "shop", "SELECT", false)}) {
		t.Error("MariaDB roles")
	}
}

func TestCatalogPrivilegesArePlainWords(t *testing.T) {
	// Privilege names go into statements as they are; the catalog is the
	// only list they are checked against.
	for _, e := range []driver.Engine{driver.Postgres, driver.MariaDB} {
		for kind, ps := range CatalogFor(e).Objects {
			for _, p := range ps {
				for _, r := range p.Name {
					if (r < 'A' || r > 'Z') && r != ' ' && r != '_' {
						t.Errorf("%s %s: %q", e, kind, p.Name)
					}
				}
			}
		}
	}
}

func TestSignInToPowerfulOrOwnAccountNeedsConfirmation(t *testing.T) {
	boss := &driver.Account{AccountName: driver.AccountName{Name: "boss"}, Role: true}
	own := &driver.Account{AccountName: driver.AccountName{Name: "app"}, Current: true}
	maria := &driver.Account{AccountName: driver.AccountName{Name: "root", Host: "localhost"}, AuthPlugins: []string{"mysql_native_password", "unix_socket"}}
	kinds := func(res Result) string {
		var out []string
		for _, p := range res.Powerful {
			out = append(out, p.Kind)
		}
		return strings.Join(out, ",")
	}
	cases := []struct {
		name     string
		engine   driver.Engine
		target   *driver.Account
		powerful bool
		action   Action
		drop     bool
		want     string
	}{
		{"password for a powerful role", driver.Postgres, boss, true, Action{Kind: SetPassword, Password: "p"}, false, "takeover"},
		{"login for a powerful role", driver.Postgres, boss, true, Action{Kind: SetAttributes, Attributes: map[string]bool{"login": true}}, false, "takeover"},
		{"login for a plain role", driver.Postgres, boss, false, Action{Kind: SetAttributes, Attributes: map[string]bool{"login": true}}, false, ""},
		{"own password", driver.Postgres, own, false, Action{Kind: SetPassword, Password: "p"}, false, "current"},
		{"own login off", driver.Postgres, own, false, Action{Kind: SetAttributes, Attributes: map[string]bool{"login": false}}, false, "current"},
		{"own account dropped", driver.Postgres, own, false, Action{}, true, "current"},
		{"unlock a powerful user", driver.MariaDB, maria, true, Action{Kind: SetAttributes, Attributes: map[string]bool{"locked": false}}, false, "takeover"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ch := Change{Account: c.target.AccountName, Drop: c.drop}
			if !c.drop {
				ch.Actions = []Action{c.action}
			}
			res, err := Build(Input{Engine: c.engine, Target: c.target, TargetPowerful: c.powerful}, ch)
			if err != nil {
				t.Fatal(err)
			}
			if got := kinds(res); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestMariaDBPasswordKeepsOtherSignInMethods(t *testing.T) {
	for plugins, want := range map[string]string{
		"unix_socket,mysql_native_password": `ALTER USER 'root'@'localhost' IDENTIFIED VIA unix_socket OR mysql_native_password USING '*HASH-OF-password'`,
		"mysql_native_password":             `ALTER USER 'root'@'localhost' IDENTIFIED VIA mysql_native_password USING '*HASH-OF-password'`,
		"unix_socket":                       `ALTER USER 'root'@'localhost' IDENTIFIED VIA unix_socket OR mysql_native_password USING '*HASH-OF-password'`,
	} {
		root := &driver.Account{AccountName: driver.AccountName{Name: "root", Host: "localhost"}, AuthPlugins: strings.Split(plugins, ",")}
		res, err := Build(Input{Engine: driver.MariaDB, Target: root}, Change{Account: root.AccountName, Actions: []Action{{Kind: SetPassword, Password: "password"}}})
		if err != nil {
			t.Fatal(err)
		}
		if got := fill(t, driver.MariaDB, res, false)[0]; got != want {
			t.Fatalf("%s: got %s", plugins, got)
		}
	}
	ed := &driver.Account{AccountName: driver.AccountName{Name: "u", Host: "%"}, AuthPlugins: []string{"ed25519"}}
	_, err := Build(Input{Engine: driver.MariaDB, Target: ed}, Change{Account: ed.AccountName, Actions: []Action{{Kind: SetPassword, Password: "p"}}})
	var e *Error
	if !errors.As(err, &e) || e.Code != "unsupported_auth" {
		t.Fatalf("ed25519: %v", err)
	}
}

func TestDefaultPrivileges(t *testing.T) {
	target := &driver.Account{AccountName: driver.AccountName{Name: "reader"}}
	roles := map[string]RoleInfo{"app": {}, "reader": {}}
	build := func(a Action) (Result, error) {
		return Build(Input{Engine: driver.Postgres, Database: "shop", Target: target, Roles: roles},
			Change{Account: target.AccountName, Actions: []Action{a}})
	}
	for _, c := range []struct {
		action Action
		want   string
	}{
		{Action{Kind: GrantPrivs, Privileges: []string{"SELECT"}, Object: driver.ObjectRef{Kind: driver.ObjDefaultTables, Schema: "public", Name: "app"}},
			`ALTER DEFAULT PRIVILEGES FOR ROLE "app" IN SCHEMA "public" GRANT SELECT ON TABLES TO "reader"`},
		{Action{Kind: GrantPrivs, Privileges: []string{"EXECUTE"}, Object: driver.ObjectRef{Kind: driver.ObjDefaultFunctions, Name: "app"}, GrantOption: true},
			`ALTER DEFAULT PRIVILEGES FOR ROLE "app" GRANT EXECUTE ON FUNCTIONS TO "reader" WITH GRANT OPTION`},
		{Action{Kind: RevokePrivs, Privileges: []string{"USAGE"}, Object: driver.ObjectRef{Kind: driver.ObjDefaultSchemas, Name: "app"}},
			`ALTER DEFAULT PRIVILEGES FOR ROLE "app" REVOKE USAGE ON SCHEMAS FROM "reader"`},
		{Action{Kind: RevokePrivs, Privileges: []string{"SELECT"}, Object: driver.ObjectRef{Kind: driver.ObjDefaultSequences, Schema: "s", Name: "app"}, GrantOption: true},
			`ALTER DEFAULT PRIVILEGES FOR ROLE "app" IN SCHEMA "s" REVOKE GRANT OPTION FOR SELECT ON SEQUENCES FROM "reader"`},
	} {
		res, err := build(c.action)
		if err != nil {
			t.Fatalf("%+v: %v", c.action, err)
		}
		if got := fill(t, driver.Postgres, res, false); len(got) != 1 || got[0] != c.want {
			t.Errorf("got %q\nwant %q", got, c.want)
		}
		if len(res.Powerful) != 0 {
			t.Errorf("default privileges are not powerful: %+v", res.Powerful)
		}
	}
	for _, bad := range []Action{
		{Kind: GrantPrivs, Privileges: []string{"SELECT"}, Object: driver.ObjectRef{Kind: driver.ObjDefaultTables, Name: "nobody"}},
		{Kind: GrantPrivs, Privileges: []string{"EXECUTE"}, Object: driver.ObjectRef{Kind: driver.ObjDefaultTables, Name: "app"}},
		{Kind: GrantPrivs, Privileges: []string{"USAGE"}, Object: driver.ObjectRef{Kind: driver.ObjDefaultSchemas, Schema: "public", Name: "app"}},
		{Kind: GrantPrivs, Privileges: []string{"SELECT"}, Object: driver.ObjectRef{Kind: driver.ObjDefaultTables, Database: "other", Name: "app"}},
	} {
		if _, err := build(bad); err == nil {
			t.Errorf("%+v must be refused", bad)
		}
	}
	if _, err := Build(Input{Engine: driver.MariaDB, Target: &driver.Account{AccountName: driver.AccountName{Name: "u", Host: "%"}}},
		Change{Account: driver.AccountName{Name: "u", Host: "%"}, Actions: []Action{{Kind: GrantPrivs, Privileges: []string{"SELECT"},
			Object: driver.ObjectRef{Kind: driver.ObjDefaultTables, Name: "app"}}}}); err == nil {
		t.Error("MariaDB has no default privileges")
	}
}
