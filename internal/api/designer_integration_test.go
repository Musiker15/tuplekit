// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"database/sql"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"

	"github.com/Musiker15/tuplekit/internal/auth"
	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestTableDesignerAgainstRealServers(t *testing.T) {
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
			if pg {
				schema = "public"
			}
			editor := e.session(e.scopedUser("eddie", authz.Editor, conn.ID, "", ""), true, false)

			// change previews and applies a change and returns the apply answer.
			change := func(sess sess, table string, ch map[string]any, confirm string) resp {
				t.Helper()
				body := map[string]any{"database": "sample", "schema": schema, "table": table, "change": ch}
				r := e.do("POST", base+"/ddl/preview", body, sess)
				if r.Code != http.StatusOK {
					return r
				}
				var p struct {
					Fingerprint string `json:"fingerprint"`
				}
				r.json(&p)
				body["fingerprint"], body["confirm"] = p.Fingerprint, confirm
				return e.do("POST", base+"/ddl/apply", body, sess)
			}
			must := func(r resp) {
				t.Helper()
				if r.Code != http.StatusOK {
					t.Fatalf("got %d %s", r.Code, r.Body.String())
				}
			}
			structure := func(table string) driver.Structure {
				t.Helper()
				var out struct {
					Structure driver.Structure `json:"structure"`
				}
				r := e.do("GET", base+"/structure?database=sample&schema="+schema+"&table="+table, nil, admin)
				if r.Code != http.StatusOK {
					t.Fatalf("structure: %d %s", r.Code, r.Body.String())
				}
				r.json(&out)
				return out.Structure
			}
			action := func(a map[string]any) map[string]any { return map[string]any{"actions": []any{a}} }
			col := func(name, typ string, nullable bool) map[string]any {
				return map[string]any{"name": name, "type": typ, "nullable": nullable, "default": map[string]any{"kind": "none"}, "comment": ""}
			}

			// An Editor may not change the structure.
			if r := change(editor, "", map[string]any{"create": map[string]any{"name": "x", "columns": []any{col("id", "int", false)}}}, ""); r.Code != http.StatusForbidden {
				t.Fatalf("editor: %d %s", r.Code, r.Body.String())
			}

			// Create two tables with an awkward name and a comment with quotes.
			must(change(admin, "", map[string]any{"create": map[string]any{
				"name": "Kun'de", "comment": `It's a \ table`, "primary_key": []string{"id"},
				"columns": []any{
					map[string]any{"name": "id", "type": "int", "nullable": false, "identity": true, "default": map[string]any{"kind": "none"}, "comment": "Key"},
					map[string]any{"name": "name", "type": "varchar(100)", "nullable": false, "default": map[string]any{"kind": "value", "value": "it's"}, "comment": ""},
				},
			}}, ""))
			must(change(admin, "", map[string]any{"create": map[string]any{
				"name": "orders", "primary_key": []string{"id"},
				"columns": []any{col("id", "int", false), col("kunde", "int", true)},
			}}, ""))
			st := structure("Kun'de")
			if st.Comment != `It's a \ table` || len(st.Columns) != 2 || !st.Columns[0].Identity || st.PrimaryKey == nil {
				t.Fatalf("created: %+v", st)
			}

			// Names and types are quoted and checked by the server.
			odd := "na`me\"x'"
			must(change(admin, "Kun'de", action(map[string]any{"kind": "add_column", "column": map[string]any{
				"name": odd, "type": "varchar(20)", "nullable": true, "default": map[string]any{"kind": "value", "value": `a'b\c`}, "comment": `x'\y`}}), ""))
			var oddCol *driver.Column
			for _, c := range structure("Kun'de").Columns {
				if c.Name == odd {
					oddCol = &c
				}
			}
			if oddCol == nil || oddCol.Comment != `x'\y` {
				t.Fatalf("column with an odd name: %+v", oddCol)
			}
			if got := defaultOf(t, s, pg, "Kun'de", odd); got != `a'b\c` {
				t.Fatalf("default value came back as %q", got)
			}
			// Unknown types, malformed names and impossible sizes are all refused
			// as an invalid type, not as a server error.
			badTypes := []string{"nosuchtype", "int evil"}
			if pg {
				// Valid on MariaDB, refused by PostgreSQL with an error, not NULL.
				badTypes = append(badTypes, "varchar(0)", "int(5)")
			}
			for _, typ := range badTypes {
				if r := change(admin, "Kun'de", action(map[string]any{"kind": "add_column", "column": map[string]any{
					"name": "bad", "type": typ, "nullable": true, "default": map[string]any{"kind": "none"}, "comment": ""}}), ""); r.Code != http.StatusUnprocessableEntity || r.code() != "invalid_type" {
					t.Fatalf("type %q: %d %s", typ, r.Code, r.Body.String())
				}
			}
			must(change(admin, "Kun'de", action(map[string]any{"kind": "drop_column", "name": odd}), "Kun'de"))

			// Add, change and index columns.
			must(change(admin, "Kun'de", action(map[string]any{"kind": "add_column", "column": map[string]any{
				"name": "seen", "type": "timestamp", "nullable": true, "default": map[string]any{"kind": "expression", "value": "current_timestamp"}, "comment": "Last visit"}}), ""))
			must(change(admin, "Kun'de", action(map[string]any{"kind": "alter_column", "name": "name", "column": map[string]any{
				"name": "full_name", "type": "varchar(200)", "nullable": true, "default": map[string]any{"kind": "keep"}, "comment": "Name"}}), ""))
			must(change(admin, "Kun'de", map[string]any{"actions": []any{
				map[string]any{"kind": "add_unique", "columns": []string{"full_name"}},
				map[string]any{"kind": "add_check", "name": "name_not_empty", "conditions": []any{
					map[string]any{"column": "full_name", "op": "ne", "value": ""}}},
				map[string]any{"kind": "create_index", "name": "seen_idx", "columns": []string{"seen"}},
				map[string]any{"kind": "set_comment", "comment": "Customers"},
			}}, ""))
			st = structure("Kun'de")
			var full driver.Column
			for _, c := range st.Columns {
				if c.Name == "full_name" {
					full = c
				}
			}
			if !strings.Contains(full.Type, "200") || !full.Nullable || full.Comment != "Name" || !full.HasDefault {
				t.Fatalf("altered column: %+v", full)
			}
			if len(st.Uniques) != 1 || len(st.Checks) == 0 || st.Comment != "Customers" {
				t.Fatalf("constraints: %+v", st)
			}
			// The check really holds.
			if _, err := s.admin.ExecContext(ctx, insertSQL(pg, "Kun'de", "id, full_name", "100, ''")); err == nil {
				t.Fatal("the check constraint does not hold")
			}

			// A foreign key to the other table, then drop it again.
			must(change(admin, "orders", action(map[string]any{"kind": "add_foreign_key", "foreign_key": map[string]any{
				"name": "orders_kunde_fk", "columns": []string{"kunde"}, "ref_schema": refSchema(pg), "ref_table": "Kun'de",
				"ref_columns": []string{"id"}, "on_delete": "cascade"}}), ""))
			if fks := structure("orders").ForeignKeys; len(fks) != 1 || fks[0].OnDelete != driver.RefCascade || fks[0].RefTable != "Kun'de" {
				t.Fatalf("foreign key: %+v", fks)
			}
			if r := change(admin, "orders", action(map[string]any{"kind": "add_foreign_key", "foreign_key": map[string]any{
				"columns": []string{"kunde"}, "ref_table": "nope", "ref_columns": []string{"id"}}}), ""); r.code() != "unknown_ref_table" {
				t.Fatalf("unknown referenced table: %d %s", r.Code, r.Body.String())
			}
			// A foreign key holds back changes in the referenced table, so
			// seeing it is not enough: a Developer of this schema needs the
			// Editor role on the other one (on MariaDB: database).
			if pg {
				for _, q := range []string{"CREATE SCHEMA ro", "CREATE TABLE ro.r (id int PRIMARY KEY)"} {
					if _, err := s.admin.ExecContext(ctx, q); err != nil {
						t.Fatalf("%s: %v", q, err)
					}
				}
			} else {
				root, err := sql.Open("mysql", "root:app-pw@tcp("+net.JoinHostPort(s.host, strconv.Itoa(s.port))+")/")
				if err != nil {
					t.Fatal(err)
				}
				for _, q := range []string{"CREATE DATABASE ro", "CREATE TABLE ro.r (id int PRIMARY KEY)", "GRANT ALL ON ro.* TO 'app'@'%'"} {
					if _, err := root.ExecContext(ctx, q); err != nil {
						t.Fatalf("%s: %v", q, err)
					}
				}
				_ = root.Close()
			}
			devScope, roScope := []string{"sample", schema}, []string{"sample", "ro"}
			if !pg {
				roScope = []string{"ro", ""}
			}
			splitUser := func(name string, roRole authz.Role) sess {
				u := e.user(name)
				if err := e.st.ReplaceAssignments(ctx, u.ID, "local", []authz.Assignment{
					{ID: auth.NewID(), Role: authz.Developer, ConnectionID: conn.ID, Database: devScope[0], Schema: devScope[1]},
					{ID: auth.NewID(), Role: roRole, ConnectionID: conn.ID, Database: roScope[0], Schema: roScope[1]},
				}); err != nil {
					t.Fatal(err)
				}
				return e.session(u, true, false)
			}
			roKey := func(name string) map[string]any {
				return action(map[string]any{"kind": "add_foreign_key", "foreign_key": map[string]any{
					"name": name, "columns": []string{"kunde"}, "ref_schema": "ro", "ref_table": "r", "ref_columns": []string{"id"}}})
			}
			viewerOfRO, editorOfRO := splitUser("sven", authz.Viewer), splitUser("erin", authz.Editor)
			if r := change(viewerOfRO, "orders", roKey("orders_ro_fk"), ""); r.Code != http.StatusForbidden || r.code() != "ref_table_read_only" {
				t.Fatalf("foreign key into a read-only schema: %d %s", r.Code, r.Body.String())
			}
			must(change(editorOfRO, "orders", roKey("orders_ro_fk"), ""))
			must(change(admin, "orders", action(map[string]any{"kind": "drop_constraint", "name": "orders_ro_fk"}), ""))
			// A key into the user's own schema needs nothing more, also
			// without naming the schema.
			must(change(viewerOfRO, "orders", action(map[string]any{"kind": "add_foreign_key", "foreign_key": map[string]any{
				"name": "orders_own_fk", "columns": []string{"kunde"}, "ref_table": "Kun'de", "ref_columns": []string{"id"}}}), ""))
			must(change(admin, "orders", action(map[string]any{"kind": "drop_constraint", "name": "orders_own_fk"}), ""))
			must(change(admin, "orders", action(map[string]any{"kind": "drop_constraint", "name": "orders_kunde_fk"}), ""))
			must(change(admin, "Kun'de", action(map[string]any{"kind": "drop_index", "name": "seen_idx"}), ""))

			// Dropping a column on a production connection needs the table name.
			drop := action(map[string]any{"kind": "drop_column", "name": "seen"})
			if r := change(admin, "Kun'de", drop, ""); r.code() != "confirm_name" {
				t.Fatalf("drop without confirmation: %d %s", r.Code, r.Body.String())
			}
			must(change(admin, "Kun'de", drop, "Kun'de"))

			// Rename, then drop the table.
			var renamed struct {
				Table string `json:"table"`
			}
			r := change(admin, "Kun'de", action(map[string]any{"kind": "rename_table", "new_name": "customers"}), "")
			must(r)
			r.json(&renamed)
			if renamed.Table != "customers" || len(structure("customers").Columns) != 2 {
				t.Fatalf("rename: %+v", renamed)
			}
			must(change(admin, "orders", action(map[string]any{"kind": "drop_table"}), "orders"))
			if r := e.do("GET", base+"/structure?database=sample&schema="+schema+"&table=orders", nil, admin); r.Code != http.StatusNotFound {
				t.Fatalf("dropped table: %d", r.Code)
			}

			// A preview that no longer matches is refused.
			body := map[string]any{"database": "sample", "schema": schema, "table": "customers",
				"change": action(map[string]any{"kind": "set_comment", "comment": "x"}), "fingerprint": "stale"}
			if r := e.do("POST", base+"/ddl/apply", body, admin); r.code() != "preview_outdated" {
				t.Fatalf("stale preview: %d %s", r.Code, r.Body.String())
			}
		})
	}
}

