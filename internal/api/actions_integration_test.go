// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestObjectActionsAgainstRealServers(t *testing.T) {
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
			schema := ""
			setup := []string{"CREATE TABLE src (id int NOT NULL)", "INSERT INTO src VALUES (1)", "CREATE SEQUENCE s START WITH 5"}
			if pg {
				schema = "public"
				setup = append(setup, "CREATE MATERIALIZED VIEW mv AS SELECT id FROM src WITH NO DATA")
			} else {
				setup = append(setup, "CREATE EVENT nightly ON SCHEDULE EVERY 1 DAY DO SELECT 1")
			}
			for _, q := range setup {
				if _, err := s.admin.ExecContext(ctx, q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}

			// act previews an action, then applies it with the preview's
			// fingerprint; next replaces the value between the two.
			act := func(sess sess, kind, name, action, value, next, confirm string) resp {
				t.Helper()
				body := map[string]any{"database": "sample", "schema": schema, "kind": kind, "name": name, "action": action, "value": value}
				r := e.do("POST", base+"/schema-objects/action/preview", body, sess)
				if r.Code != http.StatusOK {
					return r
				}
				var p struct {
					Statements  []struct{ SQL string } `json:"statements"`
					Fingerprint string                 `json:"fingerprint"`
				}
				r.json(&p)
				if len(p.Statements) != 1 {
					t.Fatalf("%s %s: %+v", kind, action, p)
				}
				body["fingerprint"], body["confirm"], body["value"] = p.Fingerprint, confirm, next
				return e.do("POST", base+"/schema-objects/action/apply", body, sess)
			}
			done := func(r resp) {
				t.Helper()
				if r.Code != http.StatusNoContent {
					t.Fatalf("got %d %s", r.Code, r.Body.String())
				}
			}
			scalar := func(q string) string {
				t.Helper()
				var v string
				if err := s.admin.QueryRowContext(ctx, q).Scan(&v); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
				return v
			}

			// Rights: the Developer role on the schema; the name on production.
			editor := e.session(e.scopedUser("eddie", authz.Editor, conn.ID, "", ""), true, false)
			if r := act(editor, "sequence", "s", "restart", "42", "42", "s"); r.Code != http.StatusForbidden {
				t.Fatalf("editor: %d %s", r.Code, r.Body.String())
			}
			if r := act(admin, "sequence", "s", "restart", "42", "42", ""); r.code() != "confirm_object" {
				t.Fatalf("without the name: %d %s", r.Code, r.Body.String())
			}
			if r := act(admin, "sequence", "s", "restart", "42", "43", "s"); r.code() != "preview_outdated" {
				t.Fatalf("other value than previewed: %d %s", r.Code, r.Body.String())
			}
			for _, bad := range []string{"", "4.2", "1; DROP TABLE src", "99999999999999999999"} {
				if r := act(admin, "sequence", "s", "restart", bad, bad, "s"); r.code() != "invalid_start" {
					t.Fatalf("value %q: %d %s", bad, r.Code, r.Body.String())
				}
			}
			if r := act(admin, "sequence", "s", "refresh", "", "", "s"); r.code() != "invalid_action" {
				t.Fatalf("refresh a sequence: %d %s", r.Code, r.Body.String())
			}
			developer := e.session(e.scopedUser("dev", authz.Developer, conn.ID, "sample", schema), true, false)
			done(act(developer, "sequence", "s", "restart", "42", "42", "s"))
			next := "SELECT NEXTVAL(s)"
			if pg {
				next = "SELECT nextval('s')::text"
			}
			if got := scalar(next); got != "42" {
				t.Fatalf("after restart: %s", got)
			}

			definition := func(kind, name string) driver.ObjectDefinition {
				t.Helper()
				q := url.Values{"database": {"sample"}, "schema": {schema}, "kind": {kind}, "name": {name}}
				var out struct {
					Definition driver.ObjectDefinition `json:"definition"`
				}
				r := e.do("GET", base+"/schema-objects/definition?"+q.Encode(), nil, admin)
				if r.Code != http.StatusOK {
					t.Fatalf("definition %s: %d %s", name, r.Code, r.Body.String())
				}
				r.json(&out)
				return out.Definition
			}
			prop := func(d driver.ObjectDefinition, key string) string {
				for _, p := range d.Properties {
					if p.Key == key {
						return p.Value
					}
				}
				return ""
			}

			if pg {
				d := definition("materialized_view", "mv")
				if prop(d, "populated") != "no" || !strings.Contains(d.Definition, "WITH NO DATA") ||
					!strings.HasPrefix(d.Definition, "CREATE MATERIALIZED VIEW public.mv AS") {
					t.Fatalf("materialized view: %+v", d)
				}
				if r := act(admin, "materialized_view", "mv", "enable", "", "", "mv"); r.code() != "invalid_action" {
					t.Fatalf("enable a view: %d %s", r.Code, r.Body.String())
				}
				done(act(admin, "materialized_view", "mv", "refresh", "", "", "mv"))
				if got := scalar("SELECT count(*)::text FROM mv"); got != "1" {
					t.Fatalf("after refresh: %s rows", got)
				}
				// CONCURRENTLY needs a unique index; the server says so.
				if _, err := s.admin.ExecContext(ctx, "INSERT INTO src VALUES (2)"); err != nil {
					t.Fatal(err)
				}
				if r := act(admin, "materialized_view", "mv", "refresh_concurrently", "", "", "mv"); r.Code == http.StatusNoContent {
					t.Fatal("refreshed concurrently without a unique index")
				}
				if _, err := s.admin.ExecContext(ctx, "CREATE UNIQUE INDEX ON mv (id)"); err != nil {
					t.Fatal(err)
				}
				if prop(definition("materialized_view", "mv"), "unique_index") != "yes" {
					t.Fatal("unique index not shown")
				}
				// Needs a unique index and data, nothing else.
				done(act(admin, "materialized_view", "mv", "refresh_concurrently", "", "", "mv"))
				if got := scalar("SELECT count(*)::text FROM mv"); got != "2" {
					t.Fatalf("after concurrent refresh: %s rows", got)
				}
				body := map[string]any{"database": "sample", "schema": schema, "kind": "materialized_view", "name": "mv"}
				r := e.do("POST", base+"/schema-objects/drop/preview", body, admin)
				var p struct {
					Statements  []struct{ SQL string } `json:"statements"`
					Fingerprint string                 `json:"fingerprint"`
				}
				r.json(&p)
				if len(p.Statements) != 1 || p.Statements[0].SQL != `DROP MATERIALIZED VIEW "public"."mv"` {
					t.Fatalf("drop: %d %s", r.Code, r.Body.String())
				}
				body["fingerprint"], body["confirm"] = p.Fingerprint, "mv"
				done(e.do("POST", base+"/schema-objects/drop/apply", body, admin))
			} else {
				status := "SELECT STATUS FROM information_schema.EVENTS WHERE EVENT_SCHEMA = 'sample' AND EVENT_NAME = 'nightly'"
				done(act(developer, "event", "nightly", "disable", "", "", "nightly"))
				if got := scalar(status); got != "DISABLED" {
					t.Fatalf("after disable: %s", got)
				}
				done(act(developer, "event", "nightly", "enable", "", "", "nightly"))
				if got := scalar(status); got != "ENABLED" {
					t.Fatalf("after enable: %s", got)
				}
				if r := act(admin, "event", "nightly", "refresh", "", "", "nightly"); r.code() != "invalid_action" {
					t.Fatalf("refresh an event: %d %s", r.Code, r.Body.String())
				}
				// ALTER EVENT without DEFINER would make app the definer of an
				// event root wrote. The definer stays; app may not set it
				// (no SET USER), so the server refuses.
				root, err := sql.Open("mysql", "root:app-pw@tcp("+s.host+":"+strconv.Itoa(s.port)+")/")
				if err != nil {
					t.Fatal(err)
				}
				defer root.Close()
				if _, err := root.ExecContext(ctx, "CREATE DEFINER = 'root'@'localhost' EVENT sample.rooted ON SCHEDULE EVERY 1 DAY DO SELECT 1"); err != nil {
					t.Fatal(err)
				}
				if r := act(developer, "event", "rooted", "disable", "", "", "rooted"); r.Code == http.StatusNoContent {
					t.Fatal("disabled an event of another definer")
				}
				who := "SELECT CONCAT(DEFINER, ' ', STATUS) FROM information_schema.EVENTS WHERE EVENT_SCHEMA = 'sample' AND EVENT_NAME = "
				if got := scalar(who + "'rooted'"); got != "root@localhost ENABLED" {
					t.Fatalf("event of root: %s", got)
				}
				if got := scalar(who + "'nightly'"); !strings.HasPrefix(got, "app@") {
					t.Fatalf("event of app: %s", got)
				}
			}
			if r := act(admin, "sequence", "nope", "restart", "1", "1", "nope"); r.Code != http.StatusNotFound {
				t.Fatalf("unknown sequence: %d %s", r.Code, r.Body.String())
			}
		})
	}
}

