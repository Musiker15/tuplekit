// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestServerOverviewAgainstRealServers(t *testing.T) {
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
			login := "app"
			if !pg {
				login = "root" // the process list of other accounts needs PROCESS
			}
			var conn connectionView
			e.do("POST", "/connections", map[string]any{"name": "srv", "engine": s.engine, "host": s.host, "port": s.port,
				"database": "sample", "tls_mode": "disable", "username": login, "password": "app-pw", "environment": data.EnvProduction}, admin).json(&conn)
			base := "/connections/" + conn.ID + "/server"
			if _, err := s.admin.ExecContext(ctx, "CREATE TABLE items (id int PRIMARY KEY, name varchar(20))"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.admin.ExecContext(ctx, "INSERT INTO items VALUES (1, 'one')"); err != nil {
				t.Fatal(err)
			}

			sessionID := func(c *sql.Conn) string {
				t.Helper()
				q := "SELECT CONNECTION_ID()"
				if pg {
					q = "SELECT pg_backend_pid()::text"
				}
				var id string
				if err := c.QueryRowContext(ctx, q).Scan(&id); err != nil {
					t.Fatal(err)
				}
				return id
			}
			// Session A holds a row lock, session B waits for it.
			holder, err := s.admin.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = holder.Close() }()
			waiter, err := s.admin.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = waiter.Close() }()
			holderID, waiterID := sessionID(holder), sessionID(waiter)
			if _, err := holder.ExecContext(ctx, "BEGIN"); err != nil {
				t.Fatal(err)
			}
			if _, err := holder.ExecContext(ctx, "UPDATE items SET name = 'held' WHERE id = 1"); err != nil {
				t.Fatal(err)
			}
			waited := make(chan error, 1)
			go func() {
				_, err := waiter.ExecContext(ctx, "UPDATE items SET name = 'waiting' WHERE id = 1")
				waited <- err
			}()

			type overview struct {
				Sessions []driver.DBSession `json:"sessions"`
				Locks    []driver.Lock      `json:"locks"`
			}
			var ov overview
			var blocked *driver.DBSession
			for range 50 {
				r := e.do("GET", base+"/sessions", nil, admin)
				if r.Code != http.StatusOK {
					t.Fatalf("sessions: %d %s", r.Code, r.Body.String())
				}
				r.json(&ov)
				for i := range ov.Sessions {
					if ov.Sessions[i].ID == waiterID && slices.Contains(ov.Sessions[i].BlockedBy, holderID) {
						blocked = &ov.Sessions[i]
					}
				}
				if blocked != nil {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if blocked == nil {
				t.Fatalf("session %s is not shown as blocked by %s: %+v", waiterID, holderID, ov.Sessions)
			}
			if blocked.QuerySeconds < 0 || blocked.Query == "" {
				t.Fatalf("waiting session: %+v", *blocked)
			}
			var waiting bool
			for _, l := range ov.Locks {
				waiting = waiting || (l.SessionID == waiterID && !l.Granted)
			}
			if !waiting {
				t.Fatalf("no waiting lock for %s: %+v", waiterID, ov.Locks)
			}

			// MariaDB without PROCESS: the session list works, without locks.
			if !pg {
				var plain connectionView
				e.do("POST", "/connections", map[string]any{"name": "plain", "engine": s.engine, "host": s.host, "port": s.port,
					"database": "sample", "tls_mode": "disable", "username": "app", "password": "app-pw", "environment": data.EnvTest}, admin).json(&plain)
				var lim struct {
					Sessions []driver.DBSession `json:"sessions"`
					Limited  bool               `json:"limited"`
				}
				r := e.do("GET", "/connections/"+plain.ID+"/server/sessions", nil, admin)
				if r.Code != http.StatusOK {
					t.Fatalf("sessions without PROCESS: %d %s", r.Code, r.Body.String())
				}
				r.json(&lim)
				if !lim.Limited || len(lim.Sessions) == 0 {
					t.Fatalf("sessions without PROCESS: %+v", lim)
				}
			}

			// Only a role on the whole connection sees sessions.
			devDB := e.session(e.scopedUser("dora", authz.Developer, conn.ID, "sample", ""), true, true)
			if r := e.do("GET", base+"/sessions", nil, devDB); r.Code != http.StatusForbidden {
				t.Fatalf("developer on one database: %d %s", r.Code, r.Body.String())
			}

			// Stopping the waiting statement on a production connection needs
			// a fresh confirmation, then the statement ends with an error.
			stale := e.session(e.scopedUser("dev", authz.Developer, conn.ID, "", ""), true, false)
			if r := e.do("POST", base+"/sessions/stop", map[string]any{"session_id": waiterID}, stale); r.code() != "reauth_required" {
				t.Fatalf("stop without reauth: %d %s", r.Code, r.Body.String())
			}
			if r := e.do("POST", base+"/sessions/stop", map[string]any{"session_id": waiterID}, admin); r.Code != http.StatusNoContent {
				t.Fatalf("stop: %d %s", r.Code, r.Body.String())
			}
			select {
			case err := <-waited:
				if err == nil {
					t.Fatal("the stopped statement finished normally")
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the statement was not stopped")
			}

			// Ending the holder's session closes it.
			if r := e.do("POST", base+"/sessions/stop", map[string]any{"session_id": holderID, "terminate": true}, admin); r.Code != http.StatusNoContent {
				t.Fatalf("terminate: %d %s", r.Code, r.Body.String())
			}
			if err := holder.PingContext(ctx); err == nil {
				if _, err := holder.ExecContext(ctx, "SELECT 1"); err == nil {
					t.Fatal("the ended session still works")
				}
			}
			if r := e.do("POST", base+"/sessions/stop", map[string]any{"session_id": "999999999"}, admin); r.code() != "unknown_session" {
				t.Fatalf("unknown session: %d %s", r.Code, r.Body.String())
			}
			for _, bad := range []string{"0", "-1", "1; DROP TABLE items", "12a"} {
				if r := e.do("POST", base+"/sessions/stop", map[string]any{"session_id": bad}, admin); r.Code != http.StatusUnprocessableEntity {
					t.Fatalf("session id %q: %d %s", bad, r.Code, r.Body.String())
				}
			}

			// Sizes: everyone sees the databases and tables they can see.
			type sizes struct {
				Databases []driver.DatabaseSize `json:"databases"`
				Tables    []driver.TableSize    `json:"tables"`
			}
			var sz, tb sizes
			getSizes := func(s sess, q string, out *sizes) {
				t.Helper()
				r := e.do("GET", base+"/sizes"+q, nil, s)
				if r.Code != http.StatusOK {
					t.Fatalf("sizes%s: %d %s", q, r.Code, r.Body.String())
				}
				*out = sizes{}
				r.json(out)
			}
			getSizes(admin, "", &sz)
			getSizes(admin, "?database=sample", &tb)
			var sample bool
			for _, d := range sz.Databases {
				sample = sample || (d.Name == "sample" && d.Bytes > 0)
			}
			var items bool
			for _, x := range tb.Tables {
				items = items || (x.Name == "items" && x.TotalBytes > 0)
			}
			if !sample || !items || len(sz.Databases) < 2 || tb.Databases != nil {
				t.Fatalf("sizes: %+v %+v", sz, tb)
			}
			viewer := e.session(e.scopedUser("vic", authz.Viewer, conn.ID, "sample", ""), true, false)
			getSizes(viewer, "", &sz)
			getSizes(viewer, "?database=sample", &tb)
			if len(sz.Databases) != 1 || sz.Databases[0].Name != "sample" || len(tb.Tables) == 0 {
				t.Fatalf("viewer sees: %+v %+v", sz, tb)
			}
			other := "postgres"
			if !pg {
				other = "mysql"
			}
			if r := e.do("GET", base+"/sizes?database="+other, nil, viewer); r.Code != http.StatusNotFound {
				t.Fatalf("viewer, other database: %d %s", r.Code, r.Body.String())
			}
		})
	}
}