func refSchema(pg bool) string {
	if pg {
		return "public"
	}
	return "sample"
}

func insertSQL(pg bool, table, cols, values string) string {
	if pg {
		return `INSERT INTO "` + strings.ReplaceAll(table, `"`, `""`) + `" (` + cols + `) VALUES (` + values + `)`
	}
	return "INSERT INTO `" + table + "` (" + cols + ") VALUES (" + values + ")"
}

// defaultOf inserts a row with only default values and reads one column back.
func defaultOf(t *testing.T, s server, pg bool, table, column string) string {
	t.Helper()
	ctx := context.Background()
	qt, qc := `"`+strings.ReplaceAll(table, `"`, `""`)+`"`, `"`+strings.ReplaceAll(column, `"`, `""`)+`"`
	insert := "INSERT INTO " + qt + " DEFAULT VALUES"
	if !pg {
		qt, qc = "`"+strings.ReplaceAll(table, "`", "``")+"`", "`"+strings.ReplaceAll(column, "`", "``")+"`"
		insert = "INSERT INTO " + qt + " () VALUES ()"
	}
	if _, err := s.admin.ExecContext(ctx, insert); err != nil {
		t.Fatal(err)
	}
	var v string
	if err := s.admin.QueryRowContext(ctx, "SELECT "+qc+" FROM "+qt+" WHERE "+qc+" IS NOT NULL").Scan(&v); err != nil {
		t.Fatal(err)
	}
	if _, err := s.admin.ExecContext(ctx, "DELETE FROM "+qt); err != nil {
		t.Fatal(err)
	}
	return v
}

