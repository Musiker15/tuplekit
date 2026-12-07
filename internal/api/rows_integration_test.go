// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/mariadb"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/driver"
)

type server struct {
	engine, host string
	port         int
	admin        *sql.DB // direct access for setup and checks
}

func startServer(t *testing.T, image string) server {
	t.Helper()
	return startServerWith(t, image)
}

// startServerWith starts a server with extra container options, for
// example MariaDB with another sql_mode.
func startServerWith(t *testing.T, image string, opts ...testcontainers.ContainerCustomizer) server {
	t.Helper()
	ctx := context.Background()
	var c testcontainers.Container
	var err error
	s := server{engine: "postgres"}
	internalPort := "5432/tcp"
	if strings.HasPrefix(image, "mariadb") {
		s.engine, internalPort = "mariadb", "3306/tcp"
		c, err = mariadb.Run(ctx, image, append([]testcontainers.ContainerCustomizer{mariadb.WithDatabase("sample"),
			mariadb.WithUsername("app"), mariadb.WithPassword("app-pw")}, opts...)...)
	} else {
		c, err = postgres.Run(ctx, image, append([]testcontainers.ContainerCustomizer{postgres.WithDatabase("sample"),
			postgres.WithUsername("app"), postgres.WithPassword("app-pw"), postgres.BasicWaitStrategies()}, opts...)...)
	}
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatal(err)
	}
	s.host, _ = c.Host(ctx)
	p, err := c.MappedPort(ctx, internalPort)
	if err != nil {
		t.Fatal(err)
	}
	s.port = int(p.Num())
	addr := net.JoinHostPort(s.host, strconv.Itoa(s.port))
	if s.engine == "postgres" {
		s.admin, err = sql.Open("pgx", "postgres://app:app-pw@"+addr+"/sample?sslmode=disable")
	} else {
		s.admin, err = sql.Open("mysql", "app:app-pw@tcp("+addr+")/sample")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.admin.Close() })
	return s
}

