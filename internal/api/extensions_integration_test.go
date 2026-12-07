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

	"github.com/Musiker15/tuplekit/internal/auth"
	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestExtensionsAndPartitionsAgainstRealServers(t *testing.T) {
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
				if r := e.do("GET", base+"/extensions?database=sample", nil, admin); r.Code != http.StatusUnprocessableEntity || r.code() != "not_supported" {
					t.Fatalf("extensions on MariaDB: %d %s", r.Code, r.Body.String())
				}
				if r := e.do("GET", base+"/partitions?database=sample&table=t", nil, admin); r.Code != http.StatusUnprocessableEntity || r.code() != "not_supported" {
					t.Fatalf("partitions on MariaDB: %d %s", r.Code, r.Body.String())
				}
				return
			}
			for _, q := range []string{
				"CREATE SCHEMA other", "CREATE SCHEMA hidden",
				"CREATE TABLE plain (id int)",
				"CREATE TABLE ev (id int, at date) PARTITION BY RANGE (at)",
				"CREATE TABLE ev_2026 PARTITION OF ev FOR VALUES FROM ('2026-01-01') TO ('2027-01-01')",
				"CREATE TABLE ev_2027 PARTITION OF ev FOR VALUES FROM ('2027-01-01') TO ('2028-01-01') PARTITION BY LIST (id)",
				"CREATE TABLE ev_2027_one PARTITION OF ev_2027 FOR VALUES IN (1)",
				"CREATE TABLE hidden.ev_2027_two PARTITION OF ev_2027 FOR VALUES IN (2)",
				"CREATE TABLE hidden.hp (id int) PARTITION BY LIST (id)",
				"CREATE TABLE hp_one PARTITION OF hidden.hp FOR VALUES IN (1)",
				"CREATE TABLE hidden.ev_old PARTITION OF ev FOR VALUES FROM ('2020-01-01') TO ('2026-01-01')",
				"CREATE TABLE ev_rest PARTITION OF ev DEFAULT",
				"INSERT INTO ev SELECT g, '2026-06-01' FROM generate_series(1, 50) g",
				"INSERT INTO ev VALUES (1, '2027-03-01'), (2, '2027-03-01')",
				"ANALYZE ev",
			} {
				if _, err := s.admin.ExecContext(ctx, q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			// A Developer of public and other who cannot see "hidden".
			dev := e.user("dev")
			var as []authz.Assignment
			for _, sch := range []string{"public", "other"} {
				as = append(as, authz.Assignment{ID: auth.NewID(), Role: authz.Developer, ConnectionID: conn.ID, Database: "sample", Schema: sch})
			}
			if err := e.st.ReplaceAssignments(ctx, dev.ID, "local", as); err != nil {
				t.Fatal(err)
			}
			schemaDev := e.session(dev, true, false)
			dbDev := e.session(e.scopedUser("dora", authz.Developer, conn.ID, "sample", ""), true, false)
			viewer := e.session(e.scopedUser("vic", authz.Viewer, conn.ID, "sample", ""), true, false)

			// Partitions.
			var part driver.Partitioning
			partitions := func(sess sess, table string) resp {
				t.Helper()
				return e.do("GET", base+"/partitions?"+url.Values{"database": {"sample"}, "schema": {"public"}, "table": {table}}.Encode(), nil, sess)
			}
			partitions(schemaDev, "ev").json(&part)
			if part.Key != "RANGE (at)" || part.Parent != nil || part.More {
				t.Fatalf("partitioned table: %+v", part)
			}
			names := []string{}
			for _, p := range part.Partitions {
				names = append(names, p.Schema+"."+p.Name)
			}
			// hidden.ev_old is left out for a user who cannot see the schema.
			if strings.Join(names, ",") != "public.ev_2026,public.ev_2027,public.ev_rest" {
				t.Fatalf("partitions: %v", names)
			}
			if p := part.Partitions[0]; p.Bound != "FOR VALUES FROM ('2026-01-01') TO ('2027-01-01')" || p.Partitioned || p.EstimatedRows != 50 || p.SizeBytes <= 0 {
				t.Fatalf("first partition: %+v", p)
			}
			// ev_2027 has a partition in "hidden", so its sums stay unknown.
			if p := part.Partitions[1]; !p.Partitioned || p.EstimatedRows != -1 || p.SizeBytes != -1 {
				t.Fatalf("partitioned partition with a hidden part: %+v", p)
			}
			if part.Partitions[2].Bound != "DEFAULT" {
				t.Fatalf("default partition: %+v", part.Partitions[2])
			}
			partitions(dbDev, "ev").json(&part)
			if len(part.Partitions) != 4 || part.Partitions[1].Name != "ev_2027" || part.Partitions[1].EstimatedRows != 2 || part.Partitions[1].SizeBytes <= 0 {
				t.Fatalf("a role on the database sees every partition: %+v", part.Partitions)
			}
			// Below ev_2027, schemaDev sees only the partition in public.
			partitions(schemaDev, "ev_2027").json(&part)
			if len(part.Partitions) != 1 || part.Partitions[0].Name != "ev_2027_one" || part.Parent == nil || part.Parent.Name != "ev" {
				t.Fatalf("ev_2027 for a schema role: %+v", part)
			}
			// A parent in a hidden schema is not named, the bound stays.
			partitions(schemaDev, "hp_one").json(&part)
			if part.Parent == nil || part.Parent.Name != "" || part.Parent.Schema != "" || part.Parent.Bound != "FOR VALUES IN (1)" {
				t.Fatalf("partition of a hidden table: %+v", part.Parent)
			}
			partitions(dbDev, "hp_one").json(&part)
			if part.Parent == nil || part.Parent.Schema != "hidden" || part.Parent.Name != "hp" {
				t.Fatalf("partition of a visible table: %+v", part.Parent)
			}
			partitions(viewer, "ev_2027").json(&part)
			if part.Key != "LIST (id)" || part.Parent == nil || part.Parent.Name != "ev" || !strings.HasPrefix(part.Parent.Bound, "FOR VALUES FROM ('2027-01-01')") || len(part.Partitions) != 2 {
				t.Fatalf("sub-partitioned partition: %+v", part)
			}
			partitions(viewer, "plain").json(&part)
			if part.Key != "" || part.Parent != nil || len(part.Partitions) != 0 {
				t.Fatalf("plain table: %+v", part)
			}
			if r := partitions(viewer, "nope"); r.Code != http.StatusNotFound {
				t.Fatalf("missing table: %d %s", r.Code, r.Body.String())
			}
			// Partitions stay out of the tree, but their page finds them.
			var objs []driver.Object
			e.do("GET", base+"/objects?database=sample&schema=public", nil, viewer).json(&objs)
			for _, o := range objs {
				if strings.HasPrefix(o.Name, "ev_") {
					t.Fatalf("partition in the tree: %+v", objs)
				}
			}
			e.do("GET", base+"/objects?database=sample&schema=public&q=ev_2026", nil, viewer).json(&objs)
			if len(objs) != 1 || objs[0].Name != "ev_2026" {
				t.Fatalf("exact search for a partition: %+v", objs)
			}

			// Extensions.
			type list struct {
				Writable   bool               `json:"writable"`
				Extensions []driver.Extension `json:"extensions"`
			}
			find := func(sess sess, name string) (list, driver.Extension) {
				t.Helper()
				var l list
				r := e.do("GET", base+"/extensions?database=sample", nil, sess)
				if r.Code != http.StatusOK {
					t.Fatalf("list: %d %s", r.Code, r.Body.String())
				}
				r.json(&l)
				for _, x := range l.Extensions {
					if x.Name == name {
						return l, x
					}
				}
				t.Fatalf("%s is not listed", name)
				return l, driver.Extension{}
			}
			if l, x := find(viewer, "plpgsql"); l.Writable || x.Installed == "" {
				t.Fatalf("plpgsql for a viewer: %+v %+v", l.Writable, x)
			}
			l, hstore := find(dbDev, "hstore")
			if !l.Writable || hstore.Installed != "" || !slices.Contains(hstore.Versions, "1.7") || hstore.Default == "" {
				t.Fatalf("hstore before: %+v", hstore)
			}
			if l, _ := find(schemaDev, "hstore"); l.Writable {
				t.Fatal("a schema role may not change extensions")
			}
			type preview struct {
				Statements []struct {
					SQL string `json:"sql"`
				} `json:"statements"`
				Fingerprint     string `json:"fingerprint"`
				ConfirmRequired bool   `json:"confirm_required"`
			}
			change := func(sess sess, body map[string]any, confirm string) (resp, string) {
				t.Helper()
				body["database"] = "sample"
				r := e.do("POST", base+"/extensions/preview", body, sess)
				if r.Code != http.StatusOK {
					return r, ""
				}
				var p preview
				r.json(&p)
				if !p.ConfirmRequired || len(p.Statements) != 1 {
					t.Fatalf("preview: %+v", p)
				}
				body["fingerprint"], body["confirm"] = p.Fingerprint, confirm
				return e.do("POST", base+"/extensions/apply", body, sess), p.Statements[0].SQL
			}
			expect := func(r resp, status int, code string) {
				t.Helper()
				if r.Code != status || r.code() != code {
					t.Fatalf("got %d %s, want %d %s", r.Code, r.Body.String(), status, code)
				}
			}
			install := map[string]any{"action": "install", "name": "hstore", "schema": "other", "version": "1.7"}
			r, _ := change(viewer, install, "hstore")
			expect(r, http.StatusForbidden, "forbidden")
			r, _ = change(schemaDev, install, "hstore")
			expect(r, http.StatusForbidden, "forbidden")
			r, _ = change(dbDev, map[string]any{"action": "install", "name": `hstore" CASCADE; DROP TABLE plain; --`}, "")
			expect(r, http.StatusUnprocessableEntity, "unknown_extension")
			r, _ = change(dbDev, map[string]any{"action": "install", "name": "hstore", "version": "1.7'; DROP TABLE plain; --"}, "")
			expect(r, http.StatusUnprocessableEntity, "unknown_version")
			r, _ = change(dbDev, map[string]any{"action": "install", "name": "hstore", "schema": "nope"}, "")
			expect(r, http.StatusUnprocessableEntity, "unknown_schema")
			r, _ = change(dbDev, map[string]any{"action": "update", "name": "hstore", "version": "1.8"}, "")
			expect(r, http.StatusConflict, "extension_not_installed")
			r, _ = change(dbDev, install, "")
			expect(r, http.StatusUnprocessableEntity, "confirm_object")

			r, sql := change(dbDev, install, "hstore")
			if r.Code != http.StatusNoContent || sql != `CREATE EXTENSION "hstore" SCHEMA "other" VERSION '1.7'` {
				t.Fatalf("install: %d %s %q", r.Code, r.Body.String(), sql)
			}
			_, hstore = find(dbDev, "hstore")
			if hstore.Installed != "1.7" || hstore.Schema != "other" || !slices.Contains(hstore.Updates, "1.8") {
				t.Fatalf("hstore installed: %+v", hstore)
			}
			// The schema is named only to users who may see it.
			if _, x := find(schemaDev, "hstore"); x.Schema != "other" {
				t.Fatalf("hstore for a user of other: %+v", x)
			}
			publicOnly := e.session(e.scopedUser("pia", authz.Viewer, conn.ID, "sample", "public"), true, false)
			if _, x := find(publicOnly, "hstore"); x.Schema != "" || x.Installed != "1.7" {
				t.Fatalf("hstore for a user of public only: %+v", x)
			}
			// Apply runs only what the preview showed.
			stale := map[string]any{"database": "sample", "action": "update", "name": "hstore", "version": "1.8", "fingerprint": "stale", "confirm": "hstore"}
			expect(e.do("POST", base+"/extensions/apply", stale, dbDev), http.StatusConflict, "preview_outdated")
			r, _ = change(dbDev, install, "hstore")
			expect(r, http.StatusConflict, "extension_installed")
			r, _ = change(dbDev, map[string]any{"action": "update", "name": "hstore", "version": "1.6"}, "hstore")
			expect(r, http.StatusUnprocessableEntity, "unknown_version")
			r, sql = change(dbDev, map[string]any{"action": "update", "name": "hstore", "version": "1.8"}, "hstore")
			if r.Code != http.StatusNoContent || sql != `ALTER EXTENSION "hstore" UPDATE TO '1.8'` {
				t.Fatalf("update: %d %s %q", r.Code, r.Body.String(), sql)
			}
			if _, hstore = find(dbDev, "hstore"); hstore.Installed != "1.8" {
				t.Fatalf("hstore updated: %+v", hstore)
			}
			// Removing refuses while a column uses the extension's type.
			if _, err := s.admin.ExecContext(ctx, "CREATE TABLE uses_hstore (h other.hstore)"); err != nil {
				t.Fatal(err)
			}
			r, sql = change(dbDev, map[string]any{"action": "remove", "name": "hstore"}, "hstore")
			if r.Code != http.StatusBadGateway || sql != `DROP EXTENSION "hstore"` {
				t.Fatalf("remove while used: %d %s %q", r.Code, r.Body.String(), sql)
			}
			if _, err := s.admin.ExecContext(ctx, "DROP TABLE uses_hstore"); err != nil {
				t.Fatal(err)
			}
			if r, _ = change(dbDev, map[string]any{"action": "remove", "name": "hstore"}, "hstore"); r.Code != http.StatusNoContent {
				t.Fatalf("remove: %d %s", r.Code, r.Body.String())
			}
			if _, hstore = find(dbDev, "hstore"); hstore.Installed != "" {
				t.Fatalf("hstore removed: %+v", hstore)
			}
			// The table the injection attempts named is still there.
			var n int
			if err := s.admin.QueryRowContext(ctx, "SELECT count(*) FROM plain").Scan(&n); err != nil {
				t.Fatal(err)
			}
		})
	}
}