// The server quotes text with QUOTE(), whose backslash escapes would end a
// literal early under NO_BACKSLASH_ESCAPES. The designer switches that mode
// off for its own session; this server runs with it on.
func TestDesignerWithNoBackslashEscapes(t *testing.T) {
	image := ""
	for _, i := range testImages() {
		if strings.HasPrefix(i, "mariadb") {
			image = i
		}
	}
	if image == "" {
		t.Skip("no MariaDB image in TUPLEKIT_TEST_IMAGES")
	}
	s := startServerWith(t, image, testcontainers.WithCmd("mariadbd", "--sql-mode=STRICT_TRANS_TABLES,NO_BACKSLASH_ESCAPES"))
	ctx := context.Background()
	var mode string
	if err := s.admin.QueryRowContext(ctx, "SELECT @@GLOBAL.sql_mode").Scan(&mode); err != nil || !strings.Contains(mode, "NO_BACKSLASH_ESCAPES") {
		t.Fatalf("sql_mode %q %v", mode, err)
	}
	e := newEnv(t)
	e.cfg.Connections.AllowedHosts = append(e.cfg.Connections.AllowedHosts, s.host)
	e.a.allow, _ = driver.NewAllowList(e.cfg.Connections.AllowedHosts)
	admin := e.session(e.user("ann", authz.Admin), true, true)
	var conn connectionView
	e.do("POST", "/connections", map[string]any{"name": "srv", "engine": s.engine, "host": s.host, "port": s.port,
		"database": "sample", "tls_mode": "disable", "username": "app", "password": "app-pw"}, admin).json(&conn)
	value := `it\'s, ') x \\ y`
	body := map[string]any{"database": "sample", "change": map[string]any{"create": map[string]any{
		"name": "nbe", "comment": value, "primary_key": []string{"id"},
		"columns": []any{
			map[string]any{"name": "id", "type": "int", "nullable": false, "identity": true, "default": map[string]any{"kind": "none"}, "comment": ""},
			map[string]any{"name": "note", "type": "varchar(50)", "nullable": true, "default": map[string]any{"kind": "value", "value": value}, "comment": value},
		},
	}}}
	r := e.do("POST", "/connections/"+conn.ID+"/ddl/preview", body, admin)
	if r.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", r.Code, r.Body.String())
	}
	var p struct {
		Fingerprint string `json:"fingerprint"`
	}
	r.json(&p)
	body["fingerprint"] = p.Fingerprint
	if r := e.do("POST", "/connections/"+conn.ID+"/ddl/apply", body, admin); r.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", r.Code, r.Body.String())
	}
	if got := defaultOf(t, s, false, "nbe", "note"); got != value {
		t.Fatalf("default came back as %q, want %q", got, value)
	}
	var comment, colComment string
	if err := s.admin.QueryRowContext(ctx, "SELECT TABLE_COMMENT FROM information_schema.TABLES WHERE TABLE_SCHEMA = 'sample' AND TABLE_NAME = 'nbe'").Scan(&comment); err != nil || comment != value {
		t.Fatalf("comment came back as %q %v", comment, err)
	}
	if err := s.admin.QueryRowContext(ctx, "SELECT COLUMN_COMMENT FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = 'sample' AND TABLE_NAME = 'nbe' AND COLUMN_NAME = 'note'").Scan(&colComment); err != nil || colComment != value {
		t.Fatalf("column comment came back as %q %v", colComment, err)
	}
}
