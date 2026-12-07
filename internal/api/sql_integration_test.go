// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/sqlgen"
)

type sqlAnswer struct {
	Kind      string      `json:"kind"`
	Columns   []sqlColumn `json:"columns"`
	Rows      [][]*string `json:"rows"`
	HasMore   bool        `json:"has_more"`
	Affected  *int64      `json:"affected"`
	DryRun    bool        `json:"dry_run"`
	Truncated [][2]int    `json:"truncated"`
}

func TestSQLEditorAgainstRealServers(t *testing.T) {
	for _, image := range testImages() {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, image)
			ctx := context.Background()
			pg := s.engine == "postgres"
			var setup []string
			if pg {
				setup = []string{
					`CREATE TABLE t (id integer PRIMARY KEY, note text, raw bytea, at date)`,
					`INSERT INTO t VALUES (1, 'one', '\x00ff', '2026-12-06'), (2, NULL, NULL, NULL), (3, 'three', NULL, NULL)`,
					`CREATE FUNCTION bump() RETURNS integer LANGUAGE sql AS 'UPDATE t SET note = ''bumped'' RETURNING 1'`,
				}
			} else {
				setup = []string{
					`CREATE TABLE t (id int PRIMARY KEY, note text, raw blob, at date)`,
					`INSERT INTO t VALUES (1, 'one', x'00ff', '2026-12-06'), (2, NULL, NULL, NULL), (3, 'three', NULL, NULL)`,
					`CREATE FUNCTION bump() RETURNS int MODIFIES SQL DATA BEGIN UPDATE t SET note = 'bumped'; RETURN 1; END`,
				}
			}
			for _, q := range setup {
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
			// On MariaDB the SQL editor needs a role on the whole connection
			// (ADR 0004).
			viewerScope := "sample"
			if !pg {
				viewerScope = ""
			}
			viewer := e.session(e.scopedUser("vic", authz.Viewer, conn.ID, viewerScope, ""), true, false)
			schema := ""
			if pg {
				schema = "public"
			}
			run := func(sess sess, sql string, extra map[string]any) resp {
				body := map[string]any{"database": "sample", "schema": schema, "sql": sql}
				for k, v := range extra {
					body[k] = v
				}
				return e.do("POST", "/connections/"+conn.ID+"/sql", body, sess)
			}
			ok := func(r resp) sqlAnswer {
				t.Helper()
				if r.Code != http.StatusOK {
					t.Fatalf("got %d %s", r.Code, r.Body.String())
				}
				var a sqlAnswer
				r.json(&a)
				return a
			}
			note := func(id int) string {
				var n *string
				if err := s.admin.QueryRowContext(ctx, "SELECT note FROM t WHERE id = "+[]string{"0", "1", "2", "3", "4", "5", "6"}[id]).Scan(&n); err != nil {
					return "<gone>"
				}
				if n == nil {
					return "<null>"
				}
				return *n
			}

			// Query plans: EXPLAIN in JSON comes back whole, and a measured
			// DELETE without WHERE asks first.
			explain := "EXPLAIN (FORMAT JSON) SELECT * FROM t a JOIN t b ON a.id = b.id JOIN t c ON c.id = b.id JOIN t d ON d.id = c.id"
			if !pg {
				explain = "EXPLAIN FORMAT=JSON SELECT * FROM t a JOIN t b ON a.id = b.id JOIN t c ON c.id = b.id JOIN t d ON d.id = c.id"
			}
			if a := ok(run(admin, explain, nil)); len(a.Rows) != 1 || a.Rows[0][0] == nil || !json.Valid([]byte(*a.Rows[0][0])) {
				t.Fatalf("plan: %+v", a)
			}
			// A plan longer than a cell may be stays whole.
			parts := make([]string, 40)
			for i := range parts {
				parts[i] = "SELECT id, note FROM t WHERE id = " + strconv.Itoa(i)
			}
			big := "EXPLAIN (FORMAT JSON) " + strings.Join(parts, " UNION ALL ")
			if !pg {
				big = "EXPLAIN FORMAT=JSON " + strings.Join(parts, " UNION ALL ")
			}
			if a := ok(run(admin, big, nil)); len(a.Rows) != 1 || len(*a.Rows[0][0]) <= sqlgen.MaxCellChars ||
				!json.Valid([]byte(*a.Rows[0][0])) || len(a.Truncated) != 0 {
				t.Fatalf("long plan: %d characters, truncated %v", len(*a.Rows[0][0]), a.Truncated)
			}
			measure := "EXPLAIN (FORMAT JSON, ANALYZE) DELETE FROM t"
			if !pg {
				measure = "ANALYZE FORMAT=JSON DELETE FROM t"
			}
			if r := run(admin, measure, map[string]any{"dry_run": true}); r.code() != "confirm_unbounded" {
				t.Fatalf("measured delete without WHERE: %d %s", r.Code, r.Body.String())
			}
			// Both servers read U+00A0 as part of an identifier, so
			// " where" is an alias and the change touches every row.
			nbsp := "UPDATE t  where SET id = id + 10"
			if r := run(admin, nbsp, nil); r.code() != "confirm_unbounded" {
				t.Fatalf("alias after U+00A0: %d %s", r.Code, r.Body.String())
			}
			if a := ok(run(admin, nbsp, map[string]any{"confirm_unbounded": true, "dry_run": true})); a.Affected == nil || *a.Affected != 3 {
				t.Fatalf("alias after U+00A0, rows: %+v", a)
			}
			if !pg {
				// EXPLAIN of a change runs rolled back, not read-only, so
				// MariaDB answers instead of refusing.
				if a := ok(run(admin, "EXPLAIN FORMAT=JSON DELETE FROM t WHERE id = 1", nil)); len(a.Rows) != 1 {
					t.Fatalf("explain delete: %+v", a)
				}
				if note(1) == "<gone>" {
					t.Fatal("EXPLAIN deleted a row")
				}
				// ANALYZE TABLES is a structure change, also for a Viewer.
				if r := run(viewer, "ANALYZE TABLES t PERSISTENT FOR ALL", nil); r.code() != "statement_not_allowed" {
					t.Fatalf("analyze tables: %d %s", r.Code, r.Body.String())
				}
				// A versioned comment that an older server skips must not
				// make a write look like a read.
				if r := run(viewer, "/*!999999 SELECT */ DELETE FROM t WHERE id = 1", nil); r.code() != "statement_not_allowed" {
					t.Fatalf("versioned comment: %d %s", r.Code, r.Body.String())
				}
				// The server skips one nested comment inside a skipped
				// versioned comment and runs what follows it.
				refused := func(r resp) bool {
					return r.code() == "statement_not_allowed" || r.code() == "server_statement_not_allowed"
				}
				for _, sql := range []string{
					"/*!999999 /* x */ SELECT 1 */ DROP TABLE t",
					"/*M!999999 /* x */ SELECT 1 */ DROP TABLE t",
					"/*!999999 /* x */ SELECT 1 */ SET GLOBAL max_connections = 77",
					"SELECT * FROM t WHERE id = 1--1 INTO OUTFILE '/tmp/tk-outfile'",
				} {
					if r := run(viewer, sql, nil); !refused(r) {
						t.Fatalf("%s: %d %s", sql, r.Code, r.Body.String())
					}
				}
				var maxConn int
				if err := s.admin.QueryRowContext(ctx, "SELECT @@global.max_connections").Scan(&maxConn); err != nil || maxConn == 77 || note(1) == "<gone>" {
					t.Fatalf("a nested comment got through: max_connections %d, row %s, %v", maxConn, note(1), err)
				}
				// Both changes touch every row, so they ask first.
				for _, sql := range []string{
					"UPDATE t SET note = 'x' /*!999999 /* x */ WHERE id = 1 */",
					"UPDATE t 1where SET note = 'x'",
				} {
					if r := run(admin, sql, nil); r.code() != "confirm_unbounded" {
						t.Fatalf("%s: %d %s", sql, r.Code, r.Body.String())
					}
				}
				// A string function named like a change still shows its plan.
				if a := ok(run(viewer, "EXPLAIN FORMAT=JSON SELECT REPLACE(note, 'o', '0'), INSERT(note, 1, 1, 'x') FROM t", nil)); a.Kind != "read" {
					t.Fatalf("explain with string functions: %+v", a)
				}
			}

			// Reading: text values, NULL, binary as hex, dates without time.
			if !pg {
				dbOnly := e.session(e.scopedUser("dora", authz.Developer, conn.ID, "sample", ""), true, false)
				if r := run(dbOnly, "SELECT 1", nil); r.Code != http.StatusForbidden || r.code() != "editor_needs_connection_role" {
					t.Fatalf("database role on MariaDB: %d %s", r.Code, r.Body.String())
				}
			}
			a := ok(run(viewer, "SELECT id, note, raw, at FROM t ORDER BY id", nil))
			if a.Kind != "read" || len(a.Rows) != 3 || a.Columns[0].Name != "id" {
				t.Fatalf("read: %+v", a)
			}
			wantHex := `\x00ff`
			if !pg {
				wantHex = "0x00FF"
			}
			if *a.Rows[0][1] != "one" || *a.Rows[0][2] != wantHex || *a.Rows[0][3] != "2026-12-06" || a.Rows[1][1] != nil {
				t.Fatalf("values: %q %q %q %v", *a.Rows[0][1], *a.Rows[0][2], *a.Rows[0][3], a.Rows[1][1])
			}
			if a = ok(run(viewer, "SELECT id FROM t ORDER BY id", map[string]any{"limit": 2})); len(a.Rows) != 2 || !a.HasMore {
				t.Fatalf("limit: %+v", a)
			}

			// The database itself refuses writes in a read: a function that
			// updates rows passes the keyword check but not the server.
			if r := run(viewer, "SELECT bump()", nil); r.Code != http.StatusBadGateway {
				t.Fatalf("write through a function: %d %s", r.Code, r.Body.String())
			}
			if note(1) != "one" {
				t.Fatalf("the read-only transaction let a write through: %s", note(1))
			}

			// Writing reports affected rows.
			if a = ok(run(admin, "UPDATE t SET note = 'uno' WHERE id = 1", nil)); a.Kind != "write" || a.Affected == nil || *a.Affected != 1 {
				t.Fatalf("update: %+v", a)
			}
			// A write that returns more rows than the limit still commits completely.
			a = ok(run(admin, "INSERT INTO t (id, note) VALUES (4, 'a'), (5, 'b'), (6, 'c') RETURNING id", map[string]any{"limit": 1}))
			if len(a.Rows) != 1 || !a.HasMore || note(6) != "c" {
				t.Fatalf("insert returning: %+v, row 6 %s", a, note(6))
			}

			// Dry run: the change is reported and rolled back.
			if a = ok(run(admin, "DELETE FROM t WHERE id = 2", map[string]any{"dry_run": true})); !a.DryRun || a.Affected == nil || *a.Affected != 1 {
				t.Fatalf("dry run: %+v", a)
			}
			if note(2) != "<null>" {
				t.Fatalf("the dry run deleted the row: %s", note(2))
			}
			if pg {
				ok(run(admin, "CREATE TABLE dry (x int)", map[string]any{"dry_run": true}))
				if r := run(admin, "SELECT * FROM dry", nil); r.Code != http.StatusBadGateway {
					t.Fatalf("the dry run kept the table: %d %s", r.Code, r.Body.String())
				}
			}

			// Unbounded changes need a confirmation.
			if r := run(admin, "UPDATE t SET note = 'all'", nil); r.code() != "confirm_unbounded" {
				t.Fatalf("unbounded: %d %s", r.Code, r.Body.String())
			}
			if a = ok(run(admin, "UPDATE t SET note = 'all'", map[string]any{"confirm_unbounded": true})); *a.Affected != 6 {
				t.Fatalf("confirmed unbounded: %+v", a)
			}

			// Session state never survives a statement: the connection is discarded.
			temp := "CREATE TEMPORARY TABLE tmp1 (x int)"
			ok(run(admin, temp, nil))
			if r := run(admin, "SELECT * FROM tmp1", nil); r.Code != http.StatusBadGateway {
				t.Fatalf("a temporary table survived: %d %s", r.Code, r.Body.String())
			}

			// The timeout stops long statements.
			slow := "SELECT pg_sleep(20)"
			if !pg {
				slow = "SELECT sum(seq % 7) FROM seq_1_to_100000000000"
			}
			start := time.Now()
			if r := run(admin, slow, map[string]any{"timeout_seconds": 1}); r.Code == http.StatusOK {
				t.Fatalf("timeout: %d %s", r.Code, r.Body.String())
			}
			if d := time.Since(start); d > 8*time.Second {
				t.Fatalf("the timeout took %s", d)
			}

			// Cancelling stops the statement on the server, too.
			done := make(chan resp, 1)
			go func() { done <- run(admin, slow, map[string]any{"query_id": "slow-1", "timeout_seconds": 120}) }()
			cancelled := false
			for i := 0; i < 100 && !cancelled; i++ {
				time.Sleep(100 * time.Millisecond)
				cancelled = e.do("POST", "/sql/cancel", map[string]any{"query_id": "slow-1"}, admin).Code == http.StatusNoContent
			}
			if !cancelled {
				t.Fatal("the running statement was never registered")
			}
			select {
			case r := <-done:
				if r.code() != "query_cancelled" {
					t.Fatalf("cancel: %d %s", r.Code, r.Body.String())
				}
			case <-time.After(15 * time.Second):
				t.Fatal("the statement did not stop")
			}
			active := "SELECT count(*) FROM pg_stat_activity WHERE state = 'active' AND query LIKE 'SELECT pg_sleep%'"
			if !pg {
				active = "SELECT count(*) FROM information_schema.PROCESSLIST WHERE INFO LIKE 'SELECT sum(seq%'"
			}
			var left int
			for i := 0; i < 50; i++ {
				if err := s.admin.QueryRowContext(ctx, active).Scan(&left); err != nil {
					t.Fatal(err)
				}
				if left == 0 {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if left != 0 {
				t.Fatal("the statement still runs on the server after cancelling")
			}

			// The default schema and the database come from the server, with
			// their exact names.
			if pg {
				for _, q := range []string{`CREATE SCHEMA "Odd ""s"", x"`, `CREATE TABLE "Odd ""s"", x".inside (v int)`, `INSERT INTO "Odd ""s"", x".inside VALUES (42)`} {
					if _, err := s.admin.ExecContext(ctx, q); err != nil {
						t.Fatal(err)
					}
				}
				r := e.do("POST", "/connections/"+conn.ID+"/sql", map[string]any{"database": "sample", "schema": `Odd "s", x`, "sql": "SELECT v FROM inside"}, admin)
				if a := ok(r); len(a.Rows) != 1 || *a.Rows[0][0] != "42" {
					t.Fatalf("search path: %+v", a)
				}
			} else {
				r := e.do("POST", "/connections/"+conn.ID+"/sql", map[string]any{"database": "SAMPLE", "sql": "SELECT 1"}, admin)
				if r.Code != http.StatusNotFound {
					t.Fatalf("a database name in another case: %d %s", r.Code, r.Body.String())
				}
			}

			// Completion lists tables and columns.
			var comp struct {
				Tables []driver.TableColumns `json:"tables"`
			}
			e.do("GET", "/connections/"+conn.ID+"/completion?database=sample&schema="+schema, nil, viewer).json(&comp)
			found := false
			for _, tc := range comp.Tables {
				if tc.Name == "t" && len(tc.Columns) == 4 && tc.Columns[0] == "id" {
					found = true
				}
			}
			if !found {
				t.Fatalf("completion: %+v", comp.Tables)
			}

			// Every run lands in the history of its user.
			var hist []data.HistoryEntry
			e.do("GET", "/sql/history?connection_id="+conn.ID, nil, admin).json(&hist)
			statuses := map[string]int{}
			for _, h := range hist {
				statuses[h.Status]++
			}
			if len(hist) < 8 || statuses["cancelled"] != 1 || statuses["dry_run"] < 1 || statuses["error"] < 1 {
				t.Fatalf("history: %d entries, statuses %v", len(hist), statuses)
			}
		})
	}
}