func TestDataTableAgainstRealServers(t *testing.T) {
	for _, image := range testImages() {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, image)
			ctx := context.Background()
			table, col := `It's "odd"`, "na`me"
			var ddl []string
			if s.engine == "postgres" {
				ddl = []string{
					`CREATE TABLE "It's ""odd""" (id integer PRIMARY KEY, "na` + "`" + `me" text, amount numeric(10,2), active boolean, born date, seen timestamptz, doc jsonb, auto integer GENERATED ALWAYS AS (id * 2) STORED)`,
					`CREATE TABLE nokey (x int)`,
				}
			} else {
				ddl = []string{
					"CREATE TABLE `It's \"odd\"` (id int PRIMARY KEY, `na``me` text, amount decimal(10,2), active boolean, born date, seen datetime, doc json, auto int AS (id * 2) PERSISTENT)",
					"CREATE TABLE nokey (x int)",
				}
			}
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
			schema := ""
			if s.engine == "postgres" {
				schema = "public"
			}
			ref := map[string]any{"database": "sample", "schema": schema, "table": table}
			with := func(extra map[string]any) map[string]any {
				m := map[string]any{}
				for k, v := range ref {
					m[k] = v
				}
				for k, v := range extra {
					m[k] = v
				}
				return m
			}
			base := "/connections/" + conn.ID

			// Columns: kinds, primary key, generated column.
			var cols struct {
				Columns  []driver.Column `json:"columns"`
				Editable bool            `json:"editable"`
			}
			r := e.do("GET", base+"/columns?database=sample&schema="+schema+"&table="+strings.NewReplacer(`'`, "%27", `"`, "%22", " ", "%20").Replace(table), nil, admin)
			if r.Code != 200 {
				t.Fatalf("columns: %d %s", r.Code, r.Body.String())
			}
			r.json(&cols)
			kinds := map[string]string{}
			for _, c := range cols.Columns {
				kinds[c.Name] = c.Kind
				if c.Name == "id" && !c.PrimaryKey || c.Name == "auto" && !c.Generated {
					t.Fatalf("column flags: %+v", c)
				}
			}
			if !cols.Editable || kinds["amount"] != driver.KindNumber || kinds["born"] != driver.KindDate || kinds[col] != driver.KindText {
				t.Fatalf("columns: %+v", cols)
			}

			apply := func(changes []map[string]any, extra map[string]any) resp {
				var p struct {
					Statements  []map[string]any `json:"statements"`
					Fingerprint string           `json:"fingerprint"`
				}
				pr := e.do("POST", base+"/rows/preview", with(map[string]any{"changes": changes}), admin)
				if pr.Code != 200 {
					return pr
				}
				pr.json(&p)
				body := with(map[string]any{"changes": changes, "fingerprint": p.Fingerprint})
				for k, v := range extra {
					body[k] = v
				}
				return e.do("POST", base+"/rows/apply", body, admin)
			}

			// Insert 30 rows with awkward values.
			var changes []map[string]any
			for i := 1; i <= 30; i++ {
				changes = append(changes, map[string]any{"kind": "insert", "values": map[string]any{
					"id": strconv.Itoa(i), col: fmt.Sprintf("Grüße 50%% '%d' \"x\"", i), "amount": fmt.Sprintf("%d.25", i),
					"active": "1", "born": "2000-01-02", "seen": "2026-12-06 10:00:00", "doc": `{"a": [1, "ü"]}`,
				}})
			}
			changes = append(changes, map[string]any{"kind": "insert", "values": map[string]any{"id": "31", col: nil}})
			if r := apply(changes, nil); r.Code != 200 {
				t.Fatalf("insert: %d %s", r.Code, r.Body.String())
			}

			query := func(body map[string]any) rowsResult {
				t.Helper()
				var res rowsResult
				r := e.do("POST", base+"/rows/query", with(body), admin)
				if r.Code != 200 {
					t.Fatalf("query: %d %s", r.Code, r.Body.String())
				}
				r.json(&res)
				return res
			}
			page := query(map[string]any{"limit": 10, "offset": 0, "sorts": []any{map[string]any{"column": "amount", "desc": true}}})
			if len(page.Rows) != 10 || !page.HasMore || *page.Rows[0][0] != "30" {
				t.Fatalf("first page: %d rows, has_more %v, first id %q, sql %s", len(page.Rows), page.HasMore, deref(page.Rows[0][0]), page.Statement.SQL)
			}
			last := query(map[string]any{"limit": 10, "offset": 30})
			if len(last.Rows) != 1 || last.HasMore || last.Rows[0][1] != nil {
				t.Fatalf("last page: %+v", last.Rows)
			}
			// "contains" treats % as text: only the rows with "50%" and the id 1x match "50%'1".
			f := query(map[string]any{"filters": []any{map[string]any{"column": col, "op": "contains", "value": "50% '1"}}})
			if len(f.Rows) != 11 { // ids 1 and 10..19
				t.Fatalf("contains filter: %d rows, sql %s %v", len(f.Rows), f.Statement.SQL, f.Statement.Params)
			}
			n := query(map[string]any{"filters": []any{map[string]any{"column": col, "op": "is_null"}}})
			if len(n.Rows) != 1 || *n.Rows[0][0] != "31" {
				t.Fatalf("is_null filter: %+v", n.Rows)
			}
			g := query(map[string]any{"filters": []any{map[string]any{"column": "amount", "op": "ge", "value": "29"}}})
			if len(g.Rows) != 2 {
				t.Fatalf("ge filter: %d rows", len(g.Rows))
			}

			// Update, including setting a value to what it already is.
			if r := apply([]map[string]any{
				{"kind": "update", "key": map[string]string{"id": "5"}, "values": map[string]any{col: "neu", "amount": nil}},
				{"kind": "update", "key": map[string]string{"id": "6"}, "values": map[string]any{"amount": "6.25"}},
			}, nil); r.Code != 200 {
				t.Fatalf("update: %d %s", r.Code, r.Body.String())
			}
			var got sql.NullString
			q := `SELECT "na` + "`" + `me" FROM "It's ""odd""" WHERE id = 5`
			if s.engine == "mariadb" {
				q = "SELECT `na``me` FROM `It's \"odd\"` WHERE id = 5"
			}
			if err := s.admin.QueryRowContext(ctx, q).Scan(&got); err != nil || got.String != "neu" {
				t.Fatalf("update not stored: %v %v", got, err)
			}

			// A change that hits no row rolls everything back.
			r = apply([]map[string]any{
				{"kind": "delete", "key": map[string]string{"id": "7"}},
				{"kind": "delete", "key": map[string]string{"id": "999"}},
			}, nil)
			if r.code() != "row_changed" {
				t.Fatalf("missing row: %d %s", r.Code, r.Body.String())
			}
			if c := query(map[string]any{"filters": []any{map[string]any{"column": "id", "op": "eq", "value": "7"}}}); len(c.Rows) != 1 {
				t.Fatal("row 7 must survive the rolled-back transaction")
			}

			// The fingerprint must match the statements.
			r = e.do("POST", base+"/rows/apply", with(map[string]any{
				"changes": []any{map[string]any{"kind": "delete", "key": map[string]string{"id": "7"}}}, "fingerprint": "forged"}), admin)
			if r.code() != "preview_outdated" {
				t.Fatalf("forged fingerprint: %s", r.Body.String())
			}

			// Generated columns and tables without a primary key cannot be changed.
			if r := e.do("POST", base+"/rows/preview", with(map[string]any{"changes": []any{map[string]any{"kind": "update",
				"key": map[string]string{"id": "1"}, "values": map[string]any{"auto": "1"}}}}), admin); r.code() != "column_not_writable" {
				t.Fatalf("generated column: %s", r.Body.String())
			}
			nk := map[string]any{"database": "sample", "schema": schema, "table": "nokey",
				"changes": []any{map[string]any{"kind": "insert", "values": map[string]any{"x": "1"}}}}
			if r := e.do("POST", base+"/rows/preview", nk, admin); r.code() != "no_primary_key" {
				t.Fatalf("no primary key: %s", r.Body.String())
			}

			// A viewer reads but cannot change anything.
			viewer := e.session(e.user("vic", authz.Viewer), false, false)
			if r := e.do("POST", base+"/rows/query", with(nil), viewer); r.Code != 200 {
				t.Fatalf("viewer read: %d", r.Code)
			}
			if r := e.do("POST", base+"/rows/preview", with(map[string]any{"changes": []any{map[string]any{"kind": "delete",
				"key": map[string]string{"id": "1"}}}}), viewer); r.Code != http.StatusForbidden {
				t.Fatalf("viewer preview: %d", r.Code)
			}

			// Deleting on a production connection needs the typed table name.
			e.do("PATCH", base, map[string]any{"environment": "production"}, admin)
			del := []map[string]any{{"kind": "delete", "key": map[string]string{"id": "8"}}}
			if r := apply(del, nil); r.code() != "confirm_name" {
				t.Fatalf("production delete without name: %s", r.Body.String())
			}
			if r := apply(del, map[string]any{"confirm": table}); r.Code != 200 {
				t.Fatalf("production delete with name: %s", r.Body.String())
			}
		})
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}
