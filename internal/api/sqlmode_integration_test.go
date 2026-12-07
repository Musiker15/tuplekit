// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"testing"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/driver"
)

// The SQL editor reads strings the way the session does. Here the server
// or the account is set up so that a backslash in a string is an ordinary
// character; a statement that looks harmless with backslash escapes is not.
func TestSQLEditorReadsStringsLikeTheSession(t *testing.T) {
	for _, image := range testImages() {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, image)
			ctx := context.Background()
			pg := s.engine == "postgres"
			for _, q := range []string{"CREATE TABLE t (id int PRIMARY KEY, note text)", "INSERT INTO t VALUES (1, 'a'), (2, 'b'), (3, 'c')"} {
				if _, err := s.admin.ExecContext(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			if pg {
				// PostgreSQL 19 no longer reads strings any other way.
				if _, err := s.admin.ExecContext(ctx, "ALTER ROLE app SET standard_conforming_strings = off"); err != nil {
					if strings.Contains(err.Error(), "0A000") {
						t.Skip("this version always uses standard strings")
					}
					t.Fatal(err)
				}
			} else {
				root, err := sql.Open("mysql", "root:app-pw@tcp("+s.host+":"+strconv.Itoa(s.port)+")/")
				if err != nil {
					t.Fatal(err)
				}
				defer root.Close()
				if _, err := root.ExecContext(ctx, "SET GLOBAL sql_mode = CONCAT(@@GLOBAL.sql_mode, ',NO_BACKSLASH_ESCAPES')"); err != nil {
					t.Fatal(err)
				}
			}

			e := newEnv(t)
			e.cfg.Connections.AllowedHosts = append(e.cfg.Connections.AllowedHosts, s.host)
			e.a.allow, _ = driver.NewAllowList(e.cfg.Connections.AllowedHosts)
			admin := e.session(e.user("ann", authz.Admin), true, true)
			var conn connectionView
			e.do("POST", "/connections", map[string]any{"name": "srv", "engine": s.engine, "host": s.host, "port": s.port,
				"database": "sample", "tls_mode": "disable", "username": "app", "password": "app-pw"}, admin).json(&conn)
			scope, schema := "", ""
			if pg {
				scope, schema = "sample", "public"
			}
			viewer := e.session(e.scopedUser("vic", authz.Viewer, conn.ID, scope, ""), true, false)
			run := func(sess sess, sql string) resp {
				return e.do("POST", "/connections/"+conn.ID+"/sql", map[string]any{"database": "sample", "schema": schema, "sql": sql}, sess)
			}

			// The WHERE sits inside the string, so the change touches every row.
			unbounded := `UPDATE t SET note = 'x\' WHERE 1=0 --'`
			if !pg {
				unbounded = `UPDATE t SET note = 'x\' , note = ' WHERE 1=0 '`
			}
			if r := run(admin, unbounded); r.code() != "confirm_unbounded" {
				t.Fatalf("%s: %d %s", unbounded, r.Code, r.Body.String())
			}
			if !pg {
				// The OUTFILE is outside the string here.
				if r := run(viewer, `SELECT '\' INTO OUTFILE '/tmp/tk-mode'`); r.code() != "statement_not_allowed" && r.code() != "server_statement_not_allowed" {
					t.Fatalf("outfile: %d %s", r.Code, r.Body.String())
				}
				// A plain string with a backslash still reads.
				var a sqlAnswer
				if r := run(viewer, `SELECT 'a\'`); r.Code != 200 {
					t.Fatalf("backslash string: %d %s", r.Code, r.Body.String())
				} else if r.json(&a); len(a.Rows) != 1 || a.Rows[0][0] == nil || *a.Rows[0][0] != `a\` {
					t.Fatalf("backslash string: %+v", a)
				}
			}
		})
	}
}
