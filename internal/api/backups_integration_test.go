// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
)

// needDumpTools skips the test when the dump programs are missing, unless
// TUPLEKIT_REQUIRE_DUMP_TOOLS asks for them, as the CI does.
func needDumpTools(t *testing.T, pg bool) {
	t.Helper()
	names := []string{"mariadb-dump", "mariadb"}
	if pg {
		names = []string{"pg_dump", "pg_restore"}
	}
	for _, n := range names {
		_, err := exec.LookPath(n)
		if err != nil {
			if m, _ := filepath.Glob("/usr/lib/postgresql/*/bin/" + n); pg && len(m) > 0 {
				continue
			}
			if os.Getenv("TUPLEKIT_REQUIRE_DUMP_TOOLS") != "" {
				t.Fatalf("%s is missing", n)
			}
			t.Skipf("%s is not installed", n)
		}
	}
}

type backupList struct {
	Writable    bool           `json:"writable"`
	CanTest     bool           `json:"can_test"`
	CanSchedule bool           `json:"can_schedule"`
	Schedule    *data.Schedule `json:"schedule"`
	Backups     []struct {
		data.Backup
		Runs []data.BackupRun `json:"runs"`
	} `json:"backups"`
}

func TestBackupsAgainstRealServers(t *testing.T) {
	for _, image := range testImages() {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, image)
			pg := s.engine == "postgres"
			needDumpTools(t, pg)
			ctx := context.Background()
			marker := "unicode-marker-äöü-" + strconv.Itoa(int(time.Now().UnixNano()%100000))
			for _, q := range []string{
				"CREATE TABLE items (id int PRIMARY KEY, note varchar(100))",
				"INSERT INTO items VALUES (1, '" + marker + "'), (2, 'two')",
				"CREATE TABLE more (id int)",
			} {
				if _, err := s.admin.ExecContext(ctx, q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			e := newEnv(t)
			e.cfg.Connections.AllowedHosts = append(e.cfg.Connections.AllowedHosts, s.host)
			e.a.allow, _ = driver.NewAllowList(e.cfg.Connections.AllowedHosts)
			t.Cleanup(e.a.backups.Wait)
			admin := e.session(e.user("ann", authz.Admin), true, true)
			// Restore tests create a database: on MariaDB that needs root.
			login := "app"
			if !pg {
				login = "root"
			}
			var conn connectionView
			e.do("POST", "/connections", map[string]any{"name": "srv", "engine": s.engine, "host": s.host, "port": s.port,
				"database": "sample", "tls_mode": "disable", "username": login, "password": "app-pw", "environment": data.EnvProduction}, admin).json(&conn)
			base := "/connections/" + conn.ID
			dbDev := e.session(e.scopedUser("dora", authz.Developer, conn.ID, "sample", ""), true, true)
			viewer := e.session(e.scopedUser("vic", authz.Viewer, conn.ID, "sample", ""), true, true)

			list := func(sess sess) backupList {
				t.Helper()
				var l backupList
				r := e.do("GET", base+"/backups?database=sample", nil, sess)
				if r.Code != http.StatusOK {
					t.Fatalf("list: %d %s", r.Code, r.Body.String())
				}
				r.json(&l)
				return l
			}
			// waitFor polls until the backup and its runs stopped running.
			waitFor := func(id string) backupList {
				t.Helper()
				deadline := time.Now().Add(2 * time.Minute)
				for time.Now().Before(deadline) {
					l := list(admin)
					busy := false
					for _, b := range l.Backups {
						if b.ID != id {
							continue
						}
						busy = b.Status == data.JobRunning
						for _, run := range b.Runs {
							busy = busy || run.Status == data.JobRunning
						}
					}
					if !busy {
						return l
					}
					time.Sleep(200 * time.Millisecond)
				}
				t.Fatal("the job did not finish")
				return backupList{}
			}
			expect := func(r resp, status int, code string) {
				t.Helper()
				if r.Code != status || r.code() != code {
					t.Fatalf("got %d %s, want %d %s", r.Code, r.Body.String(), status, code)
				}
			}

			// Rights: a Viewer lists, a Developer of the database creates.
			if l := list(viewer); l.Writable || l.CanTest {
				t.Fatalf("viewer: %+v", l)
			}
			expect(e.do("POST", base+"/backups", map[string]any{"database": "sample"}, viewer), http.StatusForbidden, "forbidden")
			var started struct {
				ID string `json:"id"`
			}
			r := e.do("POST", base+"/backups", map[string]any{"database": "sample"}, dbDev)
			if r.Code != http.StatusAccepted {
				t.Fatalf("backup: %d %s", r.Code, r.Body.String())
			}
			r.json(&started)
			l := waitFor(started.ID)
			b := l.Backups[0]
			if b.Status != data.JobDone || b.SizeBytes == 0 || b.Tool == "" {
				t.Fatalf("backup: %+v", b.Backup)
			}

			// The file on disk is encrypted; the download is the plain dump.
			raw, err := os.ReadFile(filepath.Join(e.cfg.DataDir, "backups", conn.ID, b.ID+".tkbk"))
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(raw, []byte(marker)) || bytes.Contains(raw, []byte("items")) {
				t.Fatal("the backup file holds plain text")
			}
			// Download and restore need a fresh passkey or TOTP confirmation.
			stale := e.session(e.scopedUser("stan", authz.Developer, conn.ID, "", ""), true, false)
			expect(e.do("GET", base+"/backups/"+b.ID+"/download", nil, stale), http.StatusForbidden, "reauth_required")
			expect(e.do("POST", base+"/backups/"+b.ID+"/restore", map[string]any{"database": "sample", "confirm": "sample"}, stale),
				http.StatusForbidden, "reauth_required")
			dl := e.do("GET", base+"/backups/"+b.ID+"/download", nil, viewer)
			if dl.Code != http.StatusOK {
				t.Fatalf("download: %d %s", dl.Code, dl.Body.String())
			}
			if dl.Header().Get("Content-Length") != strconv.Itoa(dl.Body.Len()) {
				t.Fatalf("Content-Length %q for %d bytes", dl.Header().Get("Content-Length"), dl.Body.Len())
			}
			if r := e.do("GET", base+"/backups/"+b.ID+"/download?check=1", nil, viewer); r.Code != http.StatusNoContent || r.Body.Len() != 0 {
				t.Fatalf("check: %d %s", r.Code, r.Body.String())
			}
			if pg && !bytes.HasPrefix(dl.Body.Bytes(), []byte("PGDMP")) {
				t.Fatalf("download is no pg_dump archive: %q", dl.Body.Bytes()[:min(20, dl.Body.Len())])
			}
			if !pg && !bytes.Contains(dl.Body.Bytes(), []byte(marker)) {
				t.Fatal("download lacks the data")
			}

			// Restore after a change brings the rows back.
			if _, err := s.admin.ExecContext(ctx, "DELETE FROM items"); err != nil {
				t.Fatal(err)
			}
			expect(e.do("POST", base+"/backups/"+b.ID+"/restore", map[string]any{"database": "sample", "confirm": "wrong"}, admin),
				http.StatusUnprocessableEntity, "confirm_database")
			expect(e.do("POST", base+"/backups/"+b.ID+"/restore", map[string]any{"database": "sample", "confirm": "sample"}, viewer),
				http.StatusForbidden, "forbidden")
			system := "template1"
			if !pg {
				system = "mysql"
			}
			expect(e.do("POST", base+"/backups/"+b.ID+"/restore", map[string]any{"database": system, "confirm": system}, admin),
				http.StatusUnprocessableEntity, "validation_failed")
			r = e.do("POST", base+"/backups/"+b.ID+"/restore", map[string]any{"database": "sample", "confirm": "sample"}, admin)
			if r.Code != http.StatusAccepted {
				t.Fatalf("restore: %d %s", r.Code, r.Body.String())
			}
			l = waitFor(b.ID)
			if run := l.Backups[0].Runs[0]; run.Kind != data.RunRestore || run.Status != data.JobDone {
				t.Fatalf("restore run: %+v", run)
			}
			var note string
			if err := s.admin.QueryRowContext(ctx, "SELECT note FROM items WHERE id = 1").Scan(&note); err != nil || note != marker {
				t.Fatalf("restored row: %q %v", note, err)
			}

			// A restore test needs a role on the whole connection.
			expect(e.do("POST", base+"/backups/"+b.ID+"/test", map[string]any{}, dbDev), http.StatusForbidden, "forbidden")
			r = e.do("POST", base+"/backups/"+b.ID+"/test", map[string]any{}, admin)
			if r.Code != http.StatusAccepted {
				t.Fatalf("test: %d %s", r.Code, r.Body.String())
			}
			l = waitFor(b.ID)
			test := l.Backups[0].Runs[0]
			if test.Kind != data.RunTest || test.Status != data.JobDone || test.Detail != "2" {
				t.Fatalf("restore test: %+v", test)
			}
			// The temporary database is gone again.
			var left int
			q := "SELECT count(*) FROM pg_database WHERE datname LIKE 'tuplekit_restore_test_%'"
			if !pg {
				q = "SELECT count(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME LIKE 'tuplekit_restore_test_%'"
			}
			if err := s.admin.QueryRowContext(ctx, q).Scan(&left); err != nil || left != 0 {
				t.Fatalf("temporary databases left: %d %v", left, err)
			}

			// A schedule keeps only its newest backups.
			r = e.do("PUT", base+"/backup-schedule", map[string]any{"database": "sample", "every_hours": 1, "keep": 1, "enabled": true}, dbDev)
			if r.Code != http.StatusNoContent {
				t.Fatalf("schedule: %d %s", r.Code, r.Body.String())
			}
			runSchedules := func() {
				t.Helper()
				sctx, cancel := context.WithCancel(ctx)
				done := make(chan struct{})
				go func() { e.a.RunBackupSchedules(sctx); close(done) }()
				time.Sleep(500 * time.Millisecond)
				cancel()
				<-done
			}
			for i := 0; i < 2; i++ {
				runSchedules()
				// Wait for the scheduled backup, then make the schedule due again.
				deadline := time.Now().Add(2 * time.Minute)
				for time.Now().Before(deadline) {
					busy := false
					for _, b := range list(admin).Backups {
						busy = busy || b.Status == data.JobRunning
					}
					if !busy {
						break
					}
					time.Sleep(200 * time.Millisecond)
				}
				if _, err := e.db.ExecContext(ctx, "UPDATE backup_schedules SET last_run_at = 0"); err != nil {
					t.Fatal(err)
				}
			}
			scheduled := 0
			for _, b := range list(admin).Backups {
				if b.ScheduleID != "" {
					scheduled++
					if b.Status != data.JobDone || b.CreatedBy != "schedule" {
						t.Fatalf("scheduled backup: %+v", b.Backup)
					}
				}
			}
			if scheduled != 1 {
				t.Fatalf("keep 1 leaves %d scheduled backups", scheduled)
			}

			// With own database accounts per user, a backup holds what its
			// creator's account could read, so only the creator sees it.
			if pg {
				var own connectionView
				e.do("POST", "/connections", map[string]any{"name": "own", "engine": s.engine, "host": s.host, "port": s.port,
					"database": "sample", "tls_mode": "disable", "credential_mode": "per_user"}, admin).json(&own)
				obase := "/connections/" + own.ID
				alice := e.session(e.scopedUser("alice", authz.Developer, own.ID, "", ""), true, true)
				bob := e.session(e.scopedUser("bob", authz.Developer, own.ID, "", ""), true, true)
				for _, u := range []sess{alice, bob} {
					if r := e.do("PUT", obase+"/credentials", map[string]any{"username": "app", "password": "app-pw"}, u); r.Code >= 300 {
						t.Fatalf("own credentials: %d %s", r.Code, r.Body.String())
					}
				}
				var mine struct {
					ID string `json:"id"`
				}
				if r := e.do("POST", obase+"/backups", map[string]any{"database": "sample"}, alice); r.Code != http.StatusAccepted {
					t.Fatalf("own backup: %d %s", r.Code, r.Body.String())
				} else {
					r.json(&mine)
				}
				deadline := time.Now().Add(time.Minute)
				for e.a.backups.Busy(mine.ID) && time.Now().Before(deadline) {
					time.Sleep(100 * time.Millisecond)
				}
				var l backupList
				e.do("GET", obase+"/backups?database=sample", nil, bob).json(&l)
				if len(l.Backups) != 0 {
					t.Fatalf("bob sees alice's backup: %+v", l.Backups)
				}
				e.do("GET", obase+"/backups?database=sample", nil, alice).json(&l)
				if len(l.Backups) != 1 {
					t.Fatalf("alice's own backups: %+v", l.Backups)
				}
				expect(e.do("GET", obase+"/backups/"+mine.ID+"/download", nil, bob), http.StatusNotFound, "not_found")
			}

			// Deleting removes the file.
			if r := e.do("DELETE", base+"/backups/"+b.ID, nil, dbDev); r.Code != http.StatusNoContent {
				t.Fatalf("delete: %d %s", r.Code, r.Body.String())
			}
			if _, err := os.Stat(filepath.Join(e.cfg.DataDir, "backups", conn.ID, b.ID+".tkbk")); !os.IsNotExist(err) {
				t.Fatalf("file left: %v", err)
			}
		})
	}
}