func TestStorageEnginesAgainstRealServers(t *testing.T) {
	for _, image := range testImages() {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, image)
			pg := s.engine == "postgres"
			e := newEnv(t)
			e.cfg.Connections.AllowedHosts = append(e.cfg.Connections.AllowedHosts, s.host)
			e.a.allow, _ = driver.NewAllowList(e.cfg.Connections.AllowedHosts)
			admin := e.session(e.user("ann", authz.Admin), true, true)
			var conn connectionView
			e.do("POST", "/connections", map[string]any{"name": "srv", "engine": s.engine, "host": s.host, "port": s.port,
				"database": "sample", "tls_mode": "disable", "username": "app", "password": "app-pw", "environment": data.EnvProduction}, admin).json(&conn)
			base := "/connections/" + conn.ID
			schema := ""
			if pg {
				schema = "public"
			}
			change := func(table string, ch map[string]any, confirm string) resp {
				t.Helper()
				body := map[string]any{"database": "sample", "schema": schema, "table": table, "change": ch}
				r := e.do("POST", base+"/ddl/preview", body, admin)
				if r.Code != http.StatusOK {
					return r
				}
				var p struct {
					Fingerprint string `json:"fingerprint"`
				}
				r.json(&p)
				body["fingerprint"], body["confirm"] = p.Fingerprint, confirm
				return e.do("POST", base+"/ddl/apply", body, admin)
			}
			structure := func(table string) (driver.Structure, []driver.StorageEngine) {
				t.Helper()
				q := url.Values{"database": {"sample"}, "schema": {schema}, "table": {table}}
				var out struct {
					Structure driver.Structure       `json:"structure"`
					Engines   []driver.StorageEngine `json:"engines"`
				}
				r := e.do("GET", base+"/structure?"+q.Encode(), nil, admin)
				if r.Code != http.StatusOK {
					t.Fatalf("structure: %d %s", r.Code, r.Body.String())
				}
				r.json(&out)
				return out.Structure, out.Engines
			}
			create := map[string]any{"create": map[string]any{"name": "t", "engine": "myisam",
				"columns": []any{map[string]any{"name": "id", "type": "integer"}}}}
			if pg {
				if r := change("", create, ""); r.code() != "invalid_engine" {
					t.Fatalf("engine on PostgreSQL: %d %s", r.Code, r.Body.String())
				}
				delete(create["create"].(map[string]any), "engine")
				if r := change("", create, ""); r.Code != http.StatusOK {
					t.Fatalf("create: %d %s", r.Code, r.Body.String())
				}
				st, engines := structure("t")
				if st.Engine != "" || len(engines) != 0 {
					t.Fatalf("PostgreSQL engines: %q %v", st.Engine, engines)
				}
				act := map[string]any{"actions": []any{map[string]any{"kind": "set_engine", "engine": "heap"}}}
				if r := change("t", act, "t"); r.code() != "invalid_engine" {
					t.Fatalf("set_engine on PostgreSQL: %d %s", r.Code, r.Body.String())
				}
				return
			}
			// The server's own spelling goes into the statement.
			if r := change("", create, ""); r.Code != http.StatusOK {
				t.Fatalf("create: %d %s", r.Code, r.Body.String())
			}
			st, engines := structure("t")
			if st.Engine != "MyISAM" {
				t.Fatalf("engine after create: %q", st.Engine)
			}
			names := map[string]bool{}
			for _, en := range engines {
				names[en.Name] = true
				if en.Name == "InnoDB" && !en.Transactions {
					t.Fatalf("InnoDB: %+v", en)
				}
			}
			if !names["InnoDB"] || !names["Aria"] {
				t.Fatalf("engines: %v", engines)
			}
			set := func(engine string) map[string]any {
				return map[string]any{"actions": []any{map[string]any{"kind": "set_engine", "engine": engine}}}
			}
			for _, bad := range []string{"nope", "", "InnoDB` COMMENT 'x"} {
				if r := change("t", set(bad), "t"); r.code() != "invalid_engine" {
					t.Fatalf("engine %q: %d %s", bad, r.Code, r.Body.String())
				}
			}
			// The rows are copied, and some engines drop them: the name on production.
			if r := change("t", set("aria"), ""); r.code() != "confirm_name" {
				t.Fatalf("without the name: %d %s", r.Code, r.Body.String())
			}
			if r := change("t", set("aria"), "t"); r.Code != http.StatusOK {
				t.Fatalf("set_engine: %d %s", r.Code, r.Body.String())
			}
			if st, _ := structure("t"); st.Engine != "Aria" {
				t.Fatalf("engine after change: %q", st.Engine)
			}
		})
	}
}
