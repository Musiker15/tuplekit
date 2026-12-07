// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Musiker15/tuplekit/internal/auth"
	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
)

// Row-level security, default privileges and the pg_hba.conf rules
// (PostgreSQL), plan item 20.
func TestPostgresSecurityAgainstRealServers(t *testing.T) {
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
			var conn connectionView
			e.do("POST", "/connections", map[string]any{"name": "srv", "engine": s.engine, "host": s.host, "port": s.port,
				"database": "sample", "tls_mode": "disable", "username": "app", "password": "app-pw", "environment": data.EnvProduction}, admin).json(&conn)
			base := "/connections/" + conn.ID
			if !pg {
				if r := e.do("GET", base+"/row-security?database=sample&table=t", nil, admin); r.code() != "not_supported" {
					t.Fatalf("row security on MariaDB: %d %s", r.Code, r.Body.String())
				}
				if r := e.do("GET", base+"/config/hba", nil, admin); r.code() != "not_supported" {
					t.Fatalf("pg_hba on MariaDB: %d %s", r.Code, r.Body.String())
				}
				return
			}
			for _, q := range []string{
				"CREATE SCHEMA other",
				"CREATE TABLE notes (id int PRIMARY KEY, owner text, body text)",
				"INSERT INTO notes VALUES (1, 'app', 'a'), (2, 'reader', 'b')",
				"CREATE POLICY own ON notes FOR SELECT TO PUBLIC USING (owner = current_user)",
				"CREATE POLICY ins ON notes AS RESTRICTIVE FOR INSERT TO app WITH CHECK (owner <> '')",
				"CREATE VIEW v AS SELECT 1 AS x",
				"CREATE ROLE reader",
				"CREATE ROLE plain LOGIN PASSWORD 'plain-pw'",
				"GRANT CONNECT ON DATABASE sample TO plain",
			} {
				if _, err := s.admin.ExecContext(ctx, q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			// With a fresh confirmation, so only the role decides.
			viewer := e.session(e.scopedUser("vic", authz.Viewer, conn.ID, "sample", ""), true, true)
			dev := e.user("dora")
			if err := e.st.ReplaceAssignments(ctx, dev.ID, "local", []authz.Assignment{
				{ID: auth.NewID(), Role: authz.Developer, ConnectionID: conn.ID, Database: "sample", Schema: "public"},
			}); err != nil {
				t.Fatal(err)
			}
			devFresh := e.session(dev, true, true)
			devStale := e.session(dev, true, false)
			otherDev := e.session(e.scopedUser("otto", authz.Developer, conn.ID, "sample", "other"), true, true)

			// Reading: a role in the schema sees status and policies.
			var rs struct {
				Enabled  bool            `json:"enabled"`
				Forced   bool            `json:"forced"`
				Policies []driver.Policy `json:"policies"`
				Writable bool            `json:"writable"`
			}
			state := func() {
				t.Helper()
				r := e.do("GET", base+"/row-security?database=sample&schema=public&table=notes", nil, viewer)
				if r.Code != http.StatusOK {
					t.Fatalf("row security: %d %s", r.Code, r.Body.String())
				}
				rs.Policies = nil
				r.json(&rs)
			}
			state()
			if rs.Enabled || rs.Forced || rs.Writable || len(rs.Policies) != 2 {
				t.Fatalf("row security: %+v", rs)
			}
			own, ins := rs.Policies[1], rs.Policies[0]
			if own.Name != "own" || own.Command != "SELECT" || !own.Permissive || len(own.Roles) != 1 || own.Roles[0] != "public" ||
				!strings.Contains(strings.ToLower(own.Using), "current_user") || own.WithCheck != "" {
				t.Errorf("policy own: %+v", own)
			}
			if ins.Name != "ins" || ins.Command != "INSERT" || ins.Permissive || len(ins.Roles) != 1 || ins.Roles[0] != "app" ||
				ins.Using != "" || ins.WithCheck == "" {
				t.Errorf("policy ins: %+v", ins)
			}
			if r := e.do("GET", base+"/row-security?database=sample&schema=public&table=notes", nil, otherDev); r.Code != http.StatusNotFound {
				t.Errorf("a schema the user has no role on: %d %s", r.Code, r.Body.String())
			}
			if r := e.do("GET", base+"/row-security?database=sample&schema=public&table=v", nil, viewer); r.Code != http.StatusNotFound {
				t.Errorf("a view has no row security: %d %s", r.Code, r.Body.String())
			}

			// Changing needs the Developer role on the schema, the table's
			// name on a production connection and a fresh confirmation.
			change := func(sess sess, action, policy, confirm string) (resp, map[string]any) {
				t.Helper()
				body := map[string]any{"database": "sample", "schema": "public", "table": "notes", "action": action, "policy": policy}
				r := e.do("POST", base+"/row-security/preview", body, sess)
				if r.Code != http.StatusOK {
					return r, nil
				}
				var p map[string]any
				r.json(&p)
				body["fingerprint"], body["confirm"] = p["fingerprint"], confirm
				return e.do("POST", base+"/row-security/apply", body, sess), p
			}
			if r, _ := change(viewer, "enable", "", "notes"); r.code() != "forbidden" {
				t.Fatalf("viewer: %d %s", r.Code, r.Body.String())
			}
			if r, _ := change(otherDev, "enable", "", "notes"); r.Code != http.StatusNotFound {
				t.Fatalf("developer of another schema: %d %s", r.Code, r.Body.String())
			}
			if r, _ := change(devStale, "enable", "", "notes"); r.code() != "reauth_required" {
				t.Fatalf("without a fresh confirmation: %d %s", r.Code, r.Body.String())
			}
			if r, _ := change(devFresh, "enable", "", "wrong"); r.code() != "confirm_object" {
				t.Fatalf("wrong confirmation: %d %s", r.Code, r.Body.String())
			}
			relrow := func() (enabled, forced bool) {
				t.Helper()
				if err := s.admin.QueryRowContext(ctx, "SELECT relrowsecurity, relforcerowsecurity FROM pg_class WHERE oid = 'public.notes'::regclass").
					Scan(&enabled, &forced); err != nil {
					t.Fatal(err)
				}
				return
			}
			if en, _ := relrow(); en {
				t.Fatal("a refused change ran")
			}
			r, p := change(devFresh, "enable", "", "notes")
			if r.Code != http.StatusNoContent || p["destructive"] != false || p["confirm_required"] != true {
				t.Fatalf("enable: %d %s %v", r.Code, r.Body.String(), p)
			}
			if en, fo := relrow(); !en || fo {
				t.Fatalf("after enable: %v %v", en, fo)
			}
			if r, _ := change(devFresh, "force", "", "notes"); r.Code != http.StatusNoContent {
				t.Fatalf("force: %d %s", r.Code, r.Body.String())
			}
			state()
			if !rs.Enabled || !rs.Forced {
				t.Fatalf("after force: %+v", rs)
			}
			// A name that is not a policy of the table is refused, also one
			// that looks like SQL.
			for _, name := range []string{"nope", `own"; DROP TABLE notes; --`} {
				if r, _ := change(devFresh, "drop_policy", name, "notes"); r.code() != "unknown_policy" {
					t.Fatalf("drop %q: %d %s", name, r.Code, r.Body.String())
				}
			}
			r, p = change(devFresh, "drop_policy", "own", "notes")
			if r.Code != http.StatusNoContent || p["destructive"] != true {
				t.Fatalf("drop policy: %d %s %v", r.Code, r.Body.String(), p)
			}
			r, p = change(devFresh, "disable", "", "notes")
			if r.Code != http.StatusNoContent || p["destructive"] != true {
				t.Fatalf("disable: %d %s %v", r.Code, r.Body.String(), p)
			}
			state()
			if rs.Enabled || len(rs.Policies) != 1 || rs.Policies[0].Name != "ins" {
				t.Fatalf("after drop and disable: %+v", rs)
			}
			if r := e.do("GET", base+"/row-security?database=sample&schema=public&table=notes", nil, devFresh); !strings.Contains(r.Body.String(), `"writable":true`) {
				t.Errorf("writable for the developer: %s", r.Body.String())
			}

			// Default privileges go through the accounts page, which needs
			// the Developer role on the whole connection.
			acct := func(sess sess, kind string, confirm bool) resp {
				t.Helper()
				ch := map[string]any{"account": map[string]any{"name": "reader"}, "actions": []any{map[string]any{
					"kind": kind, "privileges": []string{"SELECT"},
					"object": map[string]any{"kind": "default_tables", "schema": "public", "name": "app"},
				}}}
				r := e.do("POST", base+"/accounts/preview", map[string]any{"database": "sample", "change": ch}, sess)
				if r.Code != http.StatusOK {
					return r
				}
				var pv struct {
					Fingerprint string `json:"fingerprint"`
				}
				r.json(&pv)
				return e.do("POST", base+"/accounts/apply", map[string]any{"database": "sample", "change": ch,
					"fingerprint": pv.Fingerprint}, sess)
			}
			if r := acct(devFresh, "grant", false); r.Code != http.StatusForbidden {
				t.Fatalf("default privileges by a schema developer: %d %s", r.Code, r.Body.String())
			}
			if r := acct(admin, "grant", false); r.Code != http.StatusNoContent && r.Code != http.StatusOK {
				t.Fatalf("grant default privileges: %d %s", r.Code, r.Body.String())
			}
			if _, err := s.admin.ExecContext(ctx, "CREATE TABLE later (id int)"); err != nil {
				t.Fatal(err)
			}
			var can bool
			if err := s.admin.QueryRowContext(ctx, "SELECT has_table_privilege('reader', 'public.later', 'SELECT')").Scan(&can); err != nil || !can {
				t.Fatalf("a table created later gets the privilege: %v %v", can, err)
			}
			var grants struct {
				Grants []driver.Grant `json:"grants"`
			}
			e.do("GET", base+"/accounts/grants?database=sample&name=reader", nil, admin).json(&grants)
			found := false
			for _, g := range grants.Grants {
				if g.Object.Kind == driver.ObjDefaultTables && g.Object.Schema == "public" && g.Object.Name == "app" && g.Privilege == "SELECT" {
					found = true
				}
			}
			if !found {
				t.Fatalf("default privilege missing in the grants: %+v", grants.Grants)
			}
			if r := acct(admin, "revoke", false); r.Code != http.StatusNoContent && r.Code != http.StatusOK {
				t.Fatalf("revoke default privileges: %d %s", r.Code, r.Body.String())
			}
			var left int
			if err := s.admin.QueryRowContext(ctx, "SELECT count(*) FROM pg_default_acl d, aclexplode(d.defaclacl) x WHERE x.grantee = 'reader'::regrole").
				Scan(&left); err != nil || left != 0 {
				t.Fatalf("after revoke: %d %v", left, err)
			}

			// pg_hba.conf: readable for a superuser, reported as unavailable
			// for an account that may not read it.
			var hba struct {
				Available bool             `json:"available"`
				Rules     []driver.HBARule `json:"rules"`
			}
			if r := e.do("GET", base+"/config/hba", nil, viewer); r.Code != http.StatusForbidden {
				t.Fatalf("pg_hba with a database role only: %d %s", r.Code, r.Body.String())
			}
			e.do("GET", base+"/config/hba", nil, admin).json(&hba)
			if !hba.Available || len(hba.Rules) == 0 || hba.Rules[0].Line == 0 || hba.Rules[0].Method == "" {
				t.Fatalf("pg_hba as superuser: %+v", hba)
			}
			var plainConn connectionView
			e.do("POST", "/connections", map[string]any{"name": "plain", "engine": s.engine, "host": s.host, "port": s.port,
				"database": "sample", "tls_mode": "disable", "username": "plain", "password": "plain-pw"}, admin).json(&plainConn)
			hba.Rules = nil
			if r := e.do("GET", "/connections/"+plainConn.ID+"/config/hba", nil, admin); r.Code != http.StatusOK {
				t.Fatalf("pg_hba without access: %d %s", r.Code, r.Body.String())
			} else if r.json(&hba); hba.Available || len(hba.Rules) != 0 {
				t.Fatalf("pg_hba without access: %+v", hba)
			}
		})
	}
}
