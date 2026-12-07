// SPDX-License-Identifier: AGPL-3.0-only

package ddl

import (
	"testing"

	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestWriteConfig(t *testing.T) {
	pg, _ := driver.Get(driver.Postgres)
	maria, _ := driver.Get(driver.MariaDB)
	lit := func(s string) driver.ConfigValue { return driver.ConfigValue{Text: s} }
	raw := func(s string) driver.ConfigValue { return driver.ConfigValue{Text: s, Raw: true} }
	cases := []struct {
		d      driver.Driver
		name   string
		values []driver.ConfigValue
		reset  bool
		want   []string
	}{
		{pg, "work_mem", []driver.ConfigValue{lit("64MB")}, false,
			[]string{`ALTER SYSTEM SET "work_mem" = '64MB'`, "SELECT pg_reload_conf()"}},
		{pg, "search_path", []driver.ConfigValue{lit("$user"), lit("public")}, false,
			[]string{`ALTER SYSTEM SET "search_path" = '$user', 'public'`, "SELECT pg_reload_conf()"}},
		{pg, "auto_explain.log_min_duration", []driver.ConfigValue{lit("1s")}, false,
			[]string{`ALTER SYSTEM SET "auto_explain"."log_min_duration" = '1s'`, "SELECT pg_reload_conf()"}},
		{pg, "work_mem", nil, true, []string{`ALTER SYSTEM RESET "work_mem"`, "SELECT pg_reload_conf()"}},
		// A value with SQL in it stays one literal.
		{pg, "application_name", []driver.ConfigValue{lit("x'; DROP TABLE t; --")}, false,
			[]string{`ALTER SYSTEM SET "application_name" = 'x''; DROP TABLE t; --'`, "SELECT pg_reload_conf()"}},
		{maria, "max_connections", []driver.ConfigValue{raw("200")}, false, []string{"SET GLOBAL `max_connections` = 200"}},
		{maria, "general_log", []driver.ConfigValue{raw("ON")}, false, []string{"SET GLOBAL `general_log` = ON"}},
		{maria, "sql_mode", []driver.ConfigValue{lit("STRICT_ALL_TABLES")}, false, []string{"SET GLOBAL `sql_mode` = 'STRICT_ALL_TABLES'"}},
		{maria, "max_connections", nil, true, []string{"SET GLOBAL `max_connections` = DEFAULT"}},
	}
	for _, tc := range cases {
		s := driver.ConfigSetting{Name: tc.name}
		got := filled(t, tc.d, func() (Result, error) { return WriteConfig(tc.d, s, tc.values, tc.reset) })
		if len(got) != len(tc.want) {
			t.Fatalf("%s: got %q, want %q", tc.name, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: got %q, want %q", tc.name, got[i], tc.want[i])
			}
		}
	}
	// Only MariaDB numbers and ON or OFF may go in unquoted.
	for _, bad := range []struct {
		d driver.Driver
		v driver.ConfigValue
	}{{maria, raw("1; DROP TABLE t")}, {maria, raw("DEFAULT")}, {pg, raw("1")}} {
		_, err := WriteConfig(bad.d, driver.ConfigSetting{Name: "x"}, []driver.ConfigValue{bad.v}, false)
		wantCode(t, err, "invalid_value")
	}
	_, err := WriteConfig(maria, driver.ConfigSetting{Name: "x"}, []driver.ConfigValue{lit("a"), lit("b")}, false)
	wantCode(t, err, "invalid_value")
	_, err = WriteConfig(pg, driver.ConfigSetting{Name: "x"}, nil, false)
	wantCode(t, err, "invalid_value")
}
