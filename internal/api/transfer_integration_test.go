// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/driver"
)

// raw sends a request with a body that is not JSON.
func (e *env) raw(method, path string, body []byte, s sess) resp {
	e.t.Helper()
	r := httptest.NewRequest(method, path, bytes.NewReader(body))
	r.RemoteAddr = "192.0.2.1:5555"
	r.Header.Set("Content-Type", "application/octet-stream")
	r.Header.Set("Origin", testOrigin)
	r.AddCookie(&http.Cookie{Name: SessionCookie, Value: s.token})
	r.Header.Set("X-CSRF-Token", s.csrf)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	return resp{rec, e.t}
}

func TestImportExportAgainstRealServers(t *testing.T) {
	for _, image := range testImages() {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, image)
			ctx := context.Background()
			pg := s.engine == "postgres"
			ddl := map[bool][]string{
				true: {
					`CREATE TABLE items (id int PRIMARY KEY, note text, amount numeric(10,2), raw bytea, doc jsonb, active boolean)`,
					`INSERT INTO items VALUES (1, 'it''s, "quoted"' || chr(10) || 'line', 1.50, '\x00ff', '{"a": [1]}', true),
						(2, '', NULL, NULL, NULL, false), (3, NULL, 0, '\x', 'null', NULL)`,
				},
				false: {
					"CREATE TABLE items (id int PRIMARY KEY, note text, amount decimal(10,2), raw blob, doc json, active boolean)",
					"INSERT INTO items VALUES (1, CONCAT('it''s, \"quoted\"', CHAR(10), 'line'), 1.50, x'00ff', '{\"a\": [1]}', true)," +
						" (2, '', NULL, NULL, NULL, false), (3, NULL, 0, x'', 'null', NULL)",
				},
			}[pg]
			for _, q := range ddl {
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
			// On MariaDB the SQL editor needs a role on the whole connection.
			viewerScope := "sample"
			if !pg {
				viewerScope = ""
			}
			viewer := e.session(e.scopedUser("vic", authz.Viewer, conn.ID, viewerScope, ""), true, false)
			schema := ""
			if pg {
				schema = "public"
			}
			target := func(table string) string {
				v := url.Values{"database": {"sample"}, "schema": {schema}, "table": {table}}
				return v.Encode()
			}
			base := "/connections/" + conn.ID
			// snapshot reads the table the way the export does, for comparing.
			snapshot := func(table string) string {
				t.Helper()
				r := e.do("GET", base+"/export?format=json&"+target(table), nil, admin)
				if r.Code != http.StatusOK {
					t.Fatalf("export %s: %d %s", table, r.Code, r.Body.String())
				}
				return r.Body.String()
			}
			clone := func(name string) {
				t.Helper()
				q := "CREATE TABLE " + name + " AS SELECT * FROM items WHERE 1 = 0"
				if _, err := s.admin.ExecContext(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			original := snapshot("items")
			var rows []map[string]*string
			if err := json.Unmarshal([]byte(original), &rows); err != nil || len(rows) != 3 {
				t.Fatalf("json export: %v %s", err, original)
			}
			if *rows[1]["note"] != "" || rows[2]["note"] != nil || !strings.Contains(*rows[0]["note"], "\n") {
				t.Fatalf("NULL and empty text must stay apart: %s", original)
			}

			// CSV: export, then import into a copy; the copy reads the same.
			csv := e.do("GET", base+"/export?format=csv&delimiter=semicolon&"+target("items"), nil, viewer)
			if csv.Code != http.StatusOK || !strings.HasPrefix(csv.Body.String(), "id;note;amount;raw;doc;active\r\n") ||
				!strings.Contains(csv.Header().Get("Content-Disposition"), `filename="items.csv"`) {
				t.Fatalf("csv export: %d %q %v", csv.Code, csv.Body.String(), csv.Header())
			}
			clone("from_csv")
			if r := e.raw("POST", base+"/import?format=csv&delimiter=semicolon&"+target("from_csv"), csv.Body.Bytes(), admin); r.Code != http.StatusOK {
				t.Fatalf("csv import: %d %s", r.Code, r.Body.String())
			}
			if got := snapshot("from_csv"); got != original {
				t.Fatalf("csv round trip\n got %s\nwant %s", got, original)
			}

			// JSON the same way.
			clone("from_json")
			if r := e.raw("POST", base+"/import?format=json&"+target("from_json"), []byte(original), admin); r.Code != http.StatusOK {
				t.Fatalf("json import: %d %s", r.Code, r.Body.String())
			}
			if got := snapshot("from_json"); got != original {
				t.Fatalf("json round trip\n got %s\nwant %s", got, original)
			}

			// SQL: export, empty the table, run the file, same rows again.
			sqlFile := e.do("GET", base+"/export?format=sql&"+target("items"), nil, admin).Body.Bytes()
			if _, err := s.admin.ExecContext(ctx, "DELETE FROM items"); err != nil {
				t.Fatal(err)
			}
			var res struct {
				Statements int `json:"statements"`
				Executed   int `json:"executed"`
			}
			r := e.raw("POST", base+"/sql/script?database=sample&schema="+schema, sqlFile, admin)
			if r.Code != http.StatusOK {
				t.Fatalf("sql file: %d %s", r.Code, r.Body.String())
			}
			r.json(&res)
			if res.Statements != 3 || snapshot("items") != original {
				t.Fatalf("sql round trip: %+v %s", res, snapshot("items"))
			}

			// Errors: a malformed file names its line; a failing batch saves nothing.
			if r := e.raw("POST", base+"/import?format=csv&"+target("from_csv"), []byte("id,note\n4,\"open"), admin); r.code() != "import_invalid" ||
				!strings.Contains(r.Body.String(), "line 2") {
				t.Fatalf("malformed csv: %d %s", r.Code, r.Body.String())
			}
			// More than one batch of good rows first, so a missing transaction would show.
			var many strings.Builder
			many.WriteString("id,note\n")
			for i := 100; i < 700; i++ {
				many.WriteString(strconv.Itoa(i) + ",a\n")
			}
			many.WriteString("not-a-number,b\n")
			if r := e.raw("POST", base+"/import?format=csv&"+target("from_csv"), []byte(many.String()), admin); r.code() != "database_error" {
				t.Fatalf("failing import: %d %s", r.Code, r.Body.String())
			}
			if got := snapshot("from_csv"); got != original {
				t.Fatalf("a failed import must save nothing: %s", got)
			}
			if r := e.raw("POST", base+"/import?format=csv&"+target("from_csv"), []byte("nope\n1"), admin); r.code() != "unknown_column" {
				t.Fatalf("unknown column: %d %s", r.Code, r.Body.String())
			}

			// Rights: a Viewer may export but not import, and runs only reads.
			if r := e.raw("POST", base+"/import?format=csv&"+target("from_csv"), []byte("id\n9"), viewer); r.Code != http.StatusForbidden {
				t.Fatalf("viewer import: %d %s", r.Code, r.Body.String())
			}
			if r := e.raw("POST", base+"/sql/script?database=sample&schema="+schema, []byte("SELECT 1;\nINSERT INTO items (id) VALUES (9);"), viewer); r.code() != "statement_not_allowed" ||
				!strings.Contains(r.Body.String(), "line 2") {
				t.Fatalf("viewer script: %d %s", r.Code, r.Body.String())
			}
			// A Developer of one PostgreSQL database may not change server
			// settings from a file either.
			if pg {
				dbDev := e.session(e.scopedUser("dora", authz.Developer, conn.ID, "sample", ""), true, false)
				if r := e.raw("POST", base+"/sql/script?database=sample&schema="+schema, []byte("SELECT 1;\nALTER SYSTEM SET work_mem = '1MB';"), dbDev); r.code() != "server_statement_not_allowed" ||
					!strings.Contains(r.Body.String(), "line 2") {
					t.Fatalf("server statement in a script: %d %s", r.Code, r.Body.String())
				}
			}
			// UPDATE without WHERE needs the confirmation before anything runs.
			script := []byte("INSERT INTO items (id) VALUES (20);\nDELETE FROM items;")
			if r := e.raw("POST", base+"/sql/script?database=sample&schema="+schema, script, admin); r.code() != "confirm_unbounded" {
				t.Fatalf("unbounded script: %d %s", r.Code, r.Body.String())
			}
			if snapshot("items") != original {
				t.Fatal("a refused file must not run any statement")
			}
			// After a statement that changes how the session reads strings,
			// the file is read that way: here the WHERE is inside a string.
			modeScript := `SET standard_conforming_strings = off;
UPDATE items SET note = 'x\' WHERE 1=0 --';`
			if !pg {
				modeScript = `SET sql_mode = 'NO_BACKSLASH_ESCAPES';
UPDATE items SET note = 'x\' , note = ' WHERE 1=0 ';`
			}
			if r := e.raw("POST", base+"/sql/script?database=sample&schema="+schema, []byte(modeScript), admin); r.code() != "confirm_unbounded" ||
				!strings.Contains(r.Body.String(), "line 2") {
				t.Fatalf("script that changes the string mode: %d %s", r.Code, r.Body.String())
			}
			if pg {
				// PostgreSQL runs the file in one transaction.
				bad := []byte("INSERT INTO items (id) VALUES (30);\nINSERT INTO nope VALUES (1);")
				if r := e.raw("POST", base+"/sql/script?database=sample&schema="+schema, bad, admin); r.code() != "database_error" ||
					!strings.Contains(r.Body.String(), "line 2") {
					t.Fatalf("failing script: %d %s", r.Code, r.Body.String())
				}
				if snapshot("items") != original {
					t.Fatal("a failed file must be rolled back on PostgreSQL")
				}
			}
		})
	}
}
