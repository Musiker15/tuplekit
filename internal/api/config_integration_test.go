// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestConfigAgainstRealServers(t *testing.T) {
	for _, image := range testImages() {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, image)
			pg := s.engine == "postgres"
			e := newEnv(t)
			e.cfg.Connections.AllowedHosts = append(e.cfg.Connections.AllowedHosts, s.host)
			e.a.allow, _ = driver.NewAllowList(e.cfg.Connections.AllowedHosts)
			admin := e.session(e.user("ann", authz.Admin), true, true)
			// SET GLOBAL needs root on MariaDB; the PostgreSQL user is a superuser.
			login := "app"
			if !pg {
				login = "root"
			}
			var conn connectionView
			e.do("POST", "/connections", map[string]any{"name": "srv", "engine": s.engine, "host": s.host, "port": s.port,
				"database": "sample", "tls_mode": "disable", "username": login, "password": "app-pw", "environment": data.EnvProduction}, admin).json(&conn)
			base := "/connections/" + conn.ID + "/config"
			viewer := e.session(e.scopedUser("vic", authz.Viewer, conn.ID, "", ""), true, false)
			dbDev := e.session(e.scopedUser("dora", authz.Developer, conn.ID, "sample", ""), true, false)
			unconfirmed := e.session(e.scopedUser("dev", authz.Developer, conn.ID, "", ""), true, false)

			type list struct {
				Writable bool                   `json:"writable"`
				Persists bool                   `json:"persists"`
				Settings []driver.ConfigSetting `json:"settings"`
			}
			get := func(sess sess) list {
				t.Helper()
				var l list
				r := e.do("GET", base, nil, sess)
				if r.Code != http.StatusOK {
					t.Fatalf("list: %d %s", r.Code, r.Body.String())
				}
				r.json(&l)
				return l
			}
			find := func(l list, name string) driver.ConfigSetting {
				t.Helper()
				for _, x := range l.Settings {
					if x.Name == name {
						return x
					}
				}
				t.Fatalf("%s is not listed", name)
				return driver.ConfigSetting{}
			}
			expect := func(r resp, status int, code string) {
				t.Helper()
				if r.Code != status || r.code() != code {
					t.Fatalf("got %d %s, want %d %s", r.Code, r.Body.String(), status, code)
				}
			}
			change := func(sess sess, body map[string]any) (resp, []string) {
				t.Helper()
				r := e.do("POST", base+"/preview", body, sess)
				if r.Code != http.StatusOK {
					return r, nil
				}
				var p struct {
					Statements []struct {
						SQL string `json:"sql"`
					} `json:"statements"`
					Fingerprint     string `json:"fingerprint"`
					ConfirmRequired bool   `json:"confirm_required"`
				}
				r.json(&p)
				if !p.ConfirmRequired {
					t.Fatalf("a production connection asks for the name: %+v", p)
				}
				sqls := []string{}
				for _, st := range p.Statements {
					sqls = append(sqls, st.SQL)
				}
				body["fingerprint"], body["confirm"] = p.Fingerprint, body["name"]
				return e.do("POST", base+"/apply", body, sess), sqls
			}

			// Reading needs a role on the whole connection.
			if l := get(viewer); l.Writable || l.Persists != pg || len(l.Settings) < 100 {
				t.Fatalf("viewer: writable=%v persists=%v %d settings", l.Writable, l.Persists, len(l.Settings))
			}
			expect(e.do("GET", base, nil, dbDev), http.StatusForbidden, "forbidden")

			name, value, readOnly, restart := "work_mem", "8MB", "server_version", "shared_buffers"
			if !pg {
				name, value, readOnly, restart = "max_connections", "321", "version", ""
			}
			l := get(admin)
			if !l.Writable {
				t.Fatal("admin may change settings")
			}
			if s := find(l, name); s.Applies != driver.AppliesNow && s.Applies != driver.AppliesNewSessions || s.Type != "integer" || s.Description == "" {
				t.Fatalf("%s: %+v", name, s)
			}
			if s := find(l, readOnly); s.Applies != driver.AppliesNever {
				t.Fatalf("%s: %+v", readOnly, s)
			}
			if restart != "" {
				if s := find(l, restart); s.Applies != driver.AppliesRestart {
					t.Fatalf("%s: %+v", restart, s)
				}
			}

			// Refusals.
			r, _ := change(viewer, map[string]any{"name": name, "value": value})
			expect(r, http.StatusForbidden, "forbidden")
			r, _ = change(dbDev, map[string]any{"name": name, "value": value})
			expect(r, http.StatusForbidden, "forbidden")
			r, _ = change(admin, map[string]any{"name": readOnly, "value": "1"})
			expect(r, http.StatusUnprocessableEntity, "setting_read_only")
			r, _ = change(admin, map[string]any{"name": "no_such_setting", "value": "1"})
			expect(r, http.StatusUnprocessableEntity, "unknown_setting")
			if pg {
				r, _ = change(admin, map[string]any{"name": "jit", "value": "maybe"})
			} else {
				r, _ = change(admin, map[string]any{"name": name, "value": "1; SET GLOBAL general_log = ON"})
			}
			expect(r, http.StatusUnprocessableEntity, "invalid_value")
			// On a production connection the setting's name is typed.
			{
				body := map[string]any{"name": name, "value": value}
				var p struct {
					Fingerprint string `json:"fingerprint"`
				}
				e.do("POST", base+"/preview", body, admin).json(&p)
				body["fingerprint"], body["confirm"] = p.Fingerprint, "wrong"
				expect(e.do("POST", base+"/apply", body, admin), http.StatusUnprocessableEntity, "confirm_object")
			}
			// Applying needs a fresh passkey or TOTP confirmation.
			r, _ = change(unconfirmed, map[string]any{"name": name, "value": value})
			expect(r, http.StatusForbidden, "reauth_required")

			// Change and reset.
			r, sqls := change(admin, map[string]any{"name": name, "value": value})
			if r.Code != http.StatusNoContent {
				t.Fatalf("change: %d %s", r.Code, r.Body.String())
			}
			want := `ALTER SYSTEM SET "work_mem" = '8MB'`
			if !pg {
				want = "SET GLOBAL `max_connections` = 321"
			}
			if sqls[0] != want {
				t.Fatalf("statements: %q", sqls)
			}
			wantValue := "8192"
			if !pg {
				wantValue = "321"
			}
			if s := find(get(admin), name); s.Value != wantValue || !s.Changed {
				t.Fatalf("after the change: %+v", s)
			}
			if r, _ = change(admin, map[string]any{"name": name, "reset": true}); r.Code != http.StatusNoContent {
				t.Fatalf("reset: %d %s", r.Code, r.Body.String())
			}
			if s := find(get(admin), name); s.Value == wantValue || s.Changed {
				t.Fatalf("after the reset: %+v", s)
			}

			if !pg {
				// wsrep_sst_auth holds a user and password; the audit log
				// never keeps it.
				if r, _ = change(admin, map[string]any{"name": "wsrep_sst_auth", "value": "sst:Geheim-77"}); r.Code != http.StatusNoContent {
					t.Fatalf("wsrep_sst_auth: %d %s", r.Code, r.Body.String())
				}
				if s := find(get(viewer), "wsrep_sst_auth"); s.Value != "********" || !s.Sensitive {
					t.Fatalf("wsrep_sst_auth listed: %+v", s)
				}
				if logged := strings.Join(auditStatementsOf(t, e, "config."), " | "); strings.Contains(logged, "Geheim-77") || !strings.Contains(logged, "wsrep_sst_auth") {
					t.Fatalf("audit log: %s", logged)
				}
			}
			if pg {
				// An account that may run ALTER SYSTEM for one setting but
				// not pg_reload_conf(): the value is saved, the answer says
				// it was not loaded.
				for _, q := range []string{
					"CREATE ROLE cfg LOGIN PASSWORD 'cfg-pw'",
					"GRANT ALTER SYSTEM ON PARAMETER work_mem TO cfg",
				} {
					if _, err := s.admin.ExecContext(context.Background(), q); err != nil {
						t.Fatalf("%s: %v", q, err)
					}
				}
				var limited connectionView
				e.do("POST", "/connections", map[string]any{"name": "limited", "engine": s.engine, "host": s.host, "port": s.port,
					"database": "sample", "tls_mode": "disable", "username": "cfg", "password": "cfg-pw"}, admin).json(&limited)
				lbase := "/connections/" + limited.ID + "/config"
				body := map[string]any{"name": "work_mem", "value": "16MB"}
				var p struct {
					Fingerprint string `json:"fingerprint"`
				}
				e.do("POST", lbase+"/preview", body, admin).json(&p)
				body["fingerprint"] = p.Fingerprint
				expect(e.do("POST", lbase+"/apply", body, admin), http.StatusBadGateway, "config_not_reloaded")
				if _, err := s.admin.ExecContext(context.Background(), "ALTER SYSTEM RESET work_mem"); err != nil {
					t.Fatal(err)
				}
				// A setting that can hold a password is masked when listed
				// and in the audit log.
				secret := "host=x user=r password=Geheim-77"
				if r, _ = change(admin, map[string]any{"name": "primary_conninfo", "value": secret}); r.Code != http.StatusNoContent {
					t.Fatalf("primary_conninfo: %d %s", r.Code, r.Body.String())
				}
				if s := find(get(viewer), "primary_conninfo"); s.Value != "********" || !s.Sensitive {
					t.Fatalf("primary_conninfo listed: %+v", s)
				}
				if logged := strings.Join(auditStatementsOf(t, e, "config."), "\n"); strings.Contains(logged, "Geheim-77") || !strings.Contains(logged, "primary_conninfo") {
					t.Fatalf("audit log: %s", logged)
				}
				if r, _ = change(admin, map[string]any{"name": "primary_conninfo", "reset": true}); r.Code != http.StatusNoContent {
					t.Fatalf("reset primary_conninfo: %d %s", r.Code, r.Body.String())
				}
				// A list setting is written as several literals.
				if r, sqls = change(admin, map[string]any{"name": "search_path", "value": `"$user", "My Schema", public`}); r.Code != http.StatusNoContent ||
					sqls[0] != `ALTER SYSTEM SET "search_path" = '$user', 'My Schema', 'public'` {
					t.Fatalf("search_path: %d %s %q", r.Code, r.Body.String(), sqls)
				}
				if s := find(get(admin), "search_path"); s.Value != `"$user", "My Schema", public` {
					t.Fatalf("search_path after the change: %+v", s)
				}
				if r, _ = change(admin, map[string]any{"name": "search_path", "reset": true}); r.Code != http.StatusNoContent {
					t.Fatalf("reset search_path: %d %s", r.Code, r.Body.String())
				}
			}
		})
	}
}
