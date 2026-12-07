// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestDefinitionFormsAgainstRealServers(t *testing.T) {
	for _, image := range testImages() {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, image)
			ctx := context.Background()
			pg := s.engine == "postgres"
			setup := []string{"CREATE TABLE a (id int, total int)", "CREATE TABLE b (id int)",
				"CREATE VIEW v1 AS SELECT id FROM a", "CREATE SEQUENCE s1"}
			if pg {
				setup = append(setup, "CREATE SCHEMA other",
					"CREATE FUNCTION trg() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RETURN NEW; END'",
					"CREATE FUNCTION atomic_fn() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT 1; END",
					"CREATE TRIGGER t_when BEFORE UPDATE ON a FOR EACH ROW WHEN (NEW.id > 0) EXECUTE FUNCTION trg()")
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
			dev := e.session(e.scopedUser("dev", authz.Developer, conn.ID, "sample", ""), true, false)
			viewer := e.session(e.scopedUser("vic", authz.Viewer, conn.ID, "sample", ""), true, false)

			type shown struct {
				Definition  driver.ObjectDefinition `json:"definition"`
				Writable    bool                    `json:"writable"`
				Editable    bool                    `json:"editable"`
				SQLEditable bool                    `json:"sql_editable"`
				Source      map[string]any          `json:"source"`
			}
			show := func(sess sess, kind, name, sig string) (shown, int) {
				t.Helper()
				q := url.Values{"database": {"sample"}, "schema": {schema}, "kind": {kind}, "name": {name}, "signature": {sig}}
				r := e.do("GET", base+"/definition?"+q.Encode(), nil, sess)
				var out shown
				if r.Code == http.StatusOK {
					r.json(&out)
				}
				return out, r.Code
			}
			// Views and every object on MariaDB are changed in the SQL editor.
			if v, code := show(dev, "view", "v1", ""); code != http.StatusOK || v.Editable || !v.SQLEditable || !v.Writable || v.Source != nil {
				t.Fatalf("view for a developer: %d %+v", code, v)
			}
			if v, _ := show(viewer, "view", "v1", ""); v.Editable || v.SQLEditable || v.Writable {
				t.Fatalf("view for a viewer: %+v", v)
			}
			if sq, _ := show(dev, "sequence", "s1", ""); sq.Editable || !sq.Writable {
				t.Fatalf("sequence: %+v", sq)
			}
			// A view is dropped like the other objects.
			if r := e.do("POST", base+"/drop/preview", map[string]any{"database": "sample", "schema": schema, "kind": "view", "name": "v1"}, dev); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "DROP VIEW") {
				t.Fatalf("drop view preview: %d %s", r.Code, r.Body.String())
			}

			type ref struct{ name, signature string }
			body := func(sch, kind string, form map[string]any, replaces *ref) map[string]any {
				b := map[string]any{"database": "sample", "schema": sch, "kind": kind}
				if kind == "trigger" {
					b["trigger"] = form
				} else {
					b["routine"] = form
				}
				if replaces != nil {
					b["replaces"] = map[string]any{"name": replaces.name, "signature": replaces.signature}
				}
				return b
			}
			type preview struct {
				Statements []struct {
					SQL string `json:"sql"`
				} `json:"statements"`
				Fingerprint     string `json:"fingerprint"`
				ConfirmRequired bool   `json:"confirm_required"`
			}
			write := func(sess sess, b map[string]any, confirm string) (resp, preview) {
				t.Helper()
				var p preview
				r := e.do("POST", base+"/write/preview", b, sess)
				if r.Code != http.StatusOK {
					return r, p
				}
				r.json(&p)
				if p.ConfirmRequired != (b["replaces"] != nil) {
					t.Fatalf("preview of %v: %+v", b, p)
				}
				b["fingerprint"], b["confirm"] = p.Fingerprint, confirm
				return e.do("POST", base+"/write/apply", b, sess), p
			}
			mustWrite := func(sess sess, b map[string]any, confirm string) preview {
				t.Helper()
				r, p := write(sess, b, confirm)
				if r.Code != http.StatusNoContent {
					t.Fatalf("%v: %d %s", b, r.Code, r.Body.String())
				}
				return p
			}
			scalar := func(q string, args ...any) string {
				t.Helper()
				var v string
				if err := s.admin.QueryRowContext(ctx, q, args...).Scan(&v); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
				return v
			}
			fn := func() map[string]any {
				return map[string]any{"name": "f1",
					"arguments": []map[string]any{{"mode": "in", "name": "x", "type": "integer", "default": "1"}},
					"returns":   map[string]any{"kind": "type", "type": "integer"}, "language": "sql",
					"volatility": "volatile", "security": "invoker", "parallel": "unsafe", "body": "SELECT x + 1"}
			}

			if !pg {
				// The forms are PostgreSQL's; on MariaDB the SQL editor writes.
				if r, _ := write(dev, body(schema, "function", fn(), nil), ""); r.Code != http.StatusUnprocessableEntity {
					t.Fatalf("form on MariaDB: %d %s", r.Code, r.Body.String())
				}
				if r := e.do("GET", base+"/write/options?database=sample", nil, dev); r.Code != http.StatusUnprocessableEntity {
					t.Fatalf("options on MariaDB: %d %s", r.Code, r.Body.String())
				}
				return
			}

			// Rights: the Developer role on the whole database.
			editor := e.session(e.scopedUser("eddie", authz.Editor, conn.ID, "sample", ""), true, false)
			schemaDev := e.session(e.scopedUser("sid", authz.Developer, conn.ID, "sample", "public"), true, false)
			for name, sess := range map[string]sess{"editor": editor, "developer of one schema": schemaDev, "viewer": viewer} {
				if r, _ := write(sess, body(schema, "function", fn(), nil), ""); r.Code != http.StatusForbidden {
					t.Fatalf("%s writes: %d %s", name, r.Code, r.Body.String())
				}
				if r := e.do("GET", base+"/write/options?database=sample&schema=public", nil, sess); r.Code != http.StatusForbidden {
					t.Fatalf("%s reads the options: %d", name, r.Code)
				}
			}
			var opts struct {
				Languages        []string               `json:"languages"`
				TriggerFunctions []driver.QualifiedName `json:"trigger_functions"`
				Tables           []driver.TableColumns  `json:"tables"`
			}
			e.do("GET", base+"/write/options?database=sample&schema=public", nil, dev).json(&opts)
			if !slices.Contains(opts.Languages, "plpgsql") || !slices.Contains(opts.Languages, "sql") || slices.Contains(opts.Languages, "c") ||
				!slices.Contains(opts.TriggerFunctions, driver.QualifiedName{Schema: "public", Name: "trg"}) ||
				slices.ContainsFunc(opts.TriggerFunctions, func(q driver.QualifiedName) bool { return q.Name == "atomic_fn" }) ||
				len(opts.Tables) < 2 {
				t.Fatalf("options: %+v", opts)
			}
			if r := e.do("GET", base+"/write/options?database=sample&schema=nowhere", nil, dev); r.Code != http.StatusNotFound {
				t.Fatalf("options of a missing schema: %d", r.Code)
			}

			// A new function: the server writes every part.
			mustWrite(dev, body(schema, "function", fn(), nil), "")
			if got := scalar("SELECT f1(2)::text || ',' || f1()::text"); got != "3,2" {
				t.Fatalf("f1: %s", got)
			}
			// Names, the body and values from the request stay names and
			// strings.
			evil := fn()
			evil["name"] = `f"; DROP TABLE b; --`
			evil["arguments"] = []map[string]any{}
			evil["returns"] = map[string]any{"kind": "type", "type": "text"}
			evil["body"] = "SELECT 'it''s'"
			mustWrite(dev, body(schema, "function", evil, nil), "")
			if got := scalar(`SELECT "f""; DROP TABLE b; --"()`); got != "it's" {
				t.Fatalf("quoted function: %s", got)
			}
			scalar("SELECT count(*)::text FROM b")
			for _, c := range []struct {
				name, code string
				change     func(map[string]any)
			}{
				{"unknown type", "invalid_type", func(f map[string]any) { f["returns"] = map[string]any{"kind": "type", "type": "no_such_type"} }},
				{"unknown language", "invalid_language", func(f map[string]any) { f["language"] = "c" }},
				{"bad volatility", "invalid_routine", func(f map[string]any) { f["volatility"] = "sometimes" }},
			} {
				f := fn()
				f["name"] = "f_bad"
				c.change(f)
				if r, _ := write(dev, body(schema, "function", f, nil), ""); r.code() != c.code {
					t.Fatalf("%s: %d %s", c.name, r.Code, r.Body.String())
				}
			}
			if r, _ := write(dev, body("nowhere", "function", fn(), nil), ""); r.Code != http.StatusNotFound {
				t.Fatalf("missing schema: %d %s", r.Code, r.Body.String())
			}
			if r, _ := write(dev, body(schema, "view", fn(), nil), ""); r.Code != http.StatusUnprocessableEntity {
				t.Fatalf("view in the form: %d %s", r.Code, r.Body.String())
			}
			// The preview belongs to its schema.
			newFn := fn()
			newFn["name"] = "f9"
			b := body(schema, "function", newFn, nil)
			var p preview
			e.do("POST", base+"/write/preview", b, dev).json(&p)
			b["schema"], b["fingerprint"] = "other", p.Fingerprint
			if r := e.do("POST", base+"/write/apply", b, dev); r.code() != "preview_outdated" {
				t.Fatalf("preview applied to another schema: %d %s", r.Code, r.Body.String())
			}

			mustWrite(dev, body(schema, "procedure", map[string]any{"name": "p1", "language": "plpgsql",
				"security": "definer", "body": "BEGIN INSERT INTO b VALUES (7); END"}, nil), "")
			if _, err := s.admin.ExecContext(ctx, "CALL p1()"); err != nil {
				t.Fatalf("p1: %v", err)
			}

			// Changing a function keeps its name, arguments, result and the
			// clauses the form does not show; the name is typed on production.
			for _, q := range []string{`ALTER FUNCTION f1(integer) COST 5 SET search_path = "My S", public SET work_mem = '64MB'`,
				"COMMENT ON FUNCTION f1(integer) IS 'kept'"} {
				if _, err := s.admin.ExecContext(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			got, code := show(dev, "function", "f1", "x integer")
			if code != http.StatusOK || !got.Editable || got.Source["body"] != "SELECT x + 1" || got.Source["arguments"] != "x integer DEFAULT 1" {
				t.Fatalf("f1 for the form: %d %+v", code, got)
			}
			change := fn()
			change["name"], change["arguments"], change["returns"] = "renamed", []map[string]any{}, map[string]any{"kind": "void"}
			change["body"], change["volatility"] = "SELECT x + 2", "stable"
			f1 := &ref{"f1", "x integer"}
			if r, _ := write(dev, body(schema, "function", change, f1), ""); r.code() != "confirm_object" {
				t.Fatalf("change without the name: %d %s", r.Code, r.Body.String())
			}
			b = body(schema, "function", change, f1)
			e.do("POST", base+"/write/preview", b, dev).json(&p)
			changedBody := map[string]any{}
			for k, v := range change {
				changedBody[k] = v
			}
			changedBody["body"] = "SELECT x + 3"
			b["routine"], b["fingerprint"], b["confirm"] = changedBody, p.Fingerprint, "f1"
			if r := e.do("POST", base+"/write/apply", b, dev); r.code() != "preview_outdated" {
				t.Fatalf("other body than previewed: %d %s", r.Code, r.Body.String())
			}
			p = mustWrite(dev, body(schema, "function", change, f1), "f1")
			if !strings.HasPrefix(p.Statements[0].SQL, `CREATE OR REPLACE FUNCTION "public"."f1"(x integer DEFAULT 1)`) {
				t.Fatalf("statement: %s", p.Statements[0].SQL)
			}
			if got := scalar(`SELECT f1(2)::text || ' ' || p.provolatile::text || ' ' || p.procost::text || ' ' || array_to_string(p.proconfig, ';') || ' ' || obj_description(p.oid, 'pg_proc')
				FROM pg_proc p WHERE p.proname = 'f1'`); got != `4 s 5 search_path="My S", public;work_mem=64MB kept` {
				t.Fatalf("changed f1: %s", got)
			}
			if _, code := show(admin, "function", "renamed", ""); code != http.StatusNotFound {
				t.Fatalf("the form renamed f1: %d", code)
			}
			if r, _ := write(dev, body(schema, "function", change, &ref{"nope", ""}), "nope"); r.Code != http.StatusNotFound {
				t.Fatalf("changing a missing function: %d %s", r.Code, r.Body.String())
			}

			// What the form cannot show stays with the SQL editor.
			atomic, _ := show(dev, "function", "atomic_fn", "")
			if atomic.Editable || !atomic.SQLEditable || atomic.Source["unsupported"] != driver.FormSQLBody {
				t.Fatalf("BEGIN ATOMIC: %+v", atomic)
			}
			if r, _ := write(dev, body(schema, "function", change, &ref{"atomic_fn", ""}), "atomic_fn"); r.code() != "form_unsupported" {
				t.Fatalf("BEGIN ATOMIC in the form: %d %s", r.Code, r.Body.String())
			}

			// Triggers.
			tr := func() map[string]any {
				return map[string]any{"name": "t1", "table": "a", "timing": "before", "events": []string{"insert", "update"},
					"columns": []string{"total"}, "level": "row", "function": map[string]any{"schema": "public", "name": "trg"},
					"arguments": []string{"x", "it's"}}
			}
			mustWrite(dev, body(schema, "trigger", tr(), nil), "")
			if got := scalar(`SELECT pg_get_triggerdef(oid) FROM pg_trigger WHERE tgname = 't1'`); got !=
				`CREATE TRIGGER t1 BEFORE INSERT OR UPDATE OF total ON public.a FOR EACH ROW EXECUTE FUNCTION trg('x', 'it''s')` {
				t.Fatalf("t1: %s", got)
			}
			for _, c := range []struct {
				name, code string
				change     func(map[string]any)
			}{
				{"unknown table", "unknown_table", func(f map[string]any) { f["table"] = "nope" }},
				{"unknown column", "unknown_column", func(f map[string]any) { f["columns"] = []string{"nope"} }},
				{"no trigger function", "unknown_function", func(f map[string]any) { f["function"] = map[string]any{"schema": "public", "name": "f1"} }},
				{"bad timing", "invalid_trigger", func(f map[string]any) { f["timing"] = "during" }},
			} {
				f := tr()
				f["name"] = "t_bad"
				c.change(f)
				if r, _ := write(dev, body(schema, "trigger", f, nil), ""); r.code() != c.code {
					t.Fatalf("%s: %d %s", c.name, r.Code, r.Body.String())
				}
			}
			// A change keeps name, table and a disabled trigger disabled.
			if _, err := s.admin.ExecContext(ctx, "ALTER TABLE a DISABLE TRIGGER t1"); err != nil {
				t.Fatal(err)
			}
			src, _ := show(dev, "trigger", "t1", "a")
			if !src.Editable || src.Source["table"] != "a" || src.Source["timing"] != "before" {
				t.Fatalf("t1 for the form: %+v", src)
			}
			ch := tr()
			ch["name"], ch["table"], ch["timing"], ch["events"], ch["columns"], ch["arguments"] = "t2", "b", "after", []string{"delete"}, []string{}, []string{}
			p = mustWrite(dev, body(schema, "trigger", ch, &ref{"t1", "a"}), "t1")
			if len(p.Statements) != 2 {
				t.Fatalf("change of a disabled trigger: %+v", p)
			}
			if got := scalar(`SELECT pg_get_triggerdef(oid) || ' ' || tgenabled::text FROM pg_trigger WHERE tgname = 't1'`); got !=
				`CREATE TRIGGER t1 AFTER DELETE ON public.a FOR EACH ROW EXECUTE FUNCTION trg() D` {
				t.Fatalf("changed t1: %s", got)
			}
			when, _ := show(dev, "trigger", "t_when", "a")
			if when.Editable || when.Source["unsupported"] != driver.FormWhen {
				t.Fatalf("trigger with WHEN: %+v", when)
			}
			if r, _ := write(dev, body(schema, "trigger", tr(), &ref{"t_when", "a"}), "t_when"); r.code() != "form_unsupported" {
				t.Fatalf("WHEN in the form: %d %s", r.Code, r.Body.String())
			}
		})
	}
}
