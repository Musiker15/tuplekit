// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Musiker15/tuplekit/internal/data"
)

func TestEscaping(t *testing.T) {
	if got := pgpassEscape(`a:b\c`); got != `a\:b\\c` {
		t.Errorf("pgpass: %q", got)
	}
	if got := conninfo(`x' host=evil`); got != `dbname='x\' host=evil'` {
		t.Errorf("conninfo: %q", got)
	}
	for in, want := range map[string]string{`pa"ss`: `'pa"ss'`, `it's`: `"it's"`, `a\b` + "\n" + `c`: `"a\\b\nc"`} {
		if got, err := optionValue(in); err != nil || got != want {
			t.Errorf("option %q: %q %v", in, got, err)
		}
	}
	if _, err := optionValue(`both " and '`); err == nil {
		t.Error("a value with both quotes must be refused")
	}
	for _, name := range []string{"", "-e", "--defaults-file=/etc/x", "a\nb"} {
		if checkDatabaseName(name) == nil {
			t.Errorf("database name %q must be refused", name)
		}
	}
}

func TestPrepareKeepsCredentialsInFiles(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("PGPASSWORD", "leak")
	pg := Target{Engine: "postgres", Host: "db.example", Addr: "10.0.0.5", Port: 5432, Database: "shop",
		Username: "app", Password: "pa:ss", TLS: "verify-full"}
	c, err := prepare(tmp, pg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.cleanup()
	env := strings.Join(c.env, "\n")
	for _, want := range []string{"PGHOST=db.example", "PGHOSTADDR=10.0.0.5", "PGSSLMODE=verify-full", "PGSSLROOTCERT=system", "HOME=" + c.dir} {
		if !strings.Contains(env, want) {
			t.Errorf("missing %s in %s", want, env)
		}
	}
	if strings.Contains(env, "pa:ss") || strings.Contains(env, "leak") {
		t.Errorf("password in the environment: %s", env)
	}
	pass, _ := os.ReadFile(filepath.Join(c.dir, "pgpass"))
	if string(pass) != `*:*:*:app:pa\:ss`+"\n" {
		t.Errorf("pgpass: %q", pass)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(filepath.Join(c.dir, "pgpass")); info.Mode().Perm() != 0o600 {
			t.Errorf("pgpass mode %v", info.Mode())
		}
	}

	maria := Target{Engine: "mariadb", Host: "db.example", Addr: "10.0.0.5", Port: 3306, Database: "shop",
		Username: "app", Password: `p"w`, TLS: "disable"}
	m, err := prepare(tmp, maria)
	if err != nil {
		t.Fatal(err)
	}
	defer m.cleanup()
	if len(m.args) != 1 || !strings.HasPrefix(m.args[0], "--defaults-file=") {
		t.Fatalf("args: %v", m.args)
	}
	cnf, _ := os.ReadFile(strings.TrimPrefix(m.args[0], "--defaults-file="))
	for _, want := range []string{`host = "10.0.0.5"`, `password = 'p"w'`, "skip-ssl"} {
		if !strings.Contains(string(cnf), want) {
			t.Errorf("missing %s in %s", want, cnf)
		}
	}
	m.cleanup()
	if _, err := os.Stat(m.dir); !errors.Is(err, os.ErrNotExist) {
		t.Error("cleanup leaves the directory")
	}
}

func TestToolChoice(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as fake programs")
	}
	root := t.TempDir()
	for _, v := range []string{"17", "19"} {
		dir := filepath.Join(root, v, "bin")
		_ = os.MkdirAll(dir, 0o755)
		script := "#!/bin/sh\necho 'pg_dump (PostgreSQL) " + v + ".2'\n"
		if err := os.WriteFile(filepath.Join(dir, "pg_dump"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tools := Tools{PostgresGlob: filepath.Join(root, "*", "bin")}
	path, version, err := tools.postgres(context.Background(), "pg_dump", 18)
	if err != nil || !strings.Contains(path, "19") || !strings.Contains(version, "19.2") {
		t.Fatalf("got %s %s %v", path, version, err)
	}
	if _, _, err := tools.postgres(context.Background(), "pg_dump", 20); !errors.Is(err, ErrToolTooOld) {
		t.Fatalf("newer server: %v", err)
	}
	c, err := tools.dumpCommand(context.Background(), t.TempDir(), Target{Engine: "postgres", Host: "h", Port: 1,
		Database: "x' host=evil", TLS: "disable"}, 17)
	if err != nil {
		t.Fatal(err)
	}
	defer c.cleanup()
	if !slices.Contains(c.args, `--dbname=dbname='x\' host=evil'`) || !slices.Contains(c.args, "--format=custom") {
		t.Fatalf("args: %v", c.args)
	}
}

func TestNextRun(t *testing.T) {
	created := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC) // a Monday
	daily := &data.Schedule{AtMinute: 2*60 + 30, Weekday: -1, CreatedAt: created}
	if got := Next(daily); !got.Equal(time.Date(2026, 12, 8, 2, 30, 0, 0, time.UTC)) {
		t.Errorf("daily, first: %v", got)
	}
	daily.LastRunAt = time.Date(2026, 12, 8, 2, 30, 5, 0, time.UTC)
	if got := Next(daily); !got.Equal(time.Date(2026, 12, 9, 2, 30, 0, 0, time.UTC)) {
		t.Errorf("daily, after a run: %v", got)
	}
	weekly := &data.Schedule{AtMinute: 60, Weekday: int(time.Sunday), CreatedAt: created}
	if got := Next(weekly); !got.Equal(time.Date(2026, 12, 13, 1, 0, 0, 0, time.UTC)) {
		t.Errorf("weekly: %v", got)
	}
	hourly := &data.Schedule{EveryHours: 6, CreatedAt: created}
	if got := Next(hourly); !got.Equal(created) {
		t.Errorf("every 6 hours, first: %v", got)
	}
	hourly.LastRunAt = created
	if got := Next(hourly); !got.Equal(created.Add(6 * time.Hour)) {
		t.Errorf("every 6 hours: %v", got)
	}
}

func TestCheckTarget(t *testing.T) {
	ok := Target{Engine: "postgres", Host: "db.example.com", Addr: "10.0.0.5", Username: "u", Password: "p"}
	if err := checkTarget(ok); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Target{
		{Host: "10.9.9.9,db.example.com"},
		{Host: "db.example.com", Addr: "10.0.0.5 -x"},
		{Host: "h", Password: "line\nbreak"},
		{Host: "h", Username: "a\rb"},
	} {
		if checkTarget(bad) == nil {
			t.Errorf("%+v must be refused", bad)
		}
	}
	if err := checkTarget(Target{Host: "::1"}); err != nil {
		t.Errorf("IPv6: %v", err)
	}
}

func TestPrepareRefusesBadHosts(t *testing.T) {
	if _, err := prepare(t.TempDir(), Target{Engine: "postgres", Host: "10.9.9.9,db.example.com", TLS: "disable"}); err == nil {
		t.Fatal("a host list must be refused before anything runs")
	}
}
