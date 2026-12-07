// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestTopStatementsAgainstRealServers(t *testing.T) {
	for _, image := range testImages() {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			pg := !strings.HasPrefix(image, "mariadb")
			args := []string{"--performance-schema=ON"}
			if pg {
				args = []string{"-c", "shared_preload_libraries=pg_stat_statements"}
			}
			s := startServerWith(t, image, testcontainers.WithCmdArgs(args...))
			ctx := context.Background()
			e := newEnv(t)
			e.cfg.Connections.AllowedHosts = append(e.cfg.Connections.AllowedHosts, s.host)
			e.a.allow, _ = driver.NewAllowList(e.cfg.Connections.AllowedHosts)
			admin := e.session(e.user("ann", authz.Admin), true, true)
			login := "app"
			if !pg {
				login = "root" // performance_schema needs SELECT on it
			}
			var conn connectionView
			e.do("POST", "/connections", map[string]any{"name": "srv", "engine": s.engine, "host": s.host, "port": s.port,
				"database": "sample", "tls_mode": "disable", "username": login, "password": "app-pw"}, admin).json(&conn)
			base := "/connections/" + conn.ID + "/server/statements"
			type answer struct {
				Available  bool                   `json:"available"`
				Reason     string                 `json:"reason"`
				Statements []driver.StatementStat `json:"statements"`
			}
			get := func(q string) answer {
				t.Helper()
				var a answer
				r := e.do("GET", base+q, nil, admin)
				if r.Code != http.StatusOK {
					t.Fatalf("statements: %d %s", r.Code, r.Body.String())
				}
				r.json(&a)
				return a
			}
			if pg {
				// Loaded, but not installed in this database yet.
				if a := get(""); a.Available || a.Reason != driver.StatsExtensionMissing {
					t.Fatalf("without the extension: %+v", a)
				}
				if _, err := s.admin.ExecContext(ctx, "CREATE EXTENSION pg_stat_statements"); err != nil {
					t.Fatal(err)
				}
			}
			for _, q := range []string{"CREATE TABLE stat_probe (id int)", "INSERT INTO stat_probe VALUES (1)",
				"SELECT count(*) FROM stat_probe", "SELECT count(*) FROM stat_probe"} {
				if _, err := s.admin.ExecContext(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			for _, order := range []string{"", "?order=mean", "?order=calls"} {
				a := get(order)
				found := false
				for _, st := range a.Statements {
					found = found || strings.Contains(strings.ToLower(st.Query), "stat_probe")
				}
				if !a.Available || !found {
					t.Fatalf("order %q: %+v", order, a)
				}
			}
			if r := e.do("GET", base+"?order=drop", nil, admin); r.code() != "validation_failed" {
				t.Fatalf("bad order: %d %s", r.Code, r.Body.String())
			}
			// Statements of every user: only for a role on the whole connection.
			dbDev := e.session(e.scopedUser("dora", authz.Developer, conn.ID, "sample", ""), true, false)
			if r := e.do("GET", base, nil, dbDev); r.Code != http.StatusForbidden {
				t.Fatalf("database role: %d %s", r.Code, r.Body.String())
			}
		})
	}
}
