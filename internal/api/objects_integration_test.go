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

func TestSchemaObjectsAgainstRealServers(t *testing.T) {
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
			base := "/connections/" + conn.ID + "/schema-objects"
			schema := ""
			var setup []string
			if pg {
				schema = "public"
				setup = []string{
					"CREATE TABLE a (id int)", "CREATE TABLE b (id int)",
					"CREATE FUNCTION add_one(x int) RETURNS int LANGUAGE sql AS 'SELECT x + 1'",
					"CREATE FUNCTION add_one(x bigint) RETURNS bigint LANGUAGE sql AS 'SELECT x + 1'",
					"CREATE PROCEDURE noop() LANGUAGE sql AS 'SELECT 1'",
					"CREATE FUNCTION trg() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RETURN NEW; END'",
					"CREATE TRIGGER audit BEFORE INSERT ON a FOR EACH ROW EXECUTE FUNCTION trg()",
					"CREATE TRIGGER audit BEFORE UPDATE ON b FOR EACH ROW EXECUTE FUNCTION trg()",
					`CREATE SEQUENCE "odd""seq" START 5`,
					"CREATE TYPE mood AS ENUM ('sad', 'ok''ish')",
					"CREATE TYPE pair AS (x int, y text)",
					"CREATE TYPE span AS RANGE (subtype = int4)",
					"CREATE DOMAIN positive AS int NOT NULL CHECK (VALUE > 0)",
					// A trigger on a partitioned table is cloned onto each partition;
					// only the parent's trigger is listed.
					"CREATE TABLE p (id int) PARTITION BY RANGE (id)",
					"CREATE TABLE p1 PARTITION OF p FOR VALUES FROM (0) TO (10)",
					"CREATE TABLE p2 PARTITION OF p FOR VALUES FROM (10) TO (20)",
					"CREATE TRIGGER audit_p BEFORE INSERT ON p FOR EACH ROW EXECUTE FUNCTION trg()",
				}
			} else {
				setup = []string{
					"CREATE TABLE a (id int)",
					"CREATE FUNCTION add_one(x int) RETURNS int DETERMINISTIC RETURN x + 1",
					"CREATE PROCEDURE noop() SELECT 1",
					"CREATE TRIGGER audit BEFORE INSERT ON a FOR EACH ROW SET NEW.id = NEW.id",
					// Trigger names differ in case only: each must be found exactly.
					"CREATE TRIGGER `Audit` BEFORE UPDATE ON a FOR EACH ROW SET NEW.id = NEW.id",
					"CREATE EVENT nightly ON SCHEDULE EVERY 1 DAY DO SELECT 1",
					"CREATE SEQUENCE `odd``seq` START WITH 5",
				}
			}
			for _, q := range setup {
				if _, err := s.admin.ExecContext(ctx, q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			list := func(sess sess) []driver.SchemaObject {
				t.Helper()
				var out []driver.SchemaObject
				r := e.do("GET", base+"?database=sample&schema="+schema, nil, sess)
				if r.Code != http.StatusOK {
					t.Fatalf("list: %d %s", r.Code, r.Body.String())
				}
				r.json(&out)
				return out
			}
			got := map[string]int{}
			var sigs []string
			for _, o := range list(admin) {
				got[o.Kind]++
				if o.Kind == driver.KindFunction && o.Name == "add_one" {
					sigs = append(sigs, o.Signature)
				}
			}
			want := map[string]int{"function": 1, "procedure": 1, "trigger": 2, "sequence": 1, "event": 1}
			if pg {
				want = map[string]int{"function": 3, "procedure": 1, "trigger": 3, "sequence": 1, "type": 3, "domain": 1}
			}
			for k, n := range want {
				if got[k] != n {
					t.Fatalf("kinds: got %v, want %v", got, want)
				}
			}
			if pg && (len(sigs) != 2 || sigs[0] == sigs[1]) {
				t.Fatalf("overloads: %v", sigs)
			}
			// Sequences are no longer listed as tables on MariaDB.
			var tables []driver.Object
			e.do("GET", "/connections/"+conn.ID+"/objects?database=sample&schema="+schema, nil, admin).json(&tables)
			for _, o := range tables {
				if strings.Contains(o.Name, "seq") {
					t.Fatalf("sequence listed as table: %+v", o)
				}
			}

			definition := func(sess sess, kind, name, sig string) resp {
				q := url.Values{"database": {"sample"}, "schema": {schema}, "kind": {kind}, "name": {name}, "signature": {sig}}
				return e.do("GET", base+"/definition?"+q.Encode(), nil, sess)
			}
			viewer := e.session(e.scopedUser("vic", authz.Viewer, conn.ID, "sample", ""), true, false)
			seq := `odd"seq`
			if !pg {
				seq = "odd`seq"
			}
			kinds := [][3]string{{"procedure", "noop", ""}, {"sequence", seq, ""}}
			if pg {
				kinds = append(kinds, [3]string{"function", "add_one", sigs[0]}, [3]string{"trigger", "audit", "b"},
					[3]string{"type", "mood", ""}, [3]string{"type", "pair", ""}, [3]string{"type", "span", ""}, [3]string{"domain", "positive", ""})
			} else {
				kinds = append(kinds, [3]string{"function", "add_one", ""}, [3]string{"trigger", "audit", ""}, [3]string{"event", "nightly", ""})
			}
			for _, k := range kinds {
				r := definition(viewer, k[0], k[1], k[2])
				var out struct {
					Definition driver.ObjectDefinition `json:"definition"`
					Writable   bool                    `json:"writable"`
				}
				if r.Code != http.StatusOK {
					t.Fatalf("%v: %d %s", k, r.Code, r.Body.String())
				}
				r.json(&out)
				if out.Writable || !strings.Contains(strings.ToUpper(out.Definition.Definition), "CREATE") || out.Definition.Object.Name != k[1] {
					t.Fatalf("%v: %+v", k, out)
				}
			}
			if pg {
				var out struct {
					Definition driver.ObjectDefinition `json:"definition"`
				}
				definition(admin, "trigger", "audit", "b").json(&out)
				if !strings.Contains(out.Definition.Definition, "BEFORE UPDATE ON") {
					t.Fatalf("trigger of table b: %s", out.Definition.Definition)
				}
				definition(admin, "type", "mood", "").json(&out)
				if !strings.Contains(out.Definition.Definition, "'ok''ish'") {
					t.Fatalf("enum: %s", out.Definition.Definition)
				}
				definition(admin, "domain", "positive", "").json(&out)
				if strings.Count(out.Definition.Definition, "NOT NULL") != 1 {
					t.Fatalf("domain: %s", out.Definition.Definition)
				}
				// The row type of a table is no type of its own.
				if r := definition(admin, "type", "a", ""); r.Code != http.StatusNotFound {
					t.Fatalf("row type of a table: %d", r.Code)
				}
			} else {
				var out struct {
					Definition driver.ObjectDefinition `json:"definition"`
				}
				definition(admin, "trigger", "Audit", "").json(&out)
				if out.Definition.Object.Name != "Audit" || !strings.Contains(out.Definition.Definition, "BEFORE UPDATE") {
					t.Fatalf("trigger Audit: %+v", out.Definition)
				}
			}
			if r := definition(admin, "function", "nope", ""); r.Code != http.StatusNotFound {
				t.Fatalf("unknown object: %d", r.Code)
			}
			if r := definition(admin, "table", "a", ""); r.Code != http.StatusUnprocessableEntity {
				t.Fatalf("unknown kind: %d", r.Code)
			}

			// Dropping: Developer and up, the table name on production, exactly the previewed statement.
			drop := func(sess sess, kind, name, sig, confirm string) resp {
				t.Helper()
				body := map[string]any{"database": "sample", "schema": schema, "kind": kind, "name": name, "signature": sig}
				r := e.do("POST", base+"/drop/preview", body, sess)
				if r.Code != http.StatusOK {
					return r
				}
				var p struct {
					Fingerprint string `json:"fingerprint"`
				}
				r.json(&p)
				body["fingerprint"], body["confirm"] = p.Fingerprint, confirm
				return e.do("POST", base+"/drop/apply", body, sess)
			}
			editor := e.session(e.scopedUser("eddie", authz.Editor, conn.ID, "", ""), true, false)
			if r := drop(editor, "sequence", seq, "", seq); r.Code != http.StatusForbidden {
				t.Fatalf("editor drops: %d %s", r.Code, r.Body.String())
			}
			if r := drop(admin, "sequence", seq, "", ""); r.code() != "confirm_object" {
				t.Fatalf("drop without the name: %d %s", r.Code, r.Body.String())
			}
			for _, k := range kinds {
				if r := drop(admin, k[0], k[1], k[2], k[1]); r.Code != http.StatusNoContent {
					t.Fatalf("drop %v: %d %s", k, r.Code, r.Body.String())
				}
			}
			left := map[string]int{}
			for _, o := range list(admin) {
				left[o.Kind]++
			}
			// On MariaDB the trigger Audit stays, only audit was dropped.
			wantLeft := map[string]int{"trigger": 1}
			if pg {
				// The other add_one, the trigger function and the triggers on a and p stay.
				wantLeft = map[string]int{"function": 2, "trigger": 2}
			}
			for k, n := range wantLeft {
				if left[k] != n {
					t.Fatalf("left after drops: %v, want %v", left, wantLeft)
				}
			}
			if len(left) != len(wantLeft) {
				t.Fatalf("left after drops: %v, want %v", left, wantLeft)
			}
		})
	}
}
