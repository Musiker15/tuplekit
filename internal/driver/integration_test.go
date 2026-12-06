// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package driver_test

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/mariadb"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/Musiker15/tuplekit/internal/driver"
	_ "github.com/Musiker15/tuplekit/internal/driver/mariadb"
	_ "github.com/Musiker15/tuplekit/internal/driver/postgres"
)

// DefaultImages are the server versions the plan supports.
var DefaultImages = []string{
	"postgres:17-alpine", "postgres:18-alpine", "postgres:19-alpine",
	"mariadb:10.6", "mariadb:10.11", "mariadb:11.4", "mariadb:11.8",
}

func images() []string {
	if v := os.Getenv("TUPLEKIT_TEST_IMAGES"); v != "" {
		return strings.Split(v, ",")
	}
	return DefaultImages
}

type server struct {
	engine driver.Engine
	host   string
	port   int
	dsn    string
	major  int
}

func start(t *testing.T, image string) server {
	t.Helper()
	ctx := context.Background()
	const user, pass, db = "tuplekit", "tuplekit-test", "sample"
	var c testcontainers.Container
	var err error
	var s server
	if strings.HasPrefix(image, "postgres") {
		var pc *postgres.PostgresContainer
		pc, err = postgres.Run(ctx, image, postgres.WithDatabase(db), postgres.WithUsername(user), postgres.WithPassword(pass), postgres.BasicWaitStrategies())
		c, s.engine = pc, driver.Postgres
	} else {
		var mc *mariadb.MariaDBContainer
		mc, err = mariadb.Run(ctx, image, mariadb.WithDatabase(db), mariadb.WithUsername(user), mariadb.WithPassword(pass))
		c, s.engine = mc, driver.MariaDB
	}
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("start %s: %v", image, err)
	}
	host, err := c.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	internal := "5432/tcp"
	if s.engine == driver.MariaDB {
		internal = "3306/tcp"
	}
	port, err := c.MappedPort(ctx, internal)
	if err != nil {
		t.Fatal(err)
	}
	s.host, s.port = host, int(port.Num())
	if s.engine == driver.Postgres {
		s.dsn = fmt.Sprintf("postgres://%s:%s@%s/%s?sslmode=disable", user, pass, net.JoinHostPort(host, strconv.Itoa(s.port)), db)
	} else {
		s.dsn = fmt.Sprintf("%s:%s@tcp(%s)/%s", user, pass, net.JoinHostPort(host, strconv.Itoa(s.port)), db)
	}
	tag := image[strings.Index(image, ":")+1:]
	s.major, _ = strconv.Atoi(strings.SplitN(strings.SplitN(tag, "-", 2)[0], ".", 2)[0])
	return s
}

func TestDrivers(t *testing.T) {
	for _, image := range images() {
		t.Run(image, func(t *testing.T) {
			t.Parallel()
			s := start(t, image)
			d, _ := driver.Get(s.engine)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			allow, _ := driver.NewAllowList([]string{s.host, "127.0.0.0/8", "::1/128"})
			params := driver.Params{Host: s.host, Port: s.port, Database: "sample", Username: "tuplekit",
				Password: "tuplekit-test", TLS: driver.TLSDisable, Timeout: 10 * time.Second, Dial: allow.Dialer(nil)}

			t.Run("server info", func(t *testing.T) {
				db, info, err := driver.Connect(ctx, d, params)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if info.Major != s.major || !info.Supported || info.User == "" || len(info.Capabilities) == 0 {
					t.Fatalf("unexpected info %+v", info)
				}
			})

			t.Run("wrong password", func(t *testing.T) {
				p := params
				p.Password = "wrong"
				if db, _, err := driver.Connect(ctx, d, p); err == nil {
					_ = db.Close()
					t.Fatal("wrong password accepted")
				}
			})

			t.Run("verify-full fails without a trusted certificate", func(t *testing.T) {
				p := params
				p.TLS = driver.TLSVerifyFull
				if db, _, err := driver.Connect(ctx, d, p); err == nil {
					_ = db.Close()
					t.Fatal("must not connect without a verified TLS certificate")
				}
			})

			t.Run("host not allowed", func(t *testing.T) {
				p := params
				strict, _ := driver.NewAllowList([]string{"db.example.invalid"})
				p.Dial = strict.Dialer(nil)
				if db, _, err := driver.Connect(ctx, d, p); err == nil {
					_ = db.Close()
					t.Fatal("dial outside the allow list succeeded")
				}
			})

			t.Run("introspection", func(t *testing.T) {
				db, _, err := driver.Connect(ctx, d, params)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				for _, stmt := range []string{
					"CREATE TABLE intro_orders (id int PRIMARY KEY)",
					"CREATE VIEW intro_view AS SELECT id FROM intro_orders",
				} {
					if _, err := db.ExecContext(ctx, stmt); err != nil {
						t.Fatal(err)
					}
				}
				dbs, err := d.Databases(ctx, db)
				if err != nil {
					t.Fatal(err)
				}
				found := false
				for _, x := range dbs {
					found = found || x.Name == "sample"
				}
				if !found {
					t.Fatalf("database sample missing in %+v", dbs)
				}
				schema := ""
				if d.HasSchemas() {
					schemas, err := d.Schemas(ctx, db)
					if err != nil {
						t.Fatal(err)
					}
					for _, s := range schemas {
						if s.Name == "public" {
							schema = "public"
						}
						if s.Name == "pg_catalog" && !s.System {
							t.Fatal("pg_catalog must be marked as system schema")
						}
					}
					if schema == "" {
						t.Fatalf("schema public missing in %+v", schemas)
					}
				}
				objs, err := d.Objects(ctx, db, "sample", schema, "INTRO_")
				if err != nil {
					t.Fatal(err)
				}
				types := map[string]string{}
				for _, o := range objs {
					types[o.Name] = o.Type
				}
				if types["intro_orders"] != driver.ObjectTable || types["intro_view"] != driver.ObjectView || len(objs) != 2 {
					t.Fatalf("objects %+v", objs)
				}
				if none, _ := d.Objects(ctx, db, "sample", schema, "%"); len(none) != 0 {
					t.Fatalf("a percent sign must not act as a wildcard: %+v", none)
				}
			})

			t.Run("quoted identifiers survive the server", func(t *testing.T) {
				names := []string{`we"ird`, "back`tick", "<img src=x onerror=alert(1)>", "Grüße", "; DROP TABLE x; --"}
				sqlName := "pgx"
				if s.engine == driver.MariaDB {
					sqlName = "mysql"
				}
				db, err := sql.Open(sqlName, s.dsn)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				for _, n := range names {
					q, err := d.QuoteIdentifier(n)
					if err != nil {
						t.Fatalf("%q: %v", n, err)
					}
					if _, err := db.ExecContext(ctx, "CREATE TABLE "+q+" ("+q+" int)"); err != nil {
						t.Fatalf("create %s: %v", q, err)
					}
					var got string
					query := "SELECT table_name FROM information_schema.tables WHERE table_name = $1"
					if s.engine == driver.MariaDB {
						query = "SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?"
					}
					if err := db.QueryRowContext(ctx, query, n).Scan(&got); err != nil || got != n {
						t.Fatalf("table %q not found as %q: %v", n, got, err)
					}
				}
			})
		})
	}
}
