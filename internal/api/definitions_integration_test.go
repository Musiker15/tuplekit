// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestDefinitionEditorAgainstRealServers(t *testing.T) {
	for _, image := range testImages() {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, image)
			ctx := context.Background()
			pg := s.engine == "postgres"
			// Nothing depends on b, so dropping it would succeed.
			setup := []string{"CREATE TABLE a (id int)", "CREATE TABLE b (id int)",
				"CREATE VIEW v_other AS SELECT 1 AS one", "CREATE SEQUENCE s1"}
			if pg {
				setup = append(setup, "CREATE SCHEMA other",
					"CREATE FUNCTION trg() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RETURN NEW; END'")
			}
			for _, q := range setup {
				if _, err := s.admin.ExecContext(ctx, q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			e := newEnv(t)
			e.cfg.Connections.AllowedHosts = append(e.cfg.Connections.AllowedHosts, s.host)
			e.a.allow, _ = driver.NewAllowList(e.cfg.Connections.AllowedHosts)
			admin := e.session(e.user("ann", authz.Admin), true, true)
			var conn connectionView
			e.do("POST", "/connections", map[string]any{"name": "srv", "engine": s.engine, "host": s.host, "port": s.port,
				"database": "sample", "tls_mode": "disable", "username": "app", "password": "app-pw", "environment": data.EnvProduction}, admin).json(&conn)
			base := "/connections/" + conn.ID + "/schema-objects"
			schema := ""
			if pg {
				schema = "public"
			}

			type ref struct{ name, signature string }
			write := func(sess sess, schema, kind, sql string, replaces *ref, confirm string) resp {
				t.Helper()
				body := map[string]any{"database": "sample", "schema": schema, "kind": kind, "sql": sql}
				if replaces != nil {
					body["replaces"] = map[string]any{"name": replaces.name, "signature": replaces.signature}
				}
				r := e.do("POST", base+"/write/preview", body, sess)
				if r.Code != http.StatusOK {
					return r
				}
				var p struct {
					Statements []struct {
						SQL string `json:"sql"`
					} `json:"statements"`
					Fingerprint     string `json:"fingerprint"`
					ConfirmRequired bool   `json:"confirm_required"`
				}
				r.json(&p)
				if len(p.Statements) != 1 || p.ConfirmRequired != (replaces != nil) {
					t.Fatalf("preview of %q: %+v", sql, p)
				}
				body["fingerprint"], body["confirm"] = p.Fingerprint, confirm
				return e.do("POST", base+"/write/apply", body, sess)
			}
			mustWrite := func(sess sess, schema, kind, sql string, replaces *ref, confirm string) {
				t.Helper()
				if r := write(sess, schema, kind, sql, replaces, confirm); r.Code != http.StatusNoContent {
					t.Fatalf("%s: %d %s", sql, r.Code, r.Body.String())
				}
			}
			type shown struct {
				Definition driver.ObjectDefinition `json:"definition"`
				Writable   bool                    `json:"writable"`
				Editable   bool                    `json:"editable"`
			}
			show := func(sess sess, schema, kind, name, sig string) (shown, int) {
				t.Helper()
				q := url.Values{"database": {"sample"}, "schema": {schema}, "kind": {kind}, "name": {name}, "signature": {sig}}
				r := e.do("GET", base+"/definition?"+q.Encode(), nil, sess)
				var out shown
				if r.Code == http.StatusOK {
					r.json(&out)
				}
				return out, r.Code
			}
			// The editor adds OR REPLACE to the server's text, as the interface does.
			replace := func(def string) string {
				if strings.Contains(strings.ToUpper(def[:min(len(def), 40)]), "OR REPLACE") {
					return def
				}
				return strings.Replace(def, "CREATE ", "CREATE OR REPLACE ", 1)
			}

			fn := "CREATE FUNCTION f1(x int) RETURNS int LANGUAGE sql AS 'SELECT x + 1';"
			fnSig := "x integer"
			proc := "CREATE PROCEDURE p1() BEGIN ATOMIC SELECT 1; SELECT 2; END"
			trigger := "CREATE TRIGGER t1 BEFORE INSERT ON a FOR EACH ROW EXECUTE FUNCTION trg()"
			if !pg {
				fn = "CREATE FUNCTION f1(x INT) RETURNS INT DETERMINISTIC RETURN x + 1;\n"
				fnSig = ""
				// A compound statement: its semicolons belong to the one statement.
				proc = "CREATE PROCEDURE p1() BEGIN SELECT 1; SELECT 2; END;"
				trigger = "CREATE TRIGGER t1 BEFORE INSERT ON a FOR EACH ROW SET NEW.id = NEW.id"
			}

			// Rights: the Developer role on the whole database. A role on one
			// schema is not enough, because the statement can name any schema.
			dev := e.session(e.scopedUser("dev", authz.Developer, conn.ID, "sample", ""), true, false)
			editor := e.session(e.scopedUser("eddie", authz.Editor, conn.ID, "sample", ""), true, false)
			if r := write(editor, schema, "function", fn, nil, ""); r.Code != http.StatusForbidden {
				t.Fatalf("editor writes: %d %s", r.Code, r.Body.String())
			}
			if pg {
				schemaDev := e.session(e.scopedUser("sid", authz.Developer, conn.ID, "sample", "public"), true, false)
				if r := write(schemaDev, schema, "function", fn, nil, ""); r.Code != http.StatusForbidden {
					t.Fatalf("developer of one schema writes: %d %s", r.Code, r.Body.String())
				}
			}

			// New objects; names without a schema land in the chosen one.
			mustWrite(dev, schema, "function", fn, nil, "")
			mustWrite(dev, schema, "procedure", proc, nil, "")
			mustWrite(dev, schema, "trigger", trigger, nil, "")
			mustWrite(dev, schema, "view", "CREATE VIEW v1 AS SELECT id FROM a", nil, "")
			if pg {
				mustWrite(dev, "other", "function", fn, nil, "")
				if _, code := show(admin, "other", "function", "f1", fnSig); code != http.StatusOK {
					t.Fatalf("function in schema other: %d", code)
				}
				if r := write(dev, schema, "event", "CREATE EVENT e1 ON SCHEDULE EVERY 1 DAY DO SELECT 1", nil, ""); r.Code != http.StatusUnprocessableEntity {
					t.Fatalf("event on PostgreSQL: %d", r.Code)
				}
			} else {
				mustWrite(dev, schema, "event", "CREATE EVENT e1 ON SCHEDULE EVERY 1 DAY DO SELECT 1", nil, "")
			}
			got, code := show(dev, schema, "function", "f1", fnSig)
			if code != http.StatusOK || !got.Editable || !strings.Contains(got.Definition.Definition, "x + 1") {
				t.Fatalf("new function: %d %+v", code, got)
			}

			// What the editor refuses before anything runs.
			if r := write(dev, schema, "function", strings.Replace(fn, "CREATE", "CREATE OR REPLACE", 1), nil, ""); r.code() != "definition_replaces" {
				t.Fatalf("OR REPLACE for a new object: %d %s", r.Code, r.Body.String())
			}
			if r := write(dev, schema, "function", "CREATE VIEW v2 AS SELECT 1", nil, ""); r.code() != "definition_kind" {
				t.Fatalf("view as function: %d %s", r.Code, r.Body.String())
			}
			if r := write(dev, schema, "function", "DROP TABLE a", nil, ""); r.code() != "definition_kind" {
				t.Fatalf("no CREATE: %d %s", r.Code, r.Body.String())
			}
			if r := write(dev, schema, "function", fn, &ref{"nope", ""}, "nope"); r.Code != http.StatusNotFound {
				t.Fatalf("replacing a missing object: %d %s", r.Code, r.Body.String())
			}

			// The server runs one statement only: a second one fails and
			// nothing of it runs.
			two := "CREATE FUNCTION f2() RETURNS int LANGUAGE sql AS 'SELECT 1'; DROP TABLE b"
			if !pg {
				two = "CREATE FUNCTION f2() RETURNS INT DETERMINISTIC RETURN 1; DROP TABLE b"
			}
			if r := write(dev, schema, "function", two, nil, ""); r.Code == http.StatusNoContent {
				t.Fatalf("two statements ran")
			}
			if _, err := s.admin.ExecContext(ctx, "SELECT id FROM b"); err != nil {
				t.Fatalf("table b after two statements: %v", err)
			}
			if _, code := show(admin, schema, "function", "f2", ""); code != http.StatusNotFound {
				t.Fatalf("f2 after two statements: %d", code)
			}

			// Changing: the name is typed on production, exactly the
			// previewed statement runs.
			changed := strings.Replace(replace(got.Definition.Definition), "x + 1", "x + 2", 1)
			if r := write(dev, schema, "function", changed, &ref{"f1", fnSig}, ""); r.code() != "confirm_object" {
				t.Fatalf("change without the name: %d %s", r.Code, r.Body.String())
			}
			body := map[string]any{"database": "sample", "schema": schema, "kind": "function", "sql": changed,
				"replaces": map[string]any{"name": "f1", "signature": fnSig}}
			var p struct {
				Fingerprint string `json:"fingerprint"`
			}
			e.do("POST", base+"/write/preview", body, dev).json(&p)
			body["sql"], body["fingerprint"], body["confirm"] = strings.Replace(changed, "x + 2", "x + 3", 1), p.Fingerprint, "f1"
			if r := e.do("POST", base+"/write/apply", body, dev); r.code() != "preview_outdated" {
				t.Fatalf("other statement than previewed: %d %s", r.Code, r.Body.String())
			}
			mustWrite(dev, schema, "function", changed, &ref{"f1", fnSig}, "f1")
			if got, _ := show(admin, schema, "function", "f1", fnSig); !strings.Contains(got.Definition.Definition, "x + 2") {
				t.Fatalf("changed function: %s", got.Definition.Definition)
			}

			trigSig := ""
			if pg {
				trigSig = "a"
			}
			tr, _ := show(admin, schema, "trigger", "t1", trigSig)
			mustWrite(dev, schema, "trigger", strings.Replace(replace(tr.Definition.Definition), "INSERT", "UPDATE", 1), &ref{"t1", trigSig}, "t1")
			if tr, _ = show(admin, schema, "trigger", "t1", trigSig); !strings.Contains(tr.Definition.Definition, "UPDATE") {
				t.Fatalf("changed trigger: %s", tr.Definition.Definition)
			}

			v, code := show(admin, schema, "view", "v1", "")
			if code != http.StatusOK || !strings.Contains(strings.ToLower(v.Definition.Definition), "from") {
				t.Fatalf("view: %d %+v", code, v)
			}
			newView := "CREATE OR REPLACE VIEW v1 AS SELECT id, id AS id2 FROM a"
			mustWrite(dev, schema, "view", newView, &ref{"v1", ""}, "v1")
			if v, _ = show(admin, schema, "view", "v1", ""); !strings.Contains(v.Definition.Definition, "id2") {
				t.Fatalf("changed view: %s", v.Definition.Definition)
			}
			if !pg {
				ev, _ := show(admin, schema, "event", "e1", "")
				mustWrite(dev, schema, "event", strings.Replace(replace(ev.Definition.Definition), "1 DAY", "2 DAY", 1), &ref{"e1", ""}, "e1")
				if ev, _ = show(admin, schema, "event", "e1", ""); !strings.Contains(ev.Definition.Definition, "2 DAY") {
					t.Fatalf("changed event: %s", ev.Definition.Definition)
				}
			}

			// Changing must keep to the opened object: no other name, no
			// other table for a PostgreSQL trigger, no other overload.
			if r := write(dev, schema, "view", "CREATE OR REPLACE VIEW v_other AS SELECT 2 AS one", &ref{"v1", ""}, "v1"); r.code() != "definition_other_object" {
				t.Fatalf("v1 replaced as v_other: %d %s", r.Code, r.Body.String())
			}
			if r := write(dev, schema, "view", "CREATE OR REPLACE VIEW nowhere.v1 AS SELECT 2 AS one", &ref{"v1", ""}, "v1"); r.code() != "definition_other_object" {
				t.Fatalf("v1 in another schema: %d %s", r.Code, r.Body.String())
			}
			// Names the server may read otherwise than Tuplekit are refused.
			hidden := `CREATE OR REPLACE VIEW U&"v_other" AS SELECT 2 AS one`
			if !pg {
				hidden = "CREATE OR REPLACE VIEW /*M!999999 v1 */ v_other AS SELECT 2 AS one"
			}
			if r := write(dev, schema, "view", hidden, &ref{"v1", ""}, "v1"); r.code() != "definition_unclear" {
				t.Fatalf("hidden name: %d %s", r.Code, r.Body.String())
			}
			if pg {
				if r := write(dev, "nowhere", "view", "CREATE VIEW v8 AS SELECT 1", nil, ""); r.Code != http.StatusNotFound {
					t.Fatalf("missing schema: %d %s", r.Code, r.Body.String())
				}
			}
			if pg {
				if r := write(dev, schema, "trigger", "CREATE OR REPLACE TRIGGER t1 BEFORE UPDATE ON b FOR EACH ROW EXECUTE FUNCTION trg()", &ref{"t1", "a"}, "t1"); r.code() != "definition_other_object" {
					t.Fatalf("trigger on another table: %d %s", r.Code, r.Body.String())
				}
				if _, err := s.admin.ExecContext(ctx, "CREATE FUNCTION f1(x bigint) RETURNS bigint LANGUAGE sql AS 'SELECT x'"); err != nil {
					t.Fatal(err)
				}
				// New arguments: a second function next to the first.
				mustWrite(dev, schema, "function", "CREATE OR REPLACE FUNCTION f1(x smallint) RETURNS int LANGUAGE sql AS 'SELECT 7'", &ref{"f1", fnSig}, "f1")
				if _, code := show(admin, schema, "function", "f1", "x smallint"); code != http.StatusOK {
					t.Fatalf("new overload: %d", code)
				}
				// Arguments of an existing overload: refused, nothing changed.
				if r := write(dev, schema, "function", "CREATE OR REPLACE FUNCTION f1(x bigint) RETURNS bigint LANGUAGE sql AS 'SELECT x + 9'", &ref{"f1", fnSig}, "f1"); r.code() != "definition_other_object" {
					t.Fatalf("other overload replaced: %d %s", r.Code, r.Body.String())
				}
				if got, _ := show(admin, schema, "function", "f1", "x bigint"); strings.Contains(got.Definition.Definition, "x + 9") {
					t.Fatalf("other overload changed: %s", got.Definition.Definition)
				}
				// The preview belongs to its schema.
				body := map[string]any{"database": "sample", "schema": schema, "kind": "view", "sql": "CREATE VIEW v9 AS SELECT 1 AS one"}
				var p struct {
					Fingerprint string `json:"fingerprint"`
				}
				e.do("POST", base+"/write/preview", body, dev).json(&p)
				body["schema"], body["fingerprint"] = "other", p.Fingerprint
				if r := e.do("POST", base+"/write/apply", body, dev); r.code() != "preview_outdated" {
					t.Fatalf("preview applied to another schema: %d %s", r.Code, r.Body.String())
				}
			}
			if got, _ := show(dev, schema, "sequence", "s1", ""); got.Editable || !got.Writable {
				t.Fatalf("sequence: %+v", got)
			}

			// A view is dropped like the other objects.
			r := e.do("POST", base+"/drop/preview", map[string]any{"database": "sample", "schema": schema, "kind": "view", "name": "v1"}, dev)
			if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "DROP VIEW") {
				t.Fatalf("drop view preview: %d %s", r.Code, r.Body.String())
			}

			// Viewers see the definition, but may not change it.
			viewer := e.session(e.scopedUser("vic", authz.Viewer, conn.ID, "sample", ""), true, false)
			if got, _ := show(viewer, schema, "view", "v1", ""); got.Editable || got.Writable {
				t.Fatalf("viewer may change: %+v", got)
			}
			if pg {
				schemaDev := e.session(e.scopedUser("sam", authz.Developer, conn.ID, "sample", "public"), true, false)
				if got, _ := show(schemaDev, schema, "view", "v1", ""); got.Editable || !got.Writable {
					t.Fatalf("developer of one schema: %+v", got)
				}
			}
		})
	}
}
