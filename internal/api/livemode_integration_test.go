// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/driver"
)

// An SQL file can change how its session reads strings in ways no text
// shows, here through set_config or a prepared statement whose text is
// put together at run time. Before a statement whose rights depend on it,
// the import checks the live session.
func TestScriptChecksTheLiveSession(t *testing.T) {
	for _, image := range testImages() {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, image)
			ctx := context.Background()
			pg := s.engine == "postgres"
			for _, q := range []string{"CREATE TABLE items (id int PRIMARY KEY, note text)", "INSERT INTO items VALUES (1, 'a'), (2, 'b'), (3, 'c')"} {
				if _, err := s.admin.ExecContext(ctx, q); err != nil {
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
			schema := ""
			if pg {
				schema = "public"
			}
			script := func(sql string) resp {
				return e.raw("POST", "/connections/"+conn.ID+"/sql/script?database=sample&schema="+schema, []byte(sql), admin)
			}
			count := func() int {
				var n int
				if err := s.admin.QueryRowContext(ctx, "SELECT count(*) FROM items").Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}

			if pg {
				// PostgreSQL 19 has no other string mode.
				probe, err := s.admin.BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				_, err = probe.ExecContext(ctx, "SET LOCAL standard_conforming_strings = off")
				_ = probe.Rollback()
				if err == nil {
					r := script("SELECT set_config('standard_' || 'conforming_strings', 'off', false);\n" +
						`DELETE FROM items RETURNING '\', ' WHERE false --';`)
					if r.code() != "confirm_unbounded" || !strings.Contains(r.Body.String(), "line 2") || count() != 3 {
						t.Fatalf("mode changed by set_config: %d %s, %d rows", r.Code, r.Body.String(), count())
					}
				}
				// A client character set other than UTF-8 reads bytes beyond
				// ASCII differently.
				r := script("SET client_encoding = 'GBK';\n" + `DELETE FROM items RETURNING E'€\', ' WHERE false --';`)
				if r.code() != "charset_unsupported" || count() != 3 {
					t.Fatalf("client encoding: %d %s, %d rows", r.Code, r.Body.String(), count())
				}
				// The file runs in one transaction and may not end it.
				if r := script("UPDATE items SET note = 'c' WHERE id = 1;\nCOMMIT;\nUPDATE items SET note = 'd' WHERE id = 1;"); r.code() != "script_unsupported" ||
					!strings.Contains(r.Body.String(), "line 2") {
					t.Fatalf("commit in a file: %d %s", r.Code, r.Body.String())
				}
				// One statement per call: a second one in the same text is
				// refused by the server, also where the classifier saw one.
				pgd, _ := driver.Get(driver.Postgres)
				d := pgd.(driver.SingleStatementExecer)
				c, err := s.admin.Conn(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = c.Close() }()
				if _, err := d.ExecOne(ctx, c, "UPDATE items SET note = 'x'; DROP TABLE items"); err == nil || count() != 3 {
					t.Fatalf("two statements in one call: %v, %d rows", err, count())
				}
				// The path the SQL editor and the import take.
				if _, err := execStatement(ctx, pgd, c, c, "UPDATE items SET note = 'x'; DROP TABLE items"); err == nil || count() != 3 {
					t.Fatalf("two statements through execStatement: %v, %d rows", err, count())
				}
				if n, err := d.ExecOne(ctx, c, "UPDATE items SET note = 'y' WHERE id = 1"); err != nil || n != 1 {
					t.Fatalf("one statement: %d %v", n, err)
				}
				return
			}
			// One statement per call on MariaDB too: its connections run
			// without multi-statements.
			md, _ := driver.Get(driver.MariaDB)
			mdb, err := md.Open(driver.Params{Host: s.host, Port: s.port, Database: "sample", Username: "app",
				Password: "app-pw", TLS: driver.TLSDisable, Timeout: 10 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = mdb.Close() }()
			mc, err := mdb.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = mc.Close() }()
			if _, err := execStatement(ctx, md, mc, mc, "UPDATE items SET note = 'x'; DROP TABLE items"); err == nil || count() != 3 {
				t.Fatalf("two statements through execStatement: %v, %d rows", err, count())
			}
			r := script("SET @q = CONCAT('SET sql', '_mode = ''NO_BACKSLASH_ESCAPES''');\nPREPARE s FROM @q;\nEXECUTE s;\n" +
				`DELETE FROM items ORDER BY '\', ' WHERE 1=0 -- ';`)
			if r.code() != "script_partly_applied" || !strings.Contains(r.Body.String(), "without WHERE") || count() != 3 {
				t.Fatalf("mode changed by a prepared statement: %d %s, %d rows", r.Code, r.Body.String(), count())
			}
			// swe7 reads { and } as letters, so WHERE{x} is an alias there.
			r = script("SET NAMES swe7;\nUPDATE items WHERE{x} SET note = 'z';")
			var changed int
			if err := s.admin.QueryRowContext(ctx, "SELECT count(*) FROM items WHERE note = 'z'").Scan(&changed); err != nil {
				t.Fatal(err)
			}
			if r.Code == http.StatusOK || !strings.Contains(r.Body.String(), "UTF-8") || changed != 0 {
				t.Fatalf("swe7: %d %s, %d rows changed", r.Code, r.Body.String(), changed)
			}
			r = script("SET NAMES gbk;\n" + `DELETE FROM items ORDER BY '€\', ' WHERE 1=0 -- ';`)
			if r.Code == http.StatusOK || !strings.Contains(r.Body.String(), "UTF-8") || count() != 3 {
				t.Fatalf("client character set: %d %s, %d rows", r.Code, r.Body.String(), count())
			}
		})
	}
}
