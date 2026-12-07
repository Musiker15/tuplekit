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

func TestMaintenanceAgainstRealServers(t *testing.T) {
	for _, image := range testImages() {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, image)
			ctx := context.Background()
			pg := s.engine == "postgres"
			// A table name that must stay one quoted identifier.
			table := `it"em's`
			create := "CREATE TABLE \"it\"\"em's\" (id int PRIMARY KEY, note text)"
			if !pg {
				create = "CREATE TABLE `it\"em's` (id int PRIMARY KEY, note text)"
			}
			for _, q := range []string{create, "CREATE TABLE other (id int)"} {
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
			base := "/connections/" + conn.ID + "/maintenance"
			schema := ""
			if pg {
				schema = "public"
			}
			dev := e.session(e.scopedUser("dev", authz.Developer, conn.ID, "sample", schema), true, false)
			editor := e.session(e.scopedUser("eddie", authz.Editor, conn.ID, "", ""), true, false)

			type preview struct {
				Statements []struct {
					SQL string `json:"sql"`
				} `json:"statements"`
				Fingerprint     string `json:"fingerprint"`
				ConfirmRequired bool   `json:"confirm_required"`
				Heavy           bool   `json:"heavy"`
			}
			type result struct {
				Messages []struct {
					Table string `json:"table"`
					Type  string `json:"type"`
					Text  string `json:"text"`
				} `json:"messages"`
				DurationMS int64 `json:"duration_ms"`
			}
			run := func(sess sess, op, confirm string) (resp, preview) {
				t.Helper()
				body := map[string]any{"database": "sample", "schema": schema, "table": table, "operation": op}
				var p preview
				r := e.do("POST", base+"/preview", body, sess)
				if r.Code != http.StatusOK {
					return r, p
				}
				r.json(&p)
				body["fingerprint"], body["confirm"], body["query_id"] = p.Fingerprint, confirm, "maint-"+op
				return e.do("POST", base+"/apply", body, sess), p
			}
			expect := func(r resp, status int, code string) {
				t.Helper()
				if r.Code != status || r.code() != code {
					t.Fatalf("got %d %s, want %d %s", r.Code, r.Body.String(), status, code)
				}
			}

			// An Editor may not run maintenance; the other engine's operations
			// are refused.
			r, _ := run(editor, "analyze", "")
			expect(r, http.StatusForbidden, "forbidden")
			wrong := "optimize"
			if !pg {
				wrong = "vacuum"
			}
			r, _ = run(dev, wrong, "")
			expect(r, http.StatusUnprocessableEntity, "validation_failed")

			type want struct {
				op, sql string
				heavy   bool
			}
			cases := []want{
				{"vacuum", `VACUUM "public"."it""em's"`, false},
				{"vacuum_analyze", `VACUUM (ANALYZE) "public"."it""em's"`, false},
				{"analyze", `ANALYZE "public"."it""em's"`, false},
				{"vacuum_full", `VACUUM (FULL) "public"."it""em's"`, true},
				{"reindex", `REINDEX TABLE "public"."it""em's"`, true},
				{"reindex_online", `REINDEX TABLE CONCURRENTLY "public"."it""em's"`, false},
			}
			if !pg {
				cases = []want{
					{"analyze", "ANALYZE TABLE `sample`.`it\"em's`", false},
					{"check", "CHECK TABLE `sample`.`it\"em's`", false},
					{"optimize", "OPTIMIZE TABLE `sample`.`it\"em's`", true},
					{"repair", "REPAIR TABLE `sample`.`it\"em's`", true},
				}
			}
			for _, c := range cases {
				if c.heavy {
					// On a production connection the table name is typed.
					r, _ = run(dev, c.op, "wrong")
					expect(r, http.StatusUnprocessableEntity, "confirm_name")
				}
				r, p := run(dev, c.op, table)
				if r.Code != http.StatusOK || len(p.Statements) != 1 || p.Statements[0].SQL != c.sql || p.Heavy != c.heavy || p.ConfirmRequired != c.heavy {
					t.Fatalf("%s: %d %s %+v", c.op, r.Code, r.Body.String(), p)
				}
				var res result
				r.json(&res)
				if !pg && len(res.Messages) == 0 {
					t.Fatalf("%s: MariaDB answers with messages", c.op)
				}
				if c.op == "check" && !strings.EqualFold(res.Messages[len(res.Messages)-1].Text, "OK") {
					t.Fatalf("check: %+v", res.Messages)
				}
			}
			// A schema role does not reach other schemas' tables.
			if pg {
				if _, err := s.admin.ExecContext(ctx, "CREATE SCHEMA hidden; CREATE TABLE hidden.h (id int)"); err != nil {
					t.Fatal(err)
				}
				r := e.do("POST", base+"/preview", map[string]any{"database": "sample", "schema": "hidden", "table": "h", "operation": "analyze"}, dev)
				expect(r, http.StatusNotFound, "not_found")
			}
		})
	}
}
