// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/mariadb"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/Musiker15/tuplekit/internal/authz"
)

func testImages() []string {
	if v := os.Getenv("TUPLEKIT_TEST_IMAGES"); v != "" {
		return strings.Split(v, ",")
	}
	return []string{"postgres:18-alpine", "mariadb:11.8"}
}

func TestConnectionTestAgainstRealServers(t *testing.T) {
	for _, image := range testImages() {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			var c testcontainers.Container
			var err error
			engine, port := "postgres", "5432/tcp"
			if strings.HasPrefix(image, "mariadb") {
				engine, port = "mariadb", "3306/tcp"
				c, err = mariadb.Run(ctx, image, mariadb.WithDatabase("sample"), mariadb.WithUsername("app"), mariadb.WithPassword("app-pw"))
			} else {
				c, err = postgres.Run(ctx, image, postgres.WithDatabase("sample"), postgres.WithUsername("app"), postgres.WithPassword("app-pw"), postgres.BasicWaitStrategies())
			}
			testcontainers.CleanupContainer(t, c)
			if err != nil {
				t.Fatal(err)
			}
			host, _ := c.Host(ctx)
			mapped, err := c.MappedPort(ctx, port)
			if err != nil {
				t.Fatal(err)
			}

			e := newEnv(t)
			admin := e.session(e.user("ann", authz.Admin), true, true)
			base := map[string]any{"name": "srv", "engine": engine, "host": host, "port": int(mapped.Num()),
				"database": "sample", "tls_mode": "disable", "username": "app", "password": "app-pw"}

			var res testResult
			e.do("POST", "/connections/test", base, admin).json(&res)
			if !res.OK || res.Info == nil || !res.Info.Supported {
				t.Fatalf("unsaved test: %+v", res)
			}

			r := e.do("POST", "/connections", base, admin)
			var v connectionView
			r.json(&v)
			e.do("POST", "/connections/"+v.ID+"/test", map[string]any{}, admin).json(&res)
			if !res.OK {
				t.Fatalf("saved test: %+v", res)
			}

			e.do("PATCH", "/connections/"+v.ID, map[string]any{"password": "wrong"}, admin)
			e.do("POST", "/connections/"+v.ID+"/test", map[string]any{}, admin).json(&res)
			if res.OK || res.Code != "connection_failed" {
				t.Fatalf("wrong password: %+v", res)
			}
			var result string
			_ = e.db.QueryRow(`SELECT result FROM audit_log ORDER BY seq DESC LIMIT 1`).Scan(&result)
			if result != "error" {
				t.Fatalf("a failed test must be logged as error, got %s", result)
			}

			// Per-user credentials: each user tests with their own account.
			e.do("PATCH", "/connections/"+v.ID, map[string]any{"credential_mode": "per_user"}, admin)
			viewer := e.session(e.user("vic", authz.Viewer), false, false)
			if r := e.do("POST", "/connections/"+v.ID+"/test", map[string]any{}, viewer); r.code() != "own_account_missing" {
				t.Fatalf("missing own account: %s", r.Body.String())
			}
			e.do("PUT", "/connections/"+v.ID+"/credentials", map[string]string{"username": "app", "password": "app-pw"}, viewer)
			e.do("POST", "/connections/"+v.ID+"/test", map[string]any{}, viewer).json(&res)
			if !res.OK {
				t.Fatalf("own account: %+v", res)
			}

			// Object tree: databases, schemas and objects, filtered by role.
			e.do("PATCH", "/connections/"+v.ID, map[string]any{"credential_mode": "stored", "username": "app", "password": "app-pw"}, admin)
			var dbs struct {
				HasSchemas bool `json:"has_schemas"`
				Databases  []struct {
					Name string `json:"name"`
				} `json:"databases"`
			}
			e.do("GET", "/connections/"+v.ID+"/databases", nil, admin).json(&dbs)
			names := map[string]bool{}
			for _, d := range dbs.Databases {
				names[d.Name] = true
			}
			if !names["sample"] || dbs.HasSchemas != (engine == "postgres") {
				t.Fatalf("databases: %+v", dbs)
			}
			schema := ""
			if dbs.HasSchemas {
				schema = "public"
			}
			q := "/connections/" + v.ID + "/objects?database=sample&schema=" + schema
			var objs []map[string]any
			if r := e.do("GET", q, nil, admin); r.Code != 200 {
				t.Fatalf("objects: %d %s", r.Code, r.Body.String())
			} else {
				r.json(&objs)
			}

			scoped := e.user("scoped")
			_ = e.st.ReplaceAssignments(context.Background(), scoped.ID, "local", []authz.Assignment{{ID: "s1", Role: authz.Viewer, ConnectionID: v.ID, Database: "sample"}})
			ss := e.session(scoped, false, false)
			e.do("GET", "/connections/"+v.ID+"/databases", nil, ss).json(&dbs)
			if len(dbs.Databases) != 1 || dbs.Databases[0].Name != "sample" {
				t.Fatalf("a viewer limited to sample must only see sample: %+v", dbs)
			}
			if r := e.do("GET", "/connections/"+v.ID+"/objects?database=mysql&schema=public", nil, ss); r.Code != http.StatusNotFound {
				t.Fatalf("other databases must stay hidden: %d", r.Code)
			}

			// verify-full against a server without a trusted certificate fails.
			strict := map[string]any{}
			for k, val := range base {
				strict[k] = val
			}
			strict["tls_mode"] = "verify-full"
			e.do("POST", "/connections/test", strict, admin).json(&res)
			if res.OK {
				t.Fatal("verify-full must fail without a trusted certificate")
			}
		})
	}
}
