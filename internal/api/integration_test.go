// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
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
